package printer

// TrayInUse returns the first tray a running print currently feeds from.
func TrayInUse(state map[string]any) (Tray, bool) {
	for _, t := range Trays(state) {
		if trayInUse(state, t.AMSID, t.SlotID) {
			return t, true
		}
	}
	return Tray{}, false
}
