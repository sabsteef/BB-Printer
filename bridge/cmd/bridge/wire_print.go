package main

import (
	"context"

	"lanbridge/internal/api"
	"lanbridge/internal/config"
	"lanbridge/internal/files"
	"lanbridge/internal/printer"
)

// printService joins the file backend (3MF metadata) and the printer session (project_file).
type printService struct {
	files api.FileService
	mgr   *printer.Manager
	start bool
}

func (p printService) StartEnabled() bool { return p.start }

func (printService) Enabled() bool { return true }

func (p printService) Meta(ctx context.Context, st files.Storage, dir files.Dir, name string) (files.FileMeta, error) {
	return p.files.Meta(ctx, st, dir, name)
}

func (p printService) SendInternal(r printer.Request) error { return p.mgr.SendInternal(r) }

func (p printService) Serial() (string, bool) {
	pr, ok := p.mgr.Printer()
	return pr.Serial, ok
}

// wirePrint builds print start on top of the file service; without files there is nothing to print from.
func wirePrint(_ context.Context, cfg config.Config, d deps, fs api.FileService) (api.PrintService, error) {
	if fs == nil || !fs.Enabled() {
		return nil, nil
	}
	printer.EnablePrintStart(cfg.PrintStart)
	if cfg.PrintStart {
		d.log.Warn("print start is ENABLED (BRIDGE_PRINT_START=1), a temporary operator switch")
	}
	return printService{files: fs, mgr: d.manager, start: cfg.PrintStart}, nil
}
