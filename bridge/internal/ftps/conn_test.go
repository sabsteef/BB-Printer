package ftps

import (
	"crypto/tls"
	"net"
	"testing"
	"time"

	"bbprinter/internal/config"
)

type fakePins struct {
	names []string
	cfg   *tls.Config
}

func (f *fakePins) Config(name string) *tls.Config {
	f.names = append(f.names, name)
	return f.cfg
}

func TestTLSConfigUsesPinForPort990AndHostAsSessionKey(t *testing.T) {
	cases := []struct {
		host, wantPin string
	}{
		{"10.0.0.5", "10.0.0.5:990"},
		{"printer.lan", "printer.lan:990"},
		{"fd00::5", "[fd00::5]:990"},
	}
	for _, tc := range cases {
		t.Run(tc.host, func(t *testing.T) {
			pinned := &tls.Config{ServerName: "pinned"}
			pins := &fakePins{cfg: pinned}
			got := tlsConfig(config.Printer{Host: tc.host}, pins)

			if len(pins.names) != 1 || pins.names[0] != tc.wantPin {
				t.Fatalf("pin lookups %v, want [%s]", pins.names, tc.wantPin)
			}
			if got.ServerName != tc.host {
				t.Fatalf("ServerName %q, want %q (data connection must resume the control session)", got.ServerName, tc.host)
			}
			if pinned.ServerName != "pinned" {
				t.Fatal("the pin store's config must not be modified")
			}
		})
	}
}

func TestDialFailsFastWhenPrinterNeverAnswers(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close() // held open, never answered
		}
	}()

	start := time.Now()
	_, err = dial(ln.Addr().String(), &tls.Config{InsecureSkipVerify: true}, "12345678",
		timeouts{dial: time.Second, io: 200 * time.Millisecond})
	if err == nil {
		t.Fatal("expected an error from a silent server")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("dial hung for %v", elapsed)
	}
}
