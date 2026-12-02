package main

import (
	"context"
	"log/slog"

	"lanbridge/internal/api"
	"lanbridge/internal/auth"
	"lanbridge/internal/config"
	"lanbridge/internal/liveactivity"
	"lanbridge/internal/ntfy"
	"lanbridge/internal/printer"
	"lanbridge/internal/tlspin"
)

// deps are the shared services feature backends may use.
type deps struct {
	manager *printer.Manager
	store   *printer.Store
	pins    *tlspin.Store
	auth    *auth.Service
	tokens  *liveactivity.Store
	ntfy    *ntfy.Service
	// hmsTexts resolves printer error codes; may be nil.
	hmsTexts api.HMSTexts
	log      *slog.Logger
}

// wireOptions builds every feature backend once and adds it to base.
func wireOptions(ctx context.Context, cfg config.Config, d deps, base api.Options) (api.Options, error) {
	opts := base
	var err error
	if opts.Files, err = wireFiles(ctx, cfg, d); err != nil {
		return api.Options{}, err
	}
	if opts.Prints, err = wirePrint(ctx, cfg, d, opts.Files); err != nil {
		return api.Options{}, err
	}
	if opts.HMSActions, err = wireHMS(ctx, cfg, d); err != nil {
		return api.Options{}, err
	}
	if opts.Notify, err = wireNotify(ctx, cfg, d); err != nil {
		return api.Options{}, err
	}
	if opts.Ntfy, err = wireNtfy(ctx, cfg, d); err != nil {
		return api.Options{}, err
	}
	if opts.BridgeSettings, err = wireSettings(ctx, cfg, d); err != nil {
		return api.Options{}, err
	}
	if opts.MakerWorld, err = wireMakerWorld(ctx, cfg, d, opts.Files); err != nil {
		return api.Options{}, err
	}
	if sl := wireSlicer(ctx, cfg, d, opts.Files, opts.MakerWorld); sl != nil {
		opts.Slicer = sl
	}
	opts.PrinterCheck = wirePrinterCheck(d)
	opts.Options = wireOptionsService(cfg, d)
	opts.History = wireHistory(ctx, cfg, d, opts.Files)
	return opts, nil
}
