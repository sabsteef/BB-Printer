package ftps

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"io"
	"math/big"
	"net"
	"path"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

const testCode = "12345678"

// fakeServer is an in-process implicit-TLS FTP server speaking just enough of the protocol for
// the library: USER/PASS, FEAT, TYPE, PASV, LIST, RETR, STOR, DELE, NOOP, QUIT. Like the printer,
// it refuses a data connection that does not resume the control connection's TLS session.
type fakeServer struct {
	ln  net.Listener
	cfg *tls.Config

	mu       sync.Mutex
	files    map[string][]byte
	dirs     map[string]bool
	cmds     []string
	needResu bool
	dataSeen int
	dataOK   int
	// stallRetr makes RETR send half the body and then wait for the client to close the data connection.
	stallRetr bool
	// noRename makes RNFR answer 502, like a server without rename support.
	noRename   bool
	renameFrom string
}

func selfSigned(t testing.TB) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "printer.test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		DNSNames: []string{"printer.test"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func newFakeServer(t testing.TB) *fakeServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeServer{
		ln:    ln,
		cfg:   &tls.Config{Certificates: []tls.Certificate{selfSigned(t)}},
		files: map[string][]byte{}, dirs: map[string]bool{"/": true},
	}
	t.Cleanup(func() { _ = ln.Close() })
	go s.accept()
	return s
}

func (s *fakeServer) addr() string { return s.ln.Addr().String() }

func (s *fakeServer) put(p string, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[p] = data
}

func (s *fakeServer) commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.cmds...)
}

func (s *fakeServer) accept() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.serve(tls.Server(c, s.cfg))
	}
}

func (s *fakeServer) serve(c *tls.Conn) {
	defer c.Close()
	rd := bufio.NewReader(c)
	reply := func(f string, a ...any) { fmt.Fprintf(c, f+"\r\n", a...) }
	reply("220 ready")
	var pasv net.Listener
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		s.mu.Lock()
		s.cmds = append(s.cmds, line)
		s.mu.Unlock()
		verb, arg, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "USER":
			reply("331 password")
		case "PASS":
			if arg != testCode {
				reply("530 bad code")
				continue
			}
			reply("230 ok")
		case "FEAT":
			reply("211-Features:\r\n UTF8\r\n211 End")
		case "OPTS", "TYPE", "PBSZ", "PROT", "NOOP":
			reply("200 ok")
		case "QUIT":
			reply("221 bye")
			return
		case "PASV":
			if pasv != nil {
				_ = pasv.Close()
			}
			pasv, err = net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				reply("425 no data port")
				continue
			}
			p := pasv.Addr().(*net.TCPAddr).Port
			reply("227 Entering Passive Mode (127,0,0,1,%d,%d)", p/256, p%256)
		case "RNFR":
			s.mu.Lock()
			_, ok := s.files[arg]
			no := s.noRename
			s.renameFrom = arg
			s.mu.Unlock()
			switch {
			case no:
				reply("502 not implemented")
			case !ok:
				reply("550 no such file")
			default:
				reply("350 ready for RNTO")
			}
		case "RNTO":
			s.mu.Lock()
			data, ok := s.files[s.renameFrom]
			if ok {
				delete(s.files, s.renameFrom)
				s.files[arg] = data
			}
			s.mu.Unlock()
			if !ok {
				reply("503 RNFR first")
				continue
			}
			reply("250 renamed")
		case "LIST", "RETR", "STOR", "DELE":
			s.dataCmd(c, pasv, strings.ToUpper(verb), arg, reply)
			pasv = nil
		default:
			reply("502 not implemented")
		}
	}
}

func (s *fakeServer) dataCmd(ctl *tls.Conn, pasv net.Listener, verb, arg string, reply func(string, ...any)) {
	if verb == "DELE" {
		s.mu.Lock()
		_, ok := s.files[arg]
		delete(s.files, arg)
		s.mu.Unlock()
		if !ok {
			reply("550 no such file")
			return
		}
		reply("250 deleted")
		return
	}
	if pasv == nil {
		reply("425 use PASV first")
		return
	}
	defer pasv.Close()
	s.mu.Lock()
	body, exists := s.files[arg]
	_, isDir := s.dirs[arg]
	s.mu.Unlock()
	if verb == "RETR" && !exists || verb == "LIST" && !isDir {
		reply("550 not found")
		return
	}
	reply("150 opening data connection")
	raw, err := pasv.Accept()
	if err != nil {
		return
	}
	dc := tls.Server(raw, s.cfg)
	defer dc.Close()
	if err := dc.Handshake(); err != nil {
		reply("522 handshake failed")
		return
	}
	s.mu.Lock()
	s.dataSeen++
	if dc.ConnectionState().DidResume {
		s.dataOK++
	}
	need := s.needResu
	s.mu.Unlock()
	if need && !dc.ConnectionState().DidResume {
		reply("522 session reuse required")
		return
	}
	switch verb {
	case "LIST":
		_, _ = io.WriteString(dc, s.listing(arg))
	case "RETR":
		s.mu.Lock()
		stall := s.stallRetr
		s.mu.Unlock()
		if stall {
			_, _ = dc.Write(body[:len(body)/2])
			_, _ = io.Copy(io.Discard, dc) // returns when the client closes the data connection
			return
		}
		_, _ = dc.Write(body)
	case "STOR":
		data, _ := io.ReadAll(dc)
		s.mu.Lock()
		s.files[arg] = data
		s.mu.Unlock()
	}
	_ = dc.CloseWrite()
	reply("226 done")
}

func (s *fakeServer) listing(dir string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var lines []string
	for p, d := range s.files {
		if path.Dir(p) == dir {
			lines = append(lines, fmt.Sprintf("-rw-r--r-- 1 u g %d Nov 30 10:12 %s", len(d), path.Base(p)))
		}
	}
	for p := range s.dirs {
		if p != "/" && path.Dir(p) == dir {
			lines = append(lines, "drwxr-xr-x 2 u g 4096 Nov 30 10:12 "+path.Base(p))
		}
	}
	sort.Strings(lines)
	return strings.Join(lines, "\r\n") + "\r\n"
}

// clientConfig is what the bridge's pin store would hand out, plus a session cache so resumption can work.
func clientConfig() *tls.Config {
	return &tls.Config{
		InsecureSkipVerify: true, // the fake serves a throwaway certificate
		ServerName:         "printer.test",
		ClientSessionCache: tls.NewLRUClientSessionCache(4),
	}
}

func dialFake(t testing.TB, s *fakeServer, to timeouts) *Conn {
	t.Helper()
	c, err := dial(s.addr(), clientConfig(), testCode, to)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}
