package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
)

const projectSettingsEntry = "Metadata/project_settings.config"

// perFilamentKeys are the project_settings arrays that must hold one entry per filament, or Bambu Studio
// segfaults in FilamentGroup (spike 2, finding 3).
var perFilamentKeys = []string{"filament_colour", "filament_map", "filament_map_2", "filament_nozzle_map", "filament_volume_map"}

const (
	flushDefault  = "280" // BS default flush volume between two different filaments
	maxStubBytes  = 4 << 20
	wipeTowerX    = "260" // inside the overlap of both nozzle areas (x 25..325); default 15 is unreachable
	wipeTowerY    = "220"
	maxZipEntries = 4000
)

// projectSettingsStub returns the project_settings.config Bambu Studio needs for a geometry-only 3MF holding n
// filaments. With a template (BS's own export of a slice, resized here) every other key keeps a sane value;
// without one only the keys spike 2 proved necessary are produced. LIVE: the minimal form is unverified.
func projectSettingsStub(tpl []byte, n int) ([]byte, error) {
	if n < 1 || n > 64 {
		return nil, errors.New("bad filament count")
	}
	m := map[string]any{}
	if len(tpl) > 0 {
		if err := json.Unmarshal(tpl, &m); err != nil {
			return nil, fmt.Errorf("stub template: %w", err)
		}
	} else {
		m["filament_map_mode"] = "Auto For Flush"
	}
	for _, k := range perFilamentKeys {
		def := map[string]string{"filament_colour": "#FFFFFF", "filament_map": "1", "filament_map_2": "1", "filament_nozzle_map": "0", "filament_volume_map": "0"}[k]
		if _, ok := m[k]; ok || len(tpl) == 0 {
			m[k] = resize(m[k], n, def)
		}
	}
	m["flush_volumes_matrix"] = flushMatrix(n)
	m["flush_volumes_vector"] = repeat("140", 2*n)
	m["flush_multiplier"] = []string{"1", "1"}
	m["wipe_tower_x"] = shape(m["wipe_tower_x"], wipeTowerX)
	m["wipe_tower_y"] = shape(m["wipe_tower_y"], wipeTowerY)
	return json.MarshalIndent(m, "", "    ")
}

// resize makes v an array of n strings, cycling the existing entries or using def.
func resize(v any, n int, def string) []string {
	var src []string
	if arr, ok := v.([]any); ok {
		for _, e := range arr {
			if s, ok := e.(string); ok {
				src = append(src, s)
			}
		}
	}
	if len(src) == 0 {
		src = []string{def}
	}
	out := make([]string, n)
	for i := range out {
		out[i] = src[i%len(src)]
	}
	return out
}

// shape keeps the template's scalar-or-array form of a value and replaces its content.
func shape(old any, val string) any {
	if _, ok := old.([]any); ok {
		return []string{val}
	}
	if _, ok := old.(string); ok {
		return val
	}
	return []string{val}
}

func repeat(s string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = s
	}
	return out
}

// flushMatrix is 2 extruders x n x n, zero on the diagonal.
func flushMatrix(n int) []string {
	out := make([]string, 0, 2*n*n)
	for range 2 {
		for i := range n {
			for j := range n {
				if i == j {
					out = append(out, "0")
				} else {
					out = append(out, flushDefault)
				}
			}
		}
	}
	return out
}

// injectStub copies src to dst without recompressing, replacing any project_settings.config with stub.
func injectStub(src, dst string, stub []byte) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	zr, err := zip.NewReader(in, fi.Size())
	if err != nil {
		return fmt.Errorf("input is not a zip: %w", err)
	}
	if len(zr.File) > maxZipEntries {
		return errors.New("too many entries")
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o660)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(out)
	for _, f := range zr.File {
		if f.Name == projectSettingsEntry {
			continue
		}
		if err := zw.Copy(f); err != nil {
			_ = out.Close()
			return err
		}
	}
	w, err := zw.Create(projectSettingsEntry)
	if err == nil {
		_, err = io.Copy(w, bytes.NewReader(stub))
	}
	if err == nil {
		err = zw.Close()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

func itoa(n int) string { return strconv.Itoa(n) }
