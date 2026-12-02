package main

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// scrub returns the container to a clean state after a job: an engine (or something it started) could have left
// processes, files in $HOME or /tmp, or a tampered Xvfb behind for the next job to trip over. Xvfb is stopped,
// every process is killed (PID 1 only), the scratch directories are emptied and Xvfb is started afresh.
func (w *watcher) scrub(ctx context.Context) {
	w.x.stop()
	if w.cfg.Reap != nil {
		w.cfg.Reap()
	}
	for _, d := range w.cfg.Scrub {
		if err := emptyDir(d); err != nil {
			w.log.Warn("scrub", "dir", d, "err", err)
		}
	}
	if err := w.x.ensure(ctx); err != nil {
		w.log.Error("display restart", "err", err)
	}
	if err := w.publishManifest(); err != nil {
		w.log.Error("republish manifest", "err", err)
	}
	w.beat()
}

// emptyDir removes everything under dir without following symlinks. The X11 socket directory itself survives
// (its contents do not): Xvfb cannot recreate it without root.
func emptyDir(dir string) error {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var first error
	for _, e := range ents {
		p := filepath.Join(dir, e.Name())
		if e.Name() == ".X11-unix" && e.Type()&os.ModeSymlink == 0 && e.IsDir() {
			if err := emptyDir(p); err != nil && first == nil {
				first = err
			}
			continue
		}
		if err := os.RemoveAll(p); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// reapAll kills every process in the container and collects the zombies. kill(-1) signals every process the
// caller may signal except PID 1 itself, so running it anywhere but as PID 1 of a container would kill the
// user's session: it refuses.
func reapAll() bool {
	if os.Getpid() != 1 {
		return false
	}
	_ = syscall.Kill(-1, syscall.SIGKILL)
	// killed processes become zombies of PID 1 a moment later: collect them in a few passes
	for range 5 {
		time.Sleep(50 * time.Millisecond)
		for {
			var ws syscall.WaitStatus
			if pid, err := syscall.Wait4(-1, &ws, syscall.WNOHANG, nil); pid <= 0 || err != nil {
				break
			}
		}
	}
	return true
}
