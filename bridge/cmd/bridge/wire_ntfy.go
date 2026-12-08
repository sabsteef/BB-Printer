package main

import (
	"context"

	"bbprinter/internal/api"
	"bbprinter/internal/camera"
	"bbprinter/internal/config"
	"bbprinter/internal/hms"
	"bbprinter/internal/ntfy"
)

// snapshotMax mirrors the ntfy attachment cap; the camera read stops one byte past it.
const snapshotMax = 2 << 20

// ntfySnapshot returns the camera frame fetcher, or nil without a camera.
func ntfySnapshot(cfg config.Config) func(context.Context) ([]byte, error) {
	if cfg.Go2RTC == nil {
		return nil
	}
	return func(ctx context.Context) ([]byte, error) { return camera.Snapshot(ctx, cfg.Go2RTC, snapshotMax) }
}

// wireNtfy starts the printer event detector and exposes the settings routes. It returns nil without a service.
func wireNtfy(ctx context.Context, _ config.Config, d deps) (api.NtfyService, error) {
	if d.ntfy == nil || d.store == nil {
		return nil, nil
	}
	det := ntfy.NewDetector(hmsText(d))
	if d.log != nil {
		det.Log = d.log
	}
	det.Lang = d.ntfy.Language
	go det.Run(ctx, d.store, d.ntfy)
	return d.ntfy, nil
}

// hmsText looks codes up for the configured printer model; it answers "" while that is unknown.
func hmsText(d deps) ntfy.TextFunc {
	if d.hmsTexts == nil || d.manager == nil {
		return nil
	}
	return func(kind hms.Kind, ecode, lang string) string {
		p, ok := d.manager.Printer()
		if !ok {
			return ""
		}
		return d.hmsTexts.Text(hms.ModelOf(p.Serial), kind, lang, ecode)
	}
}
