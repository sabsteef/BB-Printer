package main

import (
	"context"
	"errors"
	"log/slog"

	"lanbridge/internal/api"
	"lanbridge/internal/apns"
	"lanbridge/internal/auth"
	"lanbridge/internal/config"
	"lanbridge/internal/liveactivity"
)

// printerLabel names the printer in the activity; the bridge serves a single H2D.
const printerLabel = "H2D"

// notifyBackend joins the APNs credentials and the Live Activity token store for the API.
type notifyBackend struct {
	*apns.Provider
	tokens  *liveactivity.Store
	tracker *liveactivity.Tracker
}

func (n notifyBackend) APNsStatus() string { return n.tracker.Status() }

func (n notifyBackend) APNs() (apns.Settings, bool)         { return n.Provider.Status() }
func (n notifyBackend) ConfigureAPNs(s apns.Settings) error { return n.Provider.Configure(s) }
func (n notifyBackend) ClearAPNs() error                    { return n.Provider.Clear() }

func (n notifyBackend) PutToken(deviceID, kind, activityID, token string) error {
	if kind == "start" {
		return n.tokens.SetStart(deviceID, token)
	}
	err := n.tokens.SetUpdate(deviceID, activityID, token)
	if errors.Is(err, liveactivity.ErrTooManyTokens) {
		return api.ErrTokenLimit
	}
	return err
}

func (n notifyBackend) DeleteToken(deviceID, activityID string) error {
	return n.tokens.DeleteUpdate(deviceID, activityID)
}

// wireNotify returns nil without a token store, which keeps the Live Activity routes off. Otherwise it
// also starts the tracker that pushes printer progress.
func wireNotify(ctx context.Context, cfg config.Config, d deps) (api.NotifyService, error) {
	if d.tokens == nil || d.store == nil {
		return nil, nil
	}
	provider, err := apns.NewProvider(cfg.DataDir, apns.Options{Log: d.log})
	if err != nil {
		return nil, err
	}
	tracker := liveactivity.NewTracker(liveactivity.Config{
		Store:             d.tokens,
		Sender:            provider.Sender,
		PrinterName:       func() string { return printerLabel },
		DeviceActive:      deviceActive(d.auth),
		SettingsChangedAt: provider.Changed,
		Log:               d.log,
	})
	go tracker.Run(ctx, d.store)
	return notifyBackend{Provider: provider, tokens: d.tokens, tracker: tracker}, nil
}

// deviceActive adapts the auth service; without one every device counts as active.
func deviceActive(svc *auth.Service) func(string) (bool, error) {
	if svc == nil {
		return nil
	}
	return svc.DeviceActive
}

// dropTokensOnRevoke is the auth hook that stops pushes to a revoked device at once.
func dropTokensOnRevoke(tokens *liveactivity.Store, log *slog.Logger) func(string) {
	return func(id string) {
		if err := tokens.DeleteDevice(id); err != nil {
			log.Error("drop live activity tokens of revoked device failed", "err", err)
		}
	}
}
