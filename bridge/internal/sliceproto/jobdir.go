package sliceproto

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// Every per-job operation goes through os.Root: the job directory is opened once (refusing a symlink), and from
// then on no name can resolve outside it, whatever the other side of the shared volume plants. Modes are set on
// open handles (fchmod), never by path.

// ErrNotRegular means a path is a symlink, directory or other special file where a plain file is required.
var ErrNotRegular = errors.New("sliceproto: not a regular file")

// ErrTooBig means a file is larger than the caller's cap.
var ErrTooBig = errors.New("sliceproto: file too large")

var jobIDPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

// ValidID reports whether s is a job id (16 lowercase hex digits).
func ValidID(s string) bool { return jobIDPattern.MatchString(s) }

// NewID returns a random job id.
func NewID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// JobDir is the directory of job id under root.
func JobDir(root, id string) string { return filepath.Join(root, id) }

// CheckDir verifies path is a real directory, not a symlink.
func CheckDir(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%w: %s", ErrNotRegular, filepath.Base(path))
	}
	return nil
}

// openRoot opens dir as a Root through its parent: the parent is opened as a Root first, dir must be a real
// directory there (not a symlink), and it is opened with parent.OpenRoot, so a name can never resolve to a
// directory outside the parent, even if it is swapped between the check and the open.
func openRoot(dir string) (*os.Root, error) {
	parent, err := os.OpenRoot(filepath.Dir(dir))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	base := filepath.Base(dir)
	fi, err := parent.Lstat(base)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%w: %s", ErrNotRegular, base)
	}
	return parent.OpenRoot(base)
}

// CheckRoot verifies the job volume root is safe to share with the slicer: a real directory owned by the
// running user, sticky (the slicer may fill it but not rename or delete the bridge's job directories) and not
// world-writable.
func CheckRoot(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%w: job root", ErrNotRegular)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Geteuid() {
		return errors.New("job root is not owned by the bridge user")
	}
	if fi.Mode()&os.ModeSticky == 0 {
		return errors.New("job root lacks the sticky bit (chmod 3770)")
	}
	if fi.Mode().Perm()&0o002 != 0 {
		return errors.New("job root is world-writable")
	}
	return nil
}

// mkdirIn creates name in r and sets its mode through the open handle, so the umask and a racing rename cannot
// change what is chmodded.
func mkdirIn(r *os.Root, name string, perm os.FileMode) error {
	if err := r.Mkdir(name, perm.Perm()); err != nil {
		return err
	}
	d, err := r.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		_ = r.Remove(name)
		return err
	}
	defer d.Close()
	// Group first: a chown clears the setgid bit that Chmod then sets.
	if err := inheritGroup(r, d); err != nil {
		_ = r.Remove(name)
		return err
	}
	if err := d.Chmod(perm); err != nil {
		_ = r.Remove(name)
		return err
	}
	return nil
}

// inheritGroup gives f the group of the directory r is rooted at. Setgid directories do this on most
// filesystems, but not on every one (Unraid's FUSE user shares keep the creator's group), and a job the
// other side cannot read hangs until it times out. The owner may chgrp to a group it belongs to, so no
// capability is needed; when that fails the caller fails loudly instead.
func inheritGroup(r *os.Root, f *os.File) error {
	parent, err := r.Stat(".")
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	want, ok1 := parent.Sys().(*syscall.Stat_t)
	have, ok2 := fi.Sys().(*syscall.Stat_t)
	if !ok1 || !ok2 || want.Gid == have.Gid {
		return nil
	}
	if err := f.Chown(-1, int(want.Gid)); err != nil {
		return fmt.Errorf("set group %d: %w", want.Gid, err)
	}
	return nil
}

// CreateJobDir makes a fresh job directory: group-writable and setgid so the slicer's gid can use it.
func CreateJobDir(root, id string) (string, error) {
	if !ValidID(id) {
		return "", errors.New("bad job id")
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer r.Close()
	if err := mkdirIn(r, id, 0o770|os.ModeSetgid); err != nil {
		return "", err
	}
	return JobDir(root, id), nil
}

// MkdirIn creates a subdirectory of a job directory with the exact mode.
func MkdirIn(dir, name string, perm os.FileMode) error {
	r, err := openRoot(dir)
	if err != nil {
		return err
	}
	defer r.Close()
	return mkdirIn(r, name, perm)
}

// RemoveJob deletes a job directory. A symlink in its place is removed without touching its target.
func RemoveJob(root, id string) error {
	if !ValidID(id) {
		return errors.New("bad job id")
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer r.Close()
	fi, err := r.Lstat(id)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return r.Remove(id)
	}
	return r.RemoveAll(id)
}

// RemoveAllIn deletes dir/name (a file or a tree) without leaving dir.
func RemoveAllIn(dir, name string) error {
	r, err := openRoot(dir)
	if err != nil {
		return err
	}
	defer r.Close()
	return r.RemoveAll(name)
}

// Move renames within a job directory.
func Move(dir, from, to string) error {
	r, err := openRoot(dir)
	if err != nil {
		return err
	}
	defer r.Close()
	return r.Rename(from, to)
}

// OpenRegular opens dir/name read-only without following a final symlink and without blocking on a FIFO,
// then requires a regular file. name may name a path below dir.
func OpenRegular(dir, name string) (*os.File, os.FileInfo, error) {
	r, err := openRoot(dir)
	if err != nil {
		return nil, nil, err
	}
	defer r.Close()
	f, err := r.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		// a final symlink gives ELOOP (O_NOFOLLOW); one pointing out of the job dir is refused by os.Root itself
		if errors.Is(err, syscall.ELOOP) || strings.Contains(err.Error(), "path escapes") {
			return nil, nil, fmt.Errorf("%w: %s", ErrNotRegular, name)
		}
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%w: %s", ErrNotRegular, name)
	}
	return f, fi, nil
}

// OpenRegularClose checks that dir/name is a plain file and closes it again.
func OpenRegularClose(dir, name string) (int64, bool, error) {
	f, fi, err := OpenRegular(dir, name)
	if err != nil {
		return 0, false, err
	}
	_ = f.Close()
	return fi.Size(), true, nil
}

// ReadFile reads dir/name fully, refusing symlinks, special files and anything over max bytes.
func ReadFile(dir, name string, max int64) ([]byte, error) {
	f, fi, err := OpenRegular(dir, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi.Size() > max {
		return nil, ErrTooBig
	}
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, ErrTooBig
	}
	return data, nil
}

// Exists reports whether dir/name is present as a regular file. A symlink never counts.
func Exists(dir, name string) bool {
	r, err := openRoot(dir)
	if err != nil {
		return false
	}
	defer r.Close()
	fi, err := r.Lstat(name)
	return err == nil && fi.Mode().IsRegular()
}

// WriteAtomic writes data to dir/name via a fresh temp file, fsync and rename.
func WriteAtomic(dir, name string, data []byte, perm os.FileMode) error {
	return WriteAtomicFrom(dir, name, bytes.NewReader(data), int64(len(data)), perm)
}

// WriteAtomicFrom streams r (at most max bytes; more fails) into dir/name atomically.
func WriteAtomicFrom(dir, name string, r io.Reader, max int64, perm os.FileMode) error {
	root, err := openRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	var rnd [6]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return err
	}
	tmp := "." + name + "." + hex.EncodeToString(rnd[:]) + ".tmp"
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, perm)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
			_ = root.Remove(tmp)
		}
	}()
	n, err := io.Copy(f, io.LimitReader(r, max+1))
	if err != nil {
		return err
	}
	if n > max {
		return ErrTooBig
	}
	if err := inheritGroup(root, f); err != nil {
		return err
	}
	if err := f.Chmod(perm); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := root.Rename(tmp, name); err != nil {
		return err
	}
	ok = true
	return nil
}

// Mark creates an empty marker file (READY, CANCEL, DONE) atomically.
func Mark(dir, name string) error { return WriteAtomic(dir, name, nil, 0o660) }

// Claim turns READY into CLAIMED by rename, so exactly one watcher wins. It reports false when there is
// nothing to claim (no READY, a symlinked READY, or already claimed).
func Claim(dir string) (bool, error) {
	if !Exists(dir, FileReady) || Exists(dir, FileClaimed) {
		return false, nil
	}
	if err := Move(dir, FileReady, FileClaimed); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// RequestCancel asks the watcher to stop the job.
func RequestCancel(dir string) error { return Mark(dir, FileCancel) }

// Canceled reports whether a cancel was requested.
func Canceled(dir string) bool { return Exists(dir, FileCancel) }

// ListJobs returns the job directories under root: valid ids that are real directories. Anything else
// (manifest.json, inputs, symlinks, stray names) is ignored.
func ListJobs(root string) ([]string, error) {
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range ents {
		if !ValidID(e.Name()) || e.Type()&os.ModeSymlink != 0 || !e.IsDir() {
			continue
		}
		ids = append(ids, e.Name())
	}
	return ids, nil
}
