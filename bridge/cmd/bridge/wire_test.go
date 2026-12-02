package main

import (
	"context"
	"log/slog"
	"testing"

	"lanbridge/internal/api"
	"lanbridge/internal/config"
	"lanbridge/internal/printer"
)

func TestWireOptionsKeepsBaseAndLeavesUnbuiltFeaturesOff(t *testing.T) {
	cfg, err := config.FromEnv(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = t.TempDir()
	texts := struct{ api.HMSTexts }{}
	d := deps{store: printer.NewStore(), log: slog.New(slog.DiscardHandler)}

	opts, err := wireOptions(context.Background(), cfg, d, api.Options{HMS: texts})
	if err != nil {
		t.Fatal(err)
	}
	if opts.HMS != texts {
		t.Fatal("base options must be kept")
	}
	if (opts.Files != nil) != (opts.Prints != nil) {
		t.Fatal("print start is wired exactly when the file backend is")
	}
	if opts.HMSActions != nil || opts.Notify != nil || opts.BridgeSettings != nil {
		t.Fatalf("feature backends should be off until implemented: %+v", opts)
	}
}
