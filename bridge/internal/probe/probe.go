package probe

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"bbprinter/internal/config"
	"bbprinter/internal/ftps"
	"bbprinter/internal/printer"
	"bbprinter/internal/tlspin"
)

const (
	dialTimeout   = 10 * time.Second
	reportTimeout = 30 * time.Second
	rtspPath      = "/streaming/live/1"
)

// Run performs read-only checks only: status request, directory listing, RTSP OPTIONS and TLS handshakes.
// It never sends control commands, uploads, deletes or starts a stream.
func Run(ctx context.Context, dataDir string, p config.Printer, pins *tlspin.Store, out io.Writer, log *slog.Logger) {
	pin := func(port int) *tls.Config { return pins.Config(net.JoinHostPort(p.Host, strconv.Itoa(port))) }

	fmt.Fprintln(out, "== MQTT 8883 (read-only: pushall + get_version)")
	report(out, probeMQTT(ctx, dataDir, p, pin(8883), out, log))

	fmt.Fprintln(out, "\n== FTPS 990 (read-only: list)")
	report(out, probeFTPS(p, pins, out))

	fmt.Fprintln(out, "\n== RTSPS 322 (OPTIONS only, no stream)")
	report(out, probeRTSPS(p.Host, pin(322), out))

	fmt.Fprintln(out, "\n== TLS 6000 (handshake only)")
	report(out, probeHandshake(p.Host, 6000, pin(6000), out))
}

func report(out io.Writer, err error) {
	if err != nil {
		fmt.Fprintf(out, "FAIL: %v\n", err)
		return
	}
	fmt.Fprintln(out, "OK")
}

func probeMQTT(ctx context.Context, dataDir string, p config.Printer, tlsCfg *tls.Config, out io.Writer, log *slog.Logger) error {
	store := printer.NewStore()
	updates, cancel := store.Subscribe()
	defer cancel()

	client, err := printer.Connect(p, tlsCfg, store, log)
	if err != nil {
		return err
	}
	defer client.Close()

	ctx, stop := context.WithTimeout(ctx, reportTimeout)
	defer stop()
	versionSent := false
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("no full report within %s (check access code, LAN/Developer Mode)", reportTimeout)
		case snap := <-updates:
			if snap.Connected && !versionSent {
				versionSent = client.Send(printer.Request{Action: printer.ActionVersion}) == nil
			}
			if _, ok := snap.State["print"]; !ok {
				continue
			}
			select { // let get_version and follow-up deltas arrive
			case <-ctx.Done():
			case <-time.After(3 * time.Second):
			}
			return saveReport(dataDir, store.Snapshot().State, out)
		}
	}
}

func saveReport(dataDir string, state map[string]any, out io.Writer) error {
	dir := filepath.Join(dataDir, "probe")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create probe dir: %w", err)
	}
	path := filepath.Join(dir, "report-"+time.Now().UTC().Format("20060102T150405Z")+".json")
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode report: %w", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	fmt.Fprintf(out, "groups: %q\nraw report saved: %s\n", keys(state), path)
	for _, line := range Interesting(state) {
		fmt.Fprintln(out, "  "+line)
	}
	return nil
}

func probeFTPS(p config.Printer, pins *tlspin.Store, out io.Writer) error {
	conn, err := ftps.Dial(p, pins)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	entries, err := conn.List("/")
	if err != nil {
		return fmt.Errorf("list /: %w", err)
	}
	for _, e := range entries {
		fmt.Fprintf(out, "  %-6s %10d  %s\n", safe(fmt.Sprint(e.Type)), e.Size, safe(e.Name))
	}
	return nil
}

func probeRTSPS(host string, tlsCfg *tls.Config, out io.Writer) error {
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: dialTimeout}, "tcp", net.JoinHostPort(host, "322"), tlsCfg)
	if err != nil {
		return fmt.Errorf("tls: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(dialTimeout))
	req := fmt.Sprintf("OPTIONS rtsps://%s:322%s RTSP/1.0\r\nCSeq: 1\r\nUser-Agent: bbprinter-probe\r\n\r\n", host, rtspPath)
	if _, err := io.WriteString(conn, req); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	line, err := readStatusLine(bufio.NewReader(conn))
	if err != nil {
		return err
	}
	code, err := ParseRTSPStatus(line)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "  RTSP status %d\n", code)
	return nil
}

func probeHandshake(host string, port int, tlsCfg *tls.Config, out io.Writer) error {
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: dialTimeout}, "tcp", net.JoinHostPort(host, fmt.Sprint(port)), tlsCfg)
	if err != nil {
		return fmt.Errorf("tls: %w", err)
	}
	defer conn.Close()
	cert := conn.ConnectionState().PeerCertificates[0]
	fmt.Fprintf(out, "  cert subject %q issuer %q\n", cert.Subject.String(), cert.Issuer.String())
	return nil
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
