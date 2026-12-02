package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// XvfbConfig starts the virtual display the engines need for thumbnail rendering (spike: without it BS prints
// glfwInit errors). xvfb-run hangs as non-root, so the watcher runs Xvfb itself.
type XvfbConfig struct {
	Bin       string // empty disables
	Display   string // ":99"
	SocketDir string // where the X socket appears
	Args      []string
	Wait      time.Duration
}

type xvfb struct {
	cfg  XvfbConfig
	mu   sync.Mutex
	cmd  *exec.Cmd
	done chan struct{}
}

func (x *xvfb) enabled() bool { return x.cfg.Bin != "" }

// ensure starts Xvfb unless it already runs; a crashed one is restarted.
func (x *xvfb) ensure(ctx context.Context) error {
	if !x.enabled() {
		return nil
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.cmd != nil {
		select {
		case <-x.done:
		default:
			return nil
		}
	}
	num := strings.TrimPrefix(x.cfg.Display, ":")
	if num == "" || strings.Trim(num, "0123456789") != "" {
		return fmt.Errorf("bad display %q", x.cfg.Display)
	}
	sock := filepath.Join(x.cfg.SocketDir, "X"+num)
	_ = os.Remove(sock) // stale socket of a crashed server
	args := append([]string{x.cfg.Display}, x.cfg.Args...)
	cmd := exec.Command(x.cfg.Bin, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start xvfb: %w", err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	x.cmd, x.done = cmd, done
	deadline := time.Now().Add(x.cfg.Wait)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(sock); err == nil {
			return nil
		}
		select {
		case <-done:
			return errors.New("xvfb exited at start")
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	return errors.New("xvfb did not create its socket in time")
}

// stop kills Xvfb and waits for it.
func (x *xvfb) stop() {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.cmd == nil {
		return
	}
	_ = syscall.Kill(-x.cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-x.done:
	case <-time.After(2 * time.Second):
		_ = syscall.Kill(-x.cmd.Process.Pid, syscall.SIGKILL)
		<-x.done
	}
	x.cmd = nil
}
