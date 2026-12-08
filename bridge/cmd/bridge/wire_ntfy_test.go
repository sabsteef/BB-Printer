package main

import (
	"context"
	"log/slog"
	"testing"

	"bbprinter/internal/config"
	"bbprinter/internal/ntfy"
	"bbprinter/internal/printer"
)

func TestWireNtfyIsOffWithoutService(t *testing.T) {
	got, err := wireNtfy(context.Background(), config.Config{}, deps{store: printer.NewStore()})
	if err != nil || got != nil {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestWireNtfyExposesTheService(t *testing.T) {
	svc := ntfy.NewService(ntfy.Options{DataDir: t.TempDir(), Log: slog.New(slog.DiscardHandler)})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got, err := wireNtfy(ctx, config.Config{}, deps{store: printer.NewStore(), ntfy: svc})
	if err != nil || got == nil || !got.Enabled() {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestNtfySnapshotNeedsCamera(t *testing.T) {
	if ntfySnapshot(config.Config{}) != nil {
		t.Fatal("snapshot fetcher without camera")
	}
}

func TestHMSTextNeedsPrinterAndTexts(t *testing.T) {
	if hmsText(deps{}) != nil {
		t.Fatal("text func without sources")
	}
}
