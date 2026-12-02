package main

import (
	"context"
	"errors"
	"testing"

	"lanbridge/internal/files"
	"lanbridge/internal/history"
)

type fakeThumbs struct {
	names []string // asked of the USB storage
	emmc  map[string][]byte
	png   map[string][]byte
	err   error
}

func (f *fakeThumbs) Thumbnail(_ context.Context, st files.Storage, _ files.Dir, name string, _ int) ([]byte, error) {
	if st == files.StorageEMMC {
		if p, ok := f.emmc[name]; ok {
			return p, nil
		}
		return nil, files.ErrNotFound
	}
	f.names = append(f.names, name)
	if p, ok := f.png[name]; ok {
		return p, nil
	}
	if f.err != nil {
		return nil, f.err
	}
	return nil, files.ErrNotFound
}

func TestHistoryThumbnailNeverTouchesBusyPrinter(t *testing.T) {
	f := &fakeThumbs{png: map[string][]byte{"a.3mf": []byte("x")}}
	h := historyService{thumbs: f, busy: func() bool { return true }}
	if _, err := h.Thumbnail(context.Background(), history.Entry{File: "a", Plate: 1}); !errors.Is(err, files.ErrNotFound) {
		t.Fatalf("err %v", err)
	}
	if len(f.names) != 0 {
		t.Fatal("printer storage must not be asked while printing")
	}
}

func TestHistoryThumbnailTriesBothNames(t *testing.T) {
	f := &fakeThumbs{png: map[string][]byte{"a.3mf": []byte("x")}}
	h := historyService{thumbs: f, busy: func() bool { return false }}
	png, err := h.Thumbnail(context.Background(), history.Entry{File: "a", Plate: 1})
	if err != nil || string(png) != "x" || len(f.names) != 2 {
		t.Fatalf("png %q err %v names %v", png, err, f.names)
	}
}

func TestHistoryThumbnailFetchingStops(t *testing.T) {
	f := &fakeThumbs{err: files.ErrFetching}
	h := historyService{thumbs: f, busy: func() bool { return false }}
	if _, err := h.Thumbnail(context.Background(), history.Entry{File: "a"}); !errors.Is(err, files.ErrFetching) || len(f.names) != 1 {
		t.Fatalf("err %v names %v", err, f.names)
	}
}

// Previews of internal storage files are kept on the bridge, so they also show while the printer prints.
func TestHistoryThumbnailFromInternalStorage(t *testing.T) {
	for _, busy := range []bool{false, true} {
		f := &fakeThumbs{emmc: map[string][]byte{"a.gcode.3mf": []byte("x")}}
		h := historyService{thumbs: f, busy: func() bool { return busy }}
		png, err := h.Thumbnail(context.Background(), history.Entry{File: "a", Plate: 1})
		if err != nil || string(png) != "x" || len(f.names) != 0 {
			t.Errorf("busy=%v: png %q err %v usb %v", busy, png, err, f.names)
		}
	}
}
