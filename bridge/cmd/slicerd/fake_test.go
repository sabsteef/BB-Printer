package main

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain re-executes the test binary as a fake engine or fake Xvfb (helper-process pattern), so no real
// slicer is needed.
func TestMain(m *testing.M) {
	switch os.Getenv("SLICERD_FAKE") {
	case "engine":
		fakeEngine()
		return
	case "xvfb":
		fakeXvfb()
		return
	}
	os.Exit(m.Run())
}

func argAfter(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// fakeEngine behaves per FAKE_BS_MODE / FAKE_ORCA_MODE: ok, rc:<n>, exit:<n>, kill, hang, nooutput.
func fakeEngine() {
	args := os.Args[1:]
	mode := os.Getenv("FAKE_BS_MODE")
	if argAfter(args, "--datadir") != "" {
		mode = os.Getenv("FAKE_ORCA_MODE")
	}
	if f := os.Getenv("FAKE_ARGS_FILE"); f != "" {
		line := strings.Join(args, "\x00") + "\n" + "DISPLAY=" + os.Getenv("DISPLAY") + " LD=" + os.Getenv("LD_LIBRARY_PATH") + " SECRET=" + os.Getenv("WATCHER_SECRET") + "\n"
		_ = os.WriteFile(f+"."+modeTag(args), []byte(line), 0o600)
	}
	out := argAfter(args, "--outputdir")
	writeRC := func(rc int, msg string) {
		b, _ := json.Marshal(map[string]any{"return_code": rc, "error_string": msg})
		_ = os.WriteFile(filepath.Join(out, "result.json"), b, 0o600)
	}
	switch {
	case mode == "ok" || mode == "":
		_ = os.WriteFile(filepath.Join(out, argAfter(args, "--export-3mf")), []byte("PK-fake-output"), 0o600)
		writeRC(0, "")
	case strings.HasPrefix(mode, "rc:"):
		n, _ := strconv.Atoi(strings.TrimPrefix(mode, "rc:"))
		writeRC(n, "engine says no\x1b[31m")
		os.Exit(n & 0xff)
	case strings.HasPrefix(mode, "exit:"):
		n, _ := strconv.Atoi(strings.TrimPrefix(mode, "exit:"))
		os.Exit(n)
	case mode == "kill":
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
	case mode == "hang":
		if pf := os.Getenv("FAKE_CHILD_PID_FILE"); pf != "" {
			child, _ := startSleeper()
			_ = os.WriteFile(pf, []byte(strconv.Itoa(child)), 0o600)
		}
		time.Sleep(time.Minute)
	case mode == "nooutput":
		writeRC(0, "")
	}
	os.Exit(0)
}

func modeTag(args []string) string {
	if argAfter(args, "--datadir") != "" {
		return "orca"
	}
	return "bs"
}

func startSleeper() (int, error) {
	p, err := os.StartProcess("/bin/sleep", []string{"sleep", "60"}, &os.ProcAttr{})
	if err != nil {
		return 0, err
	}
	return p.Pid, nil
}

func fakeXvfb() {
	if os.Getenv("FAKE_XVFB_FAIL") == "1" {
		os.Exit(3)
	}
	if os.Getenv("FAKE_XVFB_NOSOCK") == "1" {
		time.Sleep(time.Minute)
	}
	dir := os.Getenv("FAKE_SOCKDIR")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "X"+strings.TrimPrefix(os.Args[1], ":")), nil, 0o600)
	time.Sleep(time.Minute)
}

// writeZip makes a small valid zip with the named entries.
func writeZip(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range entries {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
}

func readZip(t *testing.T, path string) map[string]string {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	out := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		var sb strings.Builder
		b := make([]byte, 4096)
		for {
			n, err := rc.Read(b)
			sb.Write(b[:n])
			if err != nil {
				break
			}
		}
		_ = rc.Close()
		out[f.Name] = sb.String()
	}
	return out
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprint(err))
	}
	return b
}
