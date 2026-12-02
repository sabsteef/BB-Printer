package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"lanbridge/internal/api"
	"lanbridge/internal/config"
)

func TestWireSlicerOffWithoutEnvOrFiles(t *testing.T) {
	d := deps{log: slog.New(slog.DiscardHandler)}
	cfg := config.Config{DataDir: t.TempDir()}
	if wireSlicer(context.Background(), cfg, d, nil, nil) != nil {
		t.Error("enabled without BRIDGE_SLICER_DIR")
	}
	cfg.SlicerDir = t.TempDir()
	var fs api.FileService
	if wireSlicer(context.Background(), cfg, d, fs, nil) != nil {
		t.Error("enabled without a files service")
	}
}

func TestSlicerDirFromEnv(t *testing.T) {
	cfg, err := config.FromEnv(func(k string) string {
		if k == "BRIDGE_SLICER_DIR" {
			return "/slicer-jobs"
		}
		return ""
	})
	if err != nil || cfg.SlicerDir != "/slicer-jobs" {
		t.Fatalf("%+v %v", cfg, err)
	}
	cfg, _ = config.FromEnv(func(string) string { return "" })
	if cfg.SlicerDir != "" {
		t.Error("slicer dir must default to off")
	}
	_ = os.Remove
	_ = filepath.Join
}

func TestWireSlicerRefusesAnUnsafeJobRoot(t *testing.T) {
	d := deps{log: slog.New(slog.DiscardHandler)}
	cfg := config.Config{DataDir: t.TempDir(), SlicerDir: t.TempDir()} // no sticky bit
	if err := checkJobRoot(cfg.SlicerDir); err == nil {
		t.Error("job root without the sticky bit accepted")
	}
	_ = os.Chmod(cfg.SlicerDir, 0o770|os.ModeSticky)
	if err := checkJobRoot(cfg.SlicerDir); err != nil {
		t.Errorf("safe root refused: %v", err)
	}
	_ = d
}
