package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"bbprinter/internal/api"
	"bbprinter/internal/config"
	"bbprinter/internal/files"
	"bbprinter/internal/history"
	"bbprinter/internal/printer"
)

// printerOptions exposes the manager's internal send path to the options and calibration endpoints.
type printerOptions struct {
	manager     *printer.Manager
	calibration bool
}

func (printerOptions) Enabled() bool                          { return true }
func (o printerOptions) CalibrationEnabled() bool             { return o.calibration }
func (o printerOptions) SendInternal(r printer.Request) error { return o.manager.SendInternal(r) }

// wireOptionsService returns nil without a printer manager, which keeps the routes off.
func wireOptionsService(cfg config.Config, d deps) api.OptionsService {
	if d.manager == nil {
		return nil
	}
	printer.EnableCalibration(cfg.Calibration)
	if cfg.Calibration && d.log != nil {
		d.log.Warn("calibration is ENABLED (BRIDGE_CALIBRATION or the admin page); command bits are not verified live")
	}
	return printerOptions{manager: d.manager, calibration: cfg.Calibration}
}

// thumbSource is the part of the file service the history thumbnails need.
type thumbSource interface {
	Thumbnail(ctx context.Context, st files.Storage, dir files.Dir, name string, plate int) ([]byte, error)
}

// historyService serves the stored jobs. Internal storage previews are kept on the bridge. USB ones
// come from the files cache, never while a print runs: an uncached
// 3MF would otherwise be fetched from the busy printer.
type historyService struct {
	*history.Store
	thumbs thumbSource
	busy   func() bool
}

func (historyService) Enabled() bool { return true }

func (h historyService) Thumbnail(ctx context.Context, e history.Entry) ([]byte, error) {
	if h.thumbs == nil {
		return nil, files.ErrNotFound
	}
	// LIVE: the stored file name is unconfirmed; the print flow names the job after the stem of either form.
	names := []string{e.File + ".gcode.3mf", e.File + ".3mf"}
	for _, name := range names { // kept on the bridge: no printer traffic
		if png, err := h.thumbs.Thumbnail(ctx, files.StorageEMMC, files.DirRoot, name, e.Plate); err == nil {
			return png, nil
		}
	}
	if h.busy() {
		return nil, files.ErrNotFound
	}
	var lastErr error = files.ErrNotFound
	for _, name := range names {
		png, err := h.thumbs.Thumbnail(ctx, files.StorageUSB, files.DirRoot, name, e.Plate)
		if err == nil {
			return png, nil
		}
		if errors.Is(err, files.ErrFetching) {
			return nil, err
		}
		lastErr = err
	}
	return nil, lastErr
}

// wireHistory starts the recorder and returns the history service; nil without a printer state.
func wireHistory(ctx context.Context, cfg config.Config, d deps, fs api.FileService) api.HistoryService {
	if d.store == nil {
		return nil
	}
	log := d.log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	store := history.Open(cfg.DataDir, log, time.Now)
	go history.NewRecorder(store, log).Run(ctx, d.store)
	svc := historyService{Store: store, busy: func() bool { return printState(d.store.Snapshot()).Active }}
	if t, ok := fs.(thumbSource); ok {
		svc.thumbs = t
	}
	return svc
}
