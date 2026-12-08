package main

import (
	"context"
	"strconv"
	"strings"

	"bbprinter/internal/api"
	"bbprinter/internal/config"
	"bbprinter/internal/files"
	"bbprinter/internal/ftps"
	"bbprinter/internal/printer"
	"bbprinter/internal/threemf"
	"bbprinter/internal/tunnel"
)

// wireFiles builds the printer storage backend: one pinned FTPS session, dialed on demand.
func wireFiles(ctx context.Context, cfg config.Config, d deps) (api.FileService, error) {
	pool := ftps.NewPool(func() (ftps.Client, error) {
		p, ok := d.manager.Printer()
		if !ok {
			return nil, ftps.ErrNotConfigured
		}
		conn, err := ftps.Dial(p, d.pins)
		if err != nil {
			return nil, err
		}
		return conn, nil
	}, ftps.PoolOptions{})
	svc, err := files.New(ctx, files.Options{
		DataDir:        cfg.DataDir,
		Pool:           pool,
		Limits:         threemf.DefaultLimits(),
		StoragePresent: func() (bool, bool) { return storagePresent(d.store.Snapshot()) },
		Printing:       func() files.PrintState { return printState(d.store.Snapshot()) },
		Log:            d.log,
		EMMC: tunnel.NewClient(func() (tunnel.Target, bool) {
			p, ok := d.manager.Printer()
			return tunnel.Target{Host: p.Host, AccessCode: p.AccessCode}, ok
		}, d.pins),
		EMMCCapable: func() bool { return emmcCapable(d.store.Snapshot()) },
	})
	if err != nil {
		return nil, err
	}
	go func() {
		<-ctx.Done()
		pool.Close()
	}()
	return svc, nil
}

// storagePresent reads the printer's sdcard flag. known is false until the printer has reported it.
func storagePresent(snap printer.Snapshot) (present, known bool) {
	pr, ok := snap.State["print"].(map[string]any)
	if !ok {
		return false, false
	}
	v, ok := pr["sdcard"].(bool)
	return v, ok
}

// emmcCapable reads print.fun2, a hex string of capability bits; bit 0 means the printer can print from its
// internal storage (eMMC). LIVE: bit meaning taken from the Bambu networking library, unconfirmed on an H2D.
func emmcCapable(snap printer.Snapshot) bool {
	pr, ok := snap.State["print"].(map[string]any)
	if !ok {
		return false
	}
	s, ok := pr["fun2"].(string)
	if !ok {
		return false
	}
	v, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(s), "0x"), 16, 64)
	return err == nil && v&1 == 1
}

// printState reads the running job from the printer's report: gcode_state says whether a print is
// active, gcode_file and subtask_name say which file it is. LIVE: the exact values an H2D reports
// for a print started from USB storage are unconfirmed; unknown state counts as not printing.
func printState(snap printer.Snapshot) files.PrintState {
	pr, ok := snap.State["print"].(map[string]any)
	if !ok {
		return files.PrintState{}
	}
	state, _ := pr["gcode_state"].(string)
	var names []string
	for _, k := range []string{"gcode_file", "subtask_name"} {
		if v, ok := pr[k].(string); ok && v != "" {
			names = append(names, v)
		}
	}
	switch strings.ToUpper(state) {
	case "RUNNING", "PAUSE", "PREPARE", "SLICING":
		return files.PrintState{Active: true, Files: names}
	}
	return files.PrintState{}
}
