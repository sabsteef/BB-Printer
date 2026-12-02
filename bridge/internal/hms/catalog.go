package hms

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
)

const maxEntryBytes = 32 << 20 // guards against zip bombs; a model's hms.json is a few MB

type entry struct {
	Ecode string `json:"ecode"`
	Intro string `json:"intro"`
}

type section map[string]json.RawMessage // language -> []entry, plus a numeric "ver"

type packageFile struct {
	Data struct {
		DeviceHMS   section `json:"device_hms"`
		DeviceError section `json:"device_error"`
	} `json:"data"`
}

// Catalog holds one downloaded text package and lazily parses per model and language.
type Catalog struct {
	zip     *zip.Reader
	version string

	mu     sync.Mutex
	texts  map[string]map[string]string // "model/kind/lang" -> ecode -> text
	silent map[string]map[string]bool   // model -> codes without any text
}

func Open(data []byte, version string) (*Catalog, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("hms: open package: %w", err)
	}
	return &Catalog{zip: zr, version: version, texts: map[string]map[string]string{}, silent: map[string]map[string]bool{}}, nil
}

func (c *Catalog) Version() string { return c.version }

// Text returns the message for an ecode, preferring lang and falling back to English.
// model is the first three characters of the printer serial (e.g. "094" for an H2D).
func (c *Catalog) Text(model string, kind Kind, lang, ecode string) string {
	for _, l := range []string{lang, "en"} {
		texts, err := c.load(model, kind, l)
		if err != nil {
			continue
		}
		if t := texts[strings.ToUpper(ecode)]; t != "" {
			return t
		}
	}
	return ""
}

func (c *Catalog) load(model string, kind Kind, lang string) (map[string]string, error) {
	key := model + "/" + string(kind) + "/" + lang
	c.mu.Lock()
	defer c.mu.Unlock()
	if t, ok := c.texts[key]; ok {
		return t, nil
	}
	pkg, err := c.readModel(model)
	if err != nil {
		return nil, err
	}
	sec := pkg.Data.DeviceHMS
	if kind == KindPrintError {
		sec = pkg.Data.DeviceError
	}
	var entries []entry
	if raw, ok := sec[lang]; !ok || json.Unmarshal(raw, &entries) != nil {
		return nil, fmt.Errorf("hms: no %s texts for %s in %s", kind, lang, model)
	}
	texts := make(map[string]string, len(entries))
	for _, e := range entries {
		texts[strings.ToUpper(e.Ecode)] = e.Intro
	}
	c.texts[key] = texts
	return texts, nil
}

func (c *Catalog) readModel(model string) (*packageFile, error) {
	f, err := c.zip.Open(model + "/hms.json")
	if err != nil {
		return nil, fmt.Errorf("hms: model %q not in package: %w", model, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxEntryBytes+1))
	if err != nil {
		return nil, fmt.Errorf("hms: read model %q: %w", model, err)
	}
	if len(data) > maxEntryBytes {
		return nil, errors.New("hms: model file too large")
	}
	var pkg packageFile
	if err := json.Unmarshal(data, &pkg); err != nil {
		return nil, fmt.Errorf("hms: parse model %q: %w", model, err)
	}
	return &pkg, nil
}

// ModelOf returns the package folder for a printer serial.
func ModelOf(serial string) string {
	if len(serial) < 3 {
		return ""
	}
	return serial[:3]
}
