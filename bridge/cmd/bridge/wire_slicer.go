package main

import (
	"context"
	"os"
	"path/filepath"

	"bbprinter/internal/api"
	"bbprinter/internal/config"
	"bbprinter/internal/files"
	"bbprinter/internal/makerworld"
	"bbprinter/internal/slicejob"
	"bbprinter/internal/sliceproto"
	"bbprinter/internal/threemf"
)

// wireSlicer builds "slice and print" on top of the files service. BRIDGE_SLICER_DIR absent means the feature is
// off; a directory that is not usable turns it off with an error in the log rather than stopping the bridge.
// The slicer volume holds job files only: scratch space for downloads and inputs lives in the bridge's own data
// directory and is never shared.
func wireSlicer(_ context.Context, cfg config.Config, d deps, fs api.FileService, mw api.MakerWorldService) api.SliceService {
	if cfg.SlicerDir == "" {
		return nil
	}
	up, ok := fs.(*files.Service)
	if !ok || up == nil {
		d.log.Error("slicer disabled: the files service is not available")
		return nil
	}
	if fi, err := os.Stat(cfg.SlicerDir); err != nil || !fi.IsDir() {
		d.log.Error("slicer disabled: BRIDGE_SLICER_DIR is not a directory")
		return nil
	}
	if err := checkJobRoot(cfg.SlicerDir); err != nil {
		d.log.Error("slicer disabled: unsafe job volume", "err", err)
		return nil
	}
	o := slicejob.Options{Dir: cfg.SlicerDir, WorkDir: filepath.Join(cfg.DataDir, "slicer-work"), Up: up, Limits: threemf.DefaultLimits(), Log: d.log,
		PrinterState: func() map[string]any { return d.store.Snapshot().State }}
	if src, ok := mw.(*makerworld.Service); ok && src != nil {
		o.Source = src
	}
	svc, err := slicejob.New(o)
	if err != nil {
		d.log.Error("slicer disabled", "err", err)
		return nil
	}
	d.log.Info("slicer enabled", "dir", cfg.SlicerDir)
	return svc
}

// checkJobRoot refuses to enable slicing on a job volume the slicer could use to tamper with the bridge's files.
func checkJobRoot(dir string) error { return sliceproto.CheckRoot(dir) }
