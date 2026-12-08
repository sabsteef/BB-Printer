package makerworld

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Upstream paths. LIVE: names are unofficial (notes/2026-11-30-makerworld-browse.md); the
// response shapes of nav2 and favorites/designs are unconfirmed.
const (
	pathSearch = "search-service/select/design2"
	pathForYou = "search-service/select/design/nav2"
	// The signed-in personal feed lives here; nav2 with navKey Foryou came back empty for a signed-in account (live 2026-12-02).
	pathMyForYou  = "design-recommend-service/my/for-you"
	pathMyProfile = "design-user-service/my/profile"
	pathFavorites = "design-service/favorites/designs/"
	pathDesign    = "design-service/design/"
	pathNav       = "search-service/homepage/nav"
	forYouNavKey  = "Foryou" // LIVE-confirmed 2026-11-30: anonymous calls return an empty first page
	trendingKey   = "Trending"
	navsTTL       = time.Hour
	maxNavs       = 40
	maxNavName    = 40
)

// Feed kinds and search sorts the bridge accepts. The sort values are the orderBy keys the official app sends.
var navKeyRe = regexp.MustCompile(`^(Foryou|Trending|LaserCut|category_[0-9]{1,5})$`)

// ValidNavKey reports whether k is a feed key the bridge passes to the nav2 endpoint.
func ValidNavKey(k string) bool { return navKeyRe.MatchString(k) }

// navKeyFor maps the legacy kinds to nav keys; other valid keys pass through.
func navKeyFor(kind string) (string, bool) {
	switch kind {
	case "recommended":
		return forYouNavKey, true
	case "trending":
		return trendingKey, true
	}
	return kind, ValidNavKey(kind)
}

// Nav is one feed tab.
type Nav struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// navList caches the tab list for navsTTL.
type navList struct {
	mu   sync.Mutex
	at   time.Time
	navs []Nav
}

var sorts = map[string]bool{"hotScore": true, "downloadCount": true, "printCount": true, "newUploads": true, "likeCount": true}

// call is a GET against the API with one token refresh on rejection.
func (s *Service) call(ctx context.Context, path, query string, out any) error {
	return s.callMethod(ctx, "GET", path, query, nil, out)
}

func (s *Service) callMethod(ctx context.Context, method, path, query string, in, out any) error {
	used := s.tokens.Get()
	err := s.c.callJSON(ctx, method, path, query, in, out)
	if errors.Is(err, ErrTokenRejected) && s.tokens.Refresh() != "" && s.refresh(ctx, used) == nil {
		err = s.c.callJSON(ctx, method, path, query, in, out)
	}
	return err
}

// CleanQuery sanitises a search text: control characters removed, spaces collapsed, length capped.
func CleanQuery(q string) string {
	var b strings.Builder
	n := 0
	space := false
	for _, r := range q {
		switch {
		case unicode.IsSpace(r):
			space = b.Len() > 0
			continue
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		if n++; n > MaxQueryRunes {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

func checkPaging(offset, limit int) error {
	if offset < 0 || offset > MaxOffset || limit < 1 || limit > MaxPageLimit {
		return ErrInvalid
	}
	return nil
}

func (s *Service) key(parts ...string) string {
	k := "anon"
	if s.tokens.Get() != "" {
		k = "auth"
	}
	return k + "|" + strings.Join(parts, "|")
}

func (s *Service) cachedPage(key string, fetch func() (Page, error)) (Page, error) {
	if v, ok := s.cache.get(key); ok {
		return v.(Page), nil
	}
	p, err := fetch()
	if err != nil {
		return Page{}, err
	}
	s.cache.put(key, p, 512*len(p.Items)+256)
	return p, nil
}

// Feed returns one page of a nav feed: "recommended" (Foryou), "trending", or any valid nav key (categories).
// Foryou is empty without a signed-in account (live-checked 2026-11-30), so it falls back to Trending then.
func (s *Service) Feed(ctx context.Context, kind string, offset, limit int) (Page, error) {
	key, ok := navKeyFor(kind)
	if !ok || checkPaging(offset, limit) != nil {
		return Page{}, ErrInvalid
	}
	if key == forYouNavKey && s.tokens.Get() == "" {
		s.log.Info("for you feed needs a MakerWorld account, serving trending")
		key = trendingKey
	}
	p, err := s.feed(ctx, key, offset, limit)
	if key == forYouNavKey && offset == 0 && (err != nil || len(p.Items) == 0) {
		s.log.Info("for you feed unavailable, serving trending", "empty", err == nil, "err", err)
		key = trendingKey
		p, err = s.feed(ctx, key, offset, limit)
	}
	p.Source = key
	return p, err
}

func (s *Service) feed(ctx context.Context, key string, offset, limit int) (Page, error) {
	return s.cachedPage(s.key("feed", key, strconv.Itoa(offset), strconv.Itoa(limit)), func() (Page, error) {
		q := url.Values{"offset": {strconv.Itoa(offset)}, "limit": {strconv.Itoa(limit)}}
		if offset > 0 {
			if seed, ok := s.cache.get(s.key("seed", key)); ok {
				q.Set("seed", strconv.FormatInt(seed.(int64), 10))
			}
		}
		if key == forYouNavKey {
			// The personal feed refuses a request without a seed (400 "field seed is not set", live 2026-12-08);
			// 0 asks for a fresh one, later pages pass the seed it returned.
			if !q.Has("seed") {
				q.Set("seed", "0")
			}
			return s.navPage(ctx, key, pathMyForYou, q, offset, limit)
		}
		q.Set("navKey", key)
		return s.navPage(ctx, key, pathForYou, q, offset, limit)
	})
}

// Navs lists the feed tabs (For you, Trending, categories), cached for an hour.
func (s *Service) Navs(ctx context.Context) ([]Nav, error) {
	s.navs.mu.Lock()
	defer s.navs.mu.Unlock()
	if s.navs.navs != nil && time.Since(s.navs.at) < navsTTL {
		return s.navs.navs, nil
	}
	var d struct {
		Navs []struct {
			Name string `json:"name"`
			Key  string `json:"key"`
			Type int    `json:"type"`
		} `json:"navs"`
	}
	if err := s.call(ctx, pathNav, "", &d); err != nil {
		return nil, err
	}
	out := make([]Nav, 0, len(d.Navs))
	for _, n := range d.Navs {
		if (n.Type != 1 && n.Type != 2) || !ValidNavKey(n.Key) || len(out) >= maxNavs {
			continue
		}
		name := CleanQuery(n.Name)
		if r := []rune(name); len(r) > maxNavName {
			name = string(r[:maxNavName])
		}
		if name == "" {
			name = n.Key
		}
		out = append(out, Nav{Key: n.Key, Name: name})
	}
	s.navs.navs, s.navs.at = out, time.Now()
	return out, nil
}

// navDTO is the personal feed: hits only carry a key like "design:3669840" (live-checked 2026-11-30), so the
// cards are filled in from each design's detail.
type navDTO struct {
	Hits []struct {
		Key string `json:"key"`
	} `json:"hits"`
	HasMore bool  `json:"hasMore"`
	Seed    int64 `json:"seed"`
}

// maxNavConcurrent bounds the parallel detail lookups for one personal-feed page.
const maxNavConcurrent = 6

func (s *Service) navPage(ctx context.Context, navKey, path string, q url.Values, offset, limit int) (Page, error) {
	var n navDTO
	if err := s.call(ctx, path, q.Encode(), &n); err != nil {
		return Page{}, err
	}
	if n.Seed != 0 {
		s.cache.put(s.key("seed", navKey), n.Seed, 16)
	}
	var ids []int64
	for _, h := range n.Hits {
		// "design:<id>" from nav2, "design_<id>" from the personal feed (live 2026-12-08); other keys are posts.
		id, ok := strings.CutPrefix(h.Key, "design:")
		if !ok {
			id, ok = strings.CutPrefix(h.Key, "design_")
		}
		if ok {
			if v, err := strconv.ParseInt(id, 10, 64); err == nil && v > 0 && len(ids) < limit {
				ids = append(ids, v)
			}
		}
	}
	designs := make([]designDTO2, len(ids))
	sem := make(chan struct{}, maxNavConcurrent)
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			var d designDTO2
			if s.call(ctx, pathDesign+strconv.FormatInt(id, 10), "", &d) == nil {
				designs[i] = d
			}
		}()
	}
	wg.Wait()
	p := pagedDTO{Hits: make([]designDTO2, 0, len(designs))}
	for _, d := range designs {
		if d.ID != 0 {
			p.Hits = append(p.Hits, d)
		}
	}
	out := s.page(p, offset, limit)
	out.NextOffset = 0
	if n.HasMore && len(n.Hits) > 0 && offset+limit <= MaxOffset {
		out.NextOffset = offset + limit
	}
	return out, nil
}

// Search returns one page of search results. An empty sort keeps the service's relevance order.
func (s *Service) Search(ctx context.Context, query, sort string, offset, limit int) (Page, error) {
	query = CleanQuery(query)
	if query == "" || (sort != "" && !sorts[sort]) || checkPaging(offset, limit) != nil {
		return Page{}, ErrInvalid
	}
	return s.cachedPage(s.key("search", query, sort, strconv.Itoa(offset), strconv.Itoa(limit)), func() (Page, error) {
		q := url.Values{"keyword": {query}, "offset": {strconv.Itoa(offset)}, "limit": {strconv.Itoa(limit)}}
		if sort != "" {
			q.Set("orderBy", sort)
		}
		var p pagedDTO
		if err := s.call(ctx, pathSearch, q.Encode(), &p); err != nil {
			return Page{}, err
		}
		return s.page(p, offset, limit), nil
	})
}

// Model returns a model page. The H2D flags are not set here (they depend on the printer state, not cached).
func (s *Service) Model(ctx context.Context, id int64) (Detail, error) {
	if id <= 0 || id > maxID {
		return Detail{}, ErrInvalid
	}
	key := s.key("model", strconv.FormatInt(id, 10))
	if v, ok := s.cache.get(key); ok {
		return v.(Detail), nil
	}
	var d designDTO2
	if err := s.call(ctx, pathDesign+strconv.FormatInt(id, 10), "", &d); err != nil {
		return Detail{}, err
	}
	if d.ID <= 0 {
		d.ID = flexID(id)
	}
	out := s.detail(d)
	s.cache.put(key, out, 4096+1024*len(out.Profiles))
	return out, nil
}

// Favorites lists the account's favourite models. It needs a stored token.
func (s *Service) Favorites(ctx context.Context, offset, limit int) (Page, error) {
	if checkPaging(offset, limit) != nil {
		return Page{}, ErrInvalid
	}
	if s.tokens.Get() == "" {
		return Page{}, ErrNoToken
	}
	return s.cachedPage(s.key("fav", strconv.Itoa(offset), strconv.Itoa(limit)), func() (Page, error) {
		uid, err := s.accountUID(ctx)
		if err != nil {
			return Page{}, err
		}
		q := url.Values{"offset": {strconv.Itoa(offset)}, "limit": {strconv.Itoa(limit)}}
		var p pagedDTO
		if err := s.call(ctx, pathFavorites+strconv.FormatInt(uid, 10), q.Encode(), &p); err != nil {
			return Page{}, err
		}
		return s.page(p, offset, limit), nil
	})
}

func (s *Service) accountUID(ctx context.Context) (int64, error) {
	key := s.key("uid")
	if v, ok := s.cache.get(key); ok {
		return v.(int64), nil
	}
	var u struct {
		UID flexID `json:"uid"`
	}
	if err := s.call(ctx, pathMyProfile, "", &u); err != nil {
		return 0, err
	}
	if u.UID <= 0 {
		return 0, ErrUpstream
	}
	s.cache.put(key, int64(u.UID), 16)
	return int64(u.UID), nil
}

// SetFavorite likes or unlikes a model (the service calls this "like"; the app shows it as favourite).
func (s *Service) SetFavorite(ctx context.Context, id int64, on bool) error {
	if id <= 0 || id > maxID {
		return ErrInvalid
	}
	if s.tokens.Get() == "" {
		return ErrNoToken
	}
	method := "POST"
	if !on {
		method = "DELETE"
	}
	err := s.callMethod(ctx, method, pathDesign+strconv.FormatInt(id, 10)+"/like", "", nil, nil)
	if err == nil {
		s.cache.clear()
	}
	return err
}
