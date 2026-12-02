package printer

import "strconv"

// Newer printers (the H2D) report their settings as bits of the hex string print.cfg instead of separate fields.
// Bambu Studio treats a report as this "new print data" when print carries cfg, fun, aux and stat
// (DeviceManager.cpp check_enable_np) and then reads the bits below (parse_new_info, DevPrintOptionsParser::Parse).
// The separate fields (print.auto_recovery, print.calibrate_remain_flag, ...) only come back as the echo of a set
// command, so they go stale and vanish after a reconnect. Facts only, no Studio code.
const (
	cfgBitTrayRead           = 0  // AMS reads the tag when a spool is inserted
	cfgBitStartupRead        = 1  // AMS reads the tags at power-up
	cfgBitFirstLayer         = 12 // first layer inspection
	cfgBitAutoRecovery       = 16 // resume after a lost step
	cfgBitRemainCalibrate    = 17 // AMS estimates the remaining filament
	cfgBitAutoSwitchFilament = 18 // AMS switches to an identical spool when one runs out
	cfgBitSound              = 22 // prompt sound
	cfgBitTangle             = 23 // filament tangle detection
	cfgBitNozzleBlob         = 24 // nozzle blob detection
)

// cfgFlags returns print.cfg as a number when the report uses the new format. ok is false for an old-format report
// or an unreadable cfg; callers then fall back to the separate fields.
func cfgFlags(pr map[string]any) (uint64, bool) {
	for _, key := range []string{"cfg", "fun", "aux", "stat"} {
		if _, ok := pr[key].(string); !ok {
			return 0, false
		}
	}
	return parseHex(pr["cfg"])
}

// parseHex reads a report hex string (cfg, fun) as a number.
func parseHex(v any) (uint64, bool) {
	s, ok := v.(string)
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 16, 64)
	return n, err == nil
}

func cfgBit(v uint64, bit uint) bool { return v>>bit&1 == 1 }

// optionSupportBits are the print.home_flag bits that say whether the printer offers an option (Studio
// DevPrintOptionsParser::ParseDetectionV1_0). Options without a bit are always offered.
var optionSupportBits = map[string]uint{
	"sound_enable":           18,
	"filament_tangle_detect": 19,
	"nozzle_blob_detect":     25,
}

// OptionSupported reports whether the printer offers the option. Without a readable home_flag it counts as offered.
func OptionSupported(state map[string]any, key string) bool {
	bit, has := optionSupportBits[key]
	if !has {
		return true
	}
	flag, ok := asInt(printSection(state)["home_flag"])
	if !ok {
		return true
	}
	return uint32(flag)>>bit&1 == 1
}
