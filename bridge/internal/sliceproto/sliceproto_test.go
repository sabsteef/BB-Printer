package sliceproto

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func goodRequest() Request {
	return Request{Version: 1, Input: FileIn3MF, Engine: EngineBS, Machine: "m-h2d-08", Process: "p-040", Filaments: []string{"f-pla"}, Plate: 1, BedType: "textured_plate"}
}

func TestRequestValidate(t *testing.T) {
	if err := goodRequest().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*Request){
		"version":  func(r *Request) { r.Version = 2 },
		"input":    func(r *Request) { r.Input = "../x" },
		"engine":   func(r *Request) { r.Engine = "cura" },
		"machine":  func(r *Request) { r.Machine = "A B" },
		"process":  func(r *Request) { r.Process = "" },
		"nofil":    func(r *Request) { r.Filaments = nil },
		"manyfil":  func(r *Request) { r.Filaments = make([]string, 9) },
		"filid":    func(r *Request) { r.Filaments = []string{"ok", "bad id;"} },
		"plate":    func(r *Request) { r.Plate = 100 },
		"negplate": func(r *Request) { r.Plate = -1 },
		"bed":      func(r *Request) { r.BedType = "gold" },
	} {
		r := goodRequest()
		mut(&r)
		if r.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestDecodeStrict(t *testing.T) {
	var r Request
	if err := DecodeStrict([]byte(`{"version":1,"bogus":1}`), 100, &r); err == nil {
		t.Error("unknown field accepted")
	}
	if err := DecodeStrict([]byte(`{"version":1} {}`), 100, &r); err == nil {
		t.Error("trailing value accepted")
	}
	if err := DecodeStrict([]byte(`{"version":1}`), 5, &r); err == nil {
		t.Error("oversize accepted")
	}
	if err := DecodeStrict([]byte(`{"version":1}`), 100, &r); err != nil || r.Version != 1 {
		t.Error(err)
	}
}

func TestSafeRelPath(t *testing.T) {
	for p, want := range map[string]bool{
		"machine/Bambu Lab H2D 0.8 nozzle.json": true, "a.json": true,
		"": false, "/abs": false, "../x": false, "a/../b": false, "a//b": false, "a;b": false, "a\\b": false,
		".": false, "..": false, "a\x00": false, "a\nb": false, "./a": false,
	} {
		if SafeRelPath(p) != want {
			t.Errorf("%q: want %v", p, want)
		}
	}
}

func TestManifestValidate(t *testing.T) {
	m := Manifest{Version: 1, Presets: []Preset{
		{ID: "m1", Kind: KindMachine, Name: "M", Engines: []string{"bs"}, Files: map[string]string{"bs": "m/M.json"}},
		{ID: "f1", Kind: KindFilament, Name: "F", Engines: []string{"bs", "orca"}},
	}}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	if p, ok := m.Find("f1"); !ok || !p.SupportsEngine("orca") || p.SupportsEngine("x") {
		t.Error("find / supports")
	}
	if _, ok := m.Find("zz"); ok {
		t.Error("found missing")
	}
	bad := map[string]func(*Manifest){
		"version": func(m *Manifest) { m.Version = 9 },
		"dup":     func(m *Manifest) { m.Presets[1].ID = "m1" },
		"kind":    func(m *Manifest) { m.Presets[0].Kind = "x" },
		"name":    func(m *Manifest) { m.Presets[0].Name = "" },
		"engine":  func(m *Manifest) { m.Presets[0].Engines = []string{"cura"} },
		"file":    func(m *Manifest) { m.Presets[0].Files = map[string]string{"bs": "../x"} },
		"fileeng": func(m *Manifest) { m.Presets[0].Files = map[string]string{"zz": "x"} },
	}
	for name, mut := range bad {
		c := Manifest{Version: 1, Presets: append([]Preset(nil), m.Presets...)}
		c.Presets[0].Files = map[string]string{"bs": "m/M.json"}
		mut(&c)
		if c.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestIDs(t *testing.T) {
	id, err := NewID()
	if err != nil || !ValidID(id) {
		t.Fatal(id, err)
	}
	for _, bad := range []string{"", "../etc", strings.Repeat("a", 17), "ABCDEF0123456789", "manifest.json"} {
		if ValidID(bad) {
			t.Errorf("%q valid", bad)
		}
	}
}

func TestJobDirProtocol(t *testing.T) {
	root := t.TempDir()
	if _, err := CreateJobDir(root, "nope"); err == nil {
		t.Error("bad id accepted")
	}
	dir, err := CreateJobDir(root, "0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CreateJobDir(root, "0123456789abcdef"); err == nil {
		t.Error("duplicate dir accepted")
	}
	if ok, _ := Claim(dir); ok {
		t.Error("claimed without READY")
	}
	if err := WriteAtomic(dir, FileRequest, []byte(`{"a":1}`), 0o660); err != nil {
		t.Fatal(err)
	}
	if err := Mark(dir, FileReady); err != nil {
		t.Fatal(err)
	}
	if ok, err := Claim(dir); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, _ := Claim(dir); ok {
		t.Error("second claim won")
	}
	if Exists(dir, FileReady) || !Exists(dir, FileClaimed) {
		t.Error("claim did not rename")
	}
	if Canceled(dir) {
		t.Error("cancel before request")
	}
	if err := RequestCancel(dir); err != nil || !Canceled(dir) {
		t.Fatal(err)
	}
	got, err := ReadFile(dir, FileRequest, 100)
	if err != nil || string(got) != `{"a":1}` {
		t.Fatal(string(got), err)
	}
	if _, err := ReadFile(dir, FileRequest, 3); !errors.Is(err, ErrTooBig) {
		t.Errorf("cap: %v", err)
	}
	// no stray temp files
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("leftover %s", e.Name())
		}
	}
	ids, err := ListJobs(root)
	if err != nil || len(ids) != 1 {
		t.Fatal(ids, err)
	}
}

func TestSymlinkAndSpecialRefusal(t *testing.T) {
	root := t.TempDir()
	dir := mustJobDir(t, root, "aaaaaaaaaaaaaaaa")
	secret := filepath.Join(root, "secret")
	_ = os.WriteFile(secret, []byte("x"), 0o600)
	if err := os.Symlink(secret, filepath.Join(dir, FileOutput)); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(dir, FileOutput, 10); !errors.Is(err, ErrNotRegular) {
		t.Errorf("symlink read: %v", err)
	}
	if _, _, err := OpenRegular(dir, FileOutput); !errors.Is(err, ErrNotRegular) {
		t.Errorf("symlink open: %v", err)
	}
	if Exists(dir, FileOutput) {
		t.Error("symlink counts as existing")
	}
	// READY as symlink is never claimed
	_ = os.Symlink(secret, filepath.Join(dir, FileReady))
	if ok, _ := Claim(dir); ok {
		t.Error("claimed a symlinked READY")
	}
	// directory where a file is expected
	_ = os.Mkdir(filepath.Join(dir, "d"), 0o700)
	if _, err := ReadFile(dir, "d", 10); !errors.Is(err, ErrNotRegular) {
		t.Errorf("dir read: %v", err)
	}
	// FIFO must not block
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(dir, "fifo", 10); !errors.Is(err, ErrNotRegular) {
		t.Errorf("fifo read: %v", err)
	}
	// a symlinked job dir and stray names are not listed
	_ = os.Symlink(dir, filepath.Join(root, "bbbbbbbbbbbbbbbb"))
	_ = os.WriteFile(filepath.Join(root, "manifest.json"), nil, 0o600)
	ids, _ := ListJobs(root)
	if len(ids) != 1 || ids[0] != "aaaaaaaaaaaaaaaa" {
		t.Errorf("ListJobs = %v", ids)
	}
	if err := CheckDir(filepath.Join(root, "bbbbbbbbbbbbbbbb")); err == nil {
		t.Error("symlinked dir passed CheckDir")
	}
	if err := CheckDir(dir); err != nil {
		t.Error(err)
	}
	if err := CheckDir(filepath.Join(root, "missing")); err == nil {
		t.Error("missing dir passed")
	}
}

func TestWriteAtomicLimits(t *testing.T) {
	dir := t.TempDir()
	if err := WriteAtomicFrom(dir, "x", bytes.NewReader(make([]byte, 20)), 10, 0o660); !errors.Is(err, ErrTooBig) {
		t.Errorf("want ErrTooBig, got %v", err)
	}
	if Exists(dir, "x") {
		t.Error("partial file left behind")
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 0 {
		t.Errorf("temp left: %v", ents)
	}
	// replaces an existing symlink instead of following it
	target := filepath.Join(dir, "target")
	_ = os.WriteFile(target, []byte("orig"), 0o600)
	_ = os.Symlink(target, filepath.Join(dir, "link"))
	if err := WriteAtomic(dir, "link", []byte("new"), 0o660); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "orig" {
		t.Error("write followed the symlink")
	}
	if err := WriteAtomic(filepath.Join(dir, "nodir"), "x", nil, 0o660); err == nil {
		t.Error("write into missing dir succeeded")
	}
}

func TestJobDirModeIsSetWithoutUmaskOrPathChmod(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	dir, err := CreateJobDir(t.TempDir(), "0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(dir)
	if fi.Mode().Perm() != 0o770 || fi.Mode()&os.ModeSetgid == 0 {
		t.Errorf("mode %v", fi.Mode())
	}
	if err := MkdirIn(dir, "work", 0o770); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "work")); fi.Mode().Perm() != 0o770 {
		t.Errorf("work mode %v", fi.Mode())
	}
	if err := MkdirIn(dir, "../escape", 0o770); err == nil {
		t.Error("MkdirIn left the job dir")
	}
}

func TestSymlinkedJobDirIsNeverEntered(t *testing.T) {
	root, elsewhere := t.TempDir(), t.TempDir()
	_ = os.WriteFile(filepath.Join(elsewhere, FileRequest), []byte(`{}`), 0o600)
	_ = os.WriteFile(filepath.Join(elsewhere, FileReady), nil, 0o600)
	_ = os.WriteFile(filepath.Join(elsewhere, "precious"), []byte("keep"), 0o600)
	link := filepath.Join(root, "aaaaaaaaaaaaaaaa")
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(link, FileRequest, 100); err == nil {
		t.Error("read through a symlinked job dir")
	}
	if Exists(link, FileRequest) {
		t.Error("Exists followed the job dir symlink")
	}
	if err := WriteAtomic(link, "pwned", []byte("x"), 0o660); err == nil {
		t.Error("write through a symlinked job dir")
	}
	if ok, _ := Claim(link); ok {
		t.Error("claimed through a symlinked job dir")
	}
	if err := RemoveJob(root, "aaaaaaaaaaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(elsewhere, "precious")); err != nil {
		t.Error("RemoveJob followed the symlink")
	}
	if _, err := os.Lstat(link); err == nil {
		t.Error("symlink itself not removed")
	}
	if _, err := os.Stat(filepath.Join(elsewhere, "pwned")); err == nil {
		t.Error("file written outside")
	}
}

func TestRemoveAllInStaysInside(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "precious"), []byte("keep"), 0o600)
	_ = os.MkdirAll(filepath.Join(dir, "work", "sub"), 0o770)
	_ = os.WriteFile(filepath.Join(dir, "work", "sub", "f"), nil, 0o600)
	_ = os.Symlink(outside, filepath.Join(dir, "work", "link"))
	if err := RemoveAllIn(dir, "work"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "work")); err == nil {
		t.Error("work not removed")
	}
	if _, err := os.Stat(filepath.Join(outside, "precious")); err != nil {
		t.Error("removal followed a symlink out of the job dir")
	}
	if err := RemoveAllIn(dir, "../x"); err == nil {
		t.Error("RemoveAllIn accepted an escaping name")
	}
	// real job dir removal, and a missing one is not an error
	root := t.TempDir()
	d := mustJobDir(t, root, "bbbbbbbbbbbbbbbb")
	_ = os.WriteFile(filepath.Join(d, "x"), nil, 0o600)
	if err := RemoveJob(root, "bbbbbbbbbbbbbbbb"); err != nil || RemoveJob(root, "bbbbbbbbbbbbbbbb") != nil {
		t.Error("RemoveJob")
	}
	if err := RemoveJob(root, "../x"); err == nil {
		t.Error("RemoveJob accepted a bad id")
	}
}

func TestMoveWithinJobDir(t *testing.T) {
	dir := t.TempDir()
	_ = os.Mkdir(filepath.Join(dir, "work"), 0o770)
	_ = os.WriteFile(filepath.Join(dir, "work", "out.3mf"), []byte("data"), 0o600)
	f, fi, err := OpenRegular(dir, "work/out.3mf")
	if err != nil || fi.Size() != 4 {
		t.Fatal(err)
	}
	if err := f.Chmod(0o660); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if err := Move(dir, "work/out.3mf", "out.gcode.3mf"); err != nil {
		t.Fatal(err)
	}
	if b, _ := ReadFile(dir, "out.gcode.3mf", 10); string(b) != "data" {
		t.Error("moved file")
	}
	if err := Move(dir, "../x", "y"); err == nil {
		t.Error("Move accepted an escaping source")
	}
}

// mustJobDir creates a job directory or stops the test: a silent failure would leave an empty path and the
// following writes would land in the working directory.
func mustJobDir(t testing.TB, root, id string) string {
	t.Helper()
	dir, err := CreateJobDir(root, id)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestCheckRoot(t *testing.T) {
	d := t.TempDir()
	if err := CheckRoot(d); err == nil {
		t.Error("a plain directory (no sticky bit) accepted as the job root")
	}
	if err := os.Chmod(d, 0o770|os.ModeSticky|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if err := CheckRoot(d); err != nil {
		t.Errorf("sticky root owned by us: %v", err)
	}
	if err := os.Chmod(d, 0o777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if err := CheckRoot(d); err == nil {
		t.Error("world-writable root accepted")
	}
	_ = os.Chmod(d, 0o770|os.ModeSticky)
	link := filepath.Join(t.TempDir(), "link")
	_ = os.Symlink(d, link)
	if err := CheckRoot(link); err == nil {
		t.Error("symlinked root accepted")
	}
	if err := CheckRoot(filepath.Join(d, "missing")); err == nil {
		t.Error("missing root accepted")
	}
	f := filepath.Join(t.TempDir(), "file")
	_ = os.WriteFile(f, nil, 0o600)
	if err := CheckRoot(f); err == nil {
		t.Error("file accepted as root")
	}
}

func TestJobDirOpensThroughTheParentRoot(t *testing.T) {
	root := t.TempDir()
	real := mustJobDir(t, root, "aaaaaaaaaaaaaaaa")
	_ = os.WriteFile(filepath.Join(real, "request.json"), []byte("{}"), 0o660)
	// a sibling symlink inside the same root must not alias another job's directory
	if err := os.Symlink(real, filepath.Join(root, "bbbbbbbbbbbbbbbb")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(filepath.Join(root, "bbbbbbbbbbbbbbbb"), "request.json", 10); err == nil {
		t.Error("a job id aliased another job's directory through a symlink")
	}
}

// Job dirs and files take the group of the job root even where setgid is not inherited (Unraid FUSE shares).
func TestJobDirTakesRootGroup(t *testing.T) {
	groups, err := os.Getgroups()
	if err != nil {
		t.Skip(err)
	}
	other := -1
	for _, g := range groups {
		if g != os.Getgid() {
			other = g
			break
		}
	}
	if other < 0 {
		t.Skip("process has no secondary group")
	}
	root := t.TempDir()
	if err := os.Chown(root, -1, other); err != nil {
		t.Skip(err)
	}
	dir := mustJobDir(t, root, "0123456789abcdef")
	if err := WriteAtomic(dir, "request.json", []byte("{}"), 0o660); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{dir, filepath.Join(dir, "request.json")} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if gid := int(fi.Sys().(*syscall.Stat_t).Gid); gid != other {
			t.Errorf("%s gid %d, want %d", p, gid, other)
		}
	}
	if fi, _ := os.Stat(dir); fi.Mode()&os.ModeSetgid == 0 {
		t.Errorf("job dir lost setgid: %v", fi.Mode())
	}
}
