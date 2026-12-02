package api

// BridgeSettingsService backs GET/PUT /api/v1/settings: bridge settings changed from the app, such as the runtime read-only switch.
type BridgeSettingsService interface{ Feature }

func (s *server) registerBridgeSettings(mux *router) {
	if !enabled(s.opts.BridgeSettings) {
		return
	}
}
