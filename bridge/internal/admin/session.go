package admin

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"sync"
	"time"
)

const (
	cookieName  = "__Host-bbadmin"
	idleTimeout = 15 * time.Minute
	maxLifetime = 2 * time.Hour
	maxSessions = 8
)

type session struct{ created, used time.Time }

// sessions lives in memory only: a restart signs everyone out. Keys are hashes of the cookie value.
type sessions struct {
	now func() time.Time
	mu  sync.Mutex
	m   map[[32]byte]session
}

func newSessions(now func() time.Time) *sessions {
	return &sessions{now: now, m: map[[32]byte]session{}}
}

func (s *sessions) start() (*http.Cookie, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	value := base64.RawURLEncoding.EncodeToString(buf)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for k, v := range s.m {
		if expired(v, now) {
			delete(s.m, k)
		}
	}
	for len(s.m) >= maxSessions {
		var oldest [32]byte
		var at time.Time
		for k, v := range s.m {
			if at.IsZero() || v.used.Before(at) {
				oldest, at = k, v.used
			}
		}
		delete(s.m, oldest)
	}
	s.m[sha256.Sum256([]byte(value))] = session{created: now, used: now}
	return &http.Cookie{Name: cookieName, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}, nil
}

func expired(v session, now time.Time) bool {
	return now.Sub(v.used) >= idleTimeout || now.Sub(v.created) >= maxLifetime
}

// valid reports whether r carries a live session and counts the use.
func (s *sessions) valid(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	key := sha256.Sum256([]byte(c.Value))
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[key]
	now := s.now()
	if !ok || expired(v, now) {
		delete(s.m, key)
		return false
	}
	v.used = now
	s.m[key] = v
	return true
}

// sessionKey returns the hash of the session cookie of r, used to bind work in progress to one session.
func sessionKey(r *http.Request) ([32]byte, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return [32]byte{}, false
	}
	return sha256.Sum256([]byte(c.Value)), true
}

func (s *sessions) end(r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.mu.Lock()
		delete(s.m, sha256.Sum256([]byte(c.Value)))
		s.mu.Unlock()
	}
}

func (s *sessions) endAll() {
	s.mu.Lock()
	s.m = map[[32]byte]session{}
	s.mu.Unlock()
}

func clearCookie() *http.Cookie {
	return &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}
}
