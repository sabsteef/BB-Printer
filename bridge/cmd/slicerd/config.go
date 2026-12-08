// Command slicerd is the slicer container's entry point: a watcher that polls the shared job volume, runs
// Bambu Studio or OrcaSlicer on one job at a time and reports back through files. Stdlib only, no network.
//
// Environment (defaults match the image layout; paths for tests and other layouts):
//
//	SLICER_JOBS / SLICERD_JOBS   job volume (/jobs)
//	SLICER_CFG              config root (/cfg); manifest at <cfg>/manifest.json, republished to <jobs>/manifest.json
//	SLICERD_MANIFEST        explicit manifest path
//	SLICER_ENGINES          enabled engines, comma separated (bs,orca)
//	SLICERD_BS_BIN          engine wrapper (/opt/bin/bambu-studio; sets its own library path)
//	SLICERD_BS_STUB         optional project_settings template (/cfg/bs/project_settings.tpl.json)
//	SLICERD_ORCA_BIN        engine wrapper (/opt/bin/orca-slicer; adds --datadir itself)
//	SLICERD_BS_LIB, SLICERD_ORCA_LIB, SLICERD_ORCA_DATADIR  optional, empty by default
//
// Preset files come from the manifest ("files", relative to the config root).
//
//	SLICERD_XVFB            Xvfb binary, empty = do not start one (Xvfb)
//	SLICERD_DISPLAY         display for the engines (:99)
//	SLICERD_TIMEOUT_BS      seconds, may only lower the 300 s cap
//	SLICERD_TIMEOUT_ORCA    seconds, may only lower the 600 s cap
package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"bbprinter/internal/sliceproto"
)

// Wall-clock caps per engine (spec section 1).
const (
	maxTimeoutBS   = 300 * time.Second
	maxTimeoutOrca = 600 * time.Second
	// maxOutputBytes bounds what the watcher accepts from an engine; the bridge applies the printer's own cap.
	maxOutputBytes = 200 << 20
	maxEngineJSON  = 1 << 20
)

// Engine describes one slicer binary and where its presets live.
type Engine struct {
	Name       string
	Bin        string
	LibPath    string // LD_LIBRARY_PATH for this engine only
	PresetRoot string
	DataDir    string // Orca --datadir
	StubPath   string // BS project_settings template, optional
	Timeout    time.Duration
}

// Config is the watcher configuration.
type Config struct {
	Jobs      string
	Manifest  string
	Engines   map[string]Engine
	Poll      time.Duration // job directory scan and cancel check
	Heartbeat time.Duration // status.json / watcher.json rewrite
	KillGrace time.Duration // TERM to KILL
	// RetainDone keeps a finished job directory this long when the bridge never collects it.
	RetainDone time.Duration
	// OrphanAge removes job directories that never became READY after this long.
	OrphanAge time.Duration
	Display   string
	ExtraEnv  []string // appended to the engine environment (tests)
	Xvfb      XvfbConfig
	// Scrub lists directories emptied after every job ($HOME and /tmp); Reap kills every process left in the
	// container. Reap is only set when running as PID 1, where kill(-1) cannot hit anything outside the container.
	Scrub []string
	Reap  func()
	Log   *slog.Logger
	Now   func() time.Time
}

// ConfigFromEnv builds the production configuration.
func ConfigFromEnv(getenv func(string) string) (Config, error) {
	def := func(k, d string) string {
		if v := getenv(k); v != "" {
			return v
		}
		return d
	}
	cfgRoot := def("SLICER_CFG", "/cfg")
	c := Config{
		Jobs:       def("SLICERD_JOBS", def("SLICER_JOBS", "/jobs")),
		Manifest:   def("SLICERD_MANIFEST", cfgRoot+"/manifest.json"),
		Engines:    map[string]Engine{},
		Poll:       500 * time.Millisecond,
		Heartbeat:  2 * time.Second,
		KillGrace:  5 * time.Second,
		RetainDone: time.Hour,
		OrphanAge:  10 * time.Minute,
		Display:    def("SLICERD_DISPLAY", ":99"),
		Log:        slog.Default(),
		Now:        time.Now,
	}
	for _, d := range []string{getenv("HOME"), "/tmp"} {
		if d != "" && d != "/" {
			c.Scrub = append(c.Scrub, d)
		}
	}
	if os.Getpid() == 1 {
		c.Reap = func() { reapAll() }
	}
	c.Xvfb = XvfbConfig{Bin: def("SLICERD_XVFB", "Xvfb"), Display: c.Display, SocketDir: "/tmp/.X11-unix", Wait: 10 * time.Second}
	for _, name := range strings.Split(def("SLICER_ENGINES", "bs,orca"), ",") {
		name = strings.TrimSpace(name)
		switch name {
		case sliceproto.EngineBS:
			c.Engines[name] = Engine{
				Name: name, Bin: def("SLICERD_BS_BIN", "/opt/bin/bambu-studio"), LibPath: getenv("SLICERD_BS_LIB"),
				PresetRoot: cfgRoot, StubPath: def("SLICERD_BS_STUB", cfgRoot+"/bs/project_settings.tpl.json"),
				Timeout: lowered(getenv("SLICERD_TIMEOUT_BS"), maxTimeoutBS),
			}
		case sliceproto.EngineOrca:
			c.Engines[name] = Engine{
				Name: name, Bin: def("SLICERD_ORCA_BIN", "/opt/bin/orca-slicer"), LibPath: getenv("SLICERD_ORCA_LIB"),
				PresetRoot: cfgRoot, DataDir: getenv("SLICERD_ORCA_DATADIR"),
				Timeout: lowered(getenv("SLICERD_TIMEOUT_ORCA"), maxTimeoutOrca),
			}
		case "":
		default:
			return Config{}, fmt.Errorf("unknown engine %q in SLICER_ENGINES", name)
		}
	}
	return c, c.Check()
}

// lowered parses seconds and never exceeds the cap.
func lowered(raw string, cap time.Duration) time.Duration {
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return cap
	}
	return min(time.Duration(n)*time.Second, cap)
}

// Check rejects configurations the watcher cannot run safely.
func (c Config) Check() error {
	if len(c.Engines) == 0 {
		return errors.New("no engine enabled")
	}
	if c.Jobs == "" || strings.ContainsAny(c.Jobs, ";\x00") {
		return errors.New("bad jobs directory")
	}
	for _, d := range c.Scrub {
		if !filepath.IsAbs(d) || filepath.Clean(d) == "/" || strings.ContainsRune(d, 0) {
			return fmt.Errorf("unsafe scrub directory %q", d)
		}
	}
	for _, e := range c.Engines {
		if e.Bin == "" || e.PresetRoot == "" || e.Timeout <= 0 {
			return fmt.Errorf("engine %s: incomplete configuration", e.Name)
		}
		if e.Timeout > map[string]time.Duration{sliceproto.EngineBS: maxTimeoutBS, sliceproto.EngineOrca: maxTimeoutOrca}[e.Name] {
			return fmt.Errorf("engine %s: timeout above cap", e.Name)
		}
		if strings.ContainsAny(e.PresetRoot, ";\x00") {
			return fmt.Errorf("engine %s: bad preset root", e.Name)
		}
	}
	return nil
}

func (c Config) engineNames() []string {
	var out []string
	for _, n := range []string{sliceproto.EngineBS, sliceproto.EngineOrca} {
		if _, ok := c.Engines[n]; ok {
			out = append(out, n)
		}
	}
	return out
}
