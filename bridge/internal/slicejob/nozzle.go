package slicejob

// NozzleVolumeType maps the nozzle type code of print.device.nozzle.info[].type (e.g. "HH01") to the slicer's
// nozzle_volume_type. Char 0 is H (hotend); char 1 is the flow class (Bambu Studio DevNozzleSystem.cpp); chars
// 2..3 are the material (00 stainless, 01 hardened, 05 tungsten carbide), which does not change the flow type.
// An unknown code is an error: a guessed flow type makes the printer refuse the file.
func NozzleVolumeType(code string) (string, *Error) {
	if len(code) != 4 || code[0] != 'H' || (code[2:] != "00" && code[2:] != "01" && code[2:] != "05") {
		return "", fail(CodeUnavailable, "the mounted nozzle type is not recognised")
	}
	switch code[1] {
	case 'S', 'A', 'X':
		return "Standard", nil
	case 'H', 'E':
		return "High Flow", nil
	case 'U':
		return "TPU High Flow", nil
	case 'T':
		return "TPU285", nil
	case 'B':
		return "E3D High Flow", nil
	}
	return "", fail(CodeUnavailable, "the mounted nozzle type is not recognised")
}

// VolumeTypesFromState reads print.device.nozzle.info[] (id 0 = right, 1 = left) and returns the
// nozzle_volume_type list in slicer extruder order: [left (id 1), right (id 0)]. Missing or unknown nozzles
// are an error.
func VolumeTypesFromState(state map[string]any) ([]string, *Error) {
	pr, _ := state["print"].(map[string]any)
	if pr == nil {
		pr = state
	}
	dev, _ := pr["device"].(map[string]any)
	noz, _ := dev["nozzle"].(map[string]any)
	info, _ := noz["info"].([]any)
	byID := map[int]string{}
	for _, n := range info {
		m, _ := n.(map[string]any)
		id, ok := m["id"].(float64)
		code, _ := m["type"].(string)
		if !ok || (id != 0 && id != 1) {
			continue
		}
		vt, e := NozzleVolumeType(code)
		if e != nil {
			return nil, e
		}
		byID[int(id)] = vt
	}
	l, lok := byID[1]
	r, rok := byID[0]
	if !lok || !rok {
		return nil, fail(CodeUnavailable, "the mounted nozzles are not known yet")
	}
	return []string{l, r}, nil
}
