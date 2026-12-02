package slicejob

import (
	"errors"
	"io/fs"
	"path/filepath"
	"syscall"
)

// dirUsage sums the files under root without following symlinks. A file counts at the larger of its apparent
// size and its allocated blocks (a sparse file can be filled later), and anything that cannot be read is an
// error: the caller must treat an unmeasurable directory as full, never as empty. A missing root is empty.
func dirUsage(root string) (int64, error) {
	var total int64
	var first error
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) { // a file removed while walking: nothing to count
				if p == root {
					return filepath.SkipAll
				}
				return nil
			}
			if first == nil {
				first = err
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		fi, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			if first == nil {
				first = err
			}
			return nil
		}
		n := fi.Size()
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			n = max(n, int64(st.Blocks)*512)
		}
		total += n
		return nil
	})
	return total, first
}

// freeBytes is the space available to an unprivileged writer on path's filesystem.
func freeBytes(path string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil //nolint:gosec // block counts and sizes are non-negative
}
