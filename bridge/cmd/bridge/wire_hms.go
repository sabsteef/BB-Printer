package main

import (
	"context"

	"bbprinter/internal/api"
	"bbprinter/internal/config"
	"bbprinter/internal/printer"
)

// hmsActions exposes the manager's internal send path to the validating HMS endpoint.
type hmsActions struct{ manager *printer.Manager }

func (hmsActions) Enabled() bool                          { return true }
func (h hmsActions) SendInternal(r printer.Request) error { return h.manager.SendInternal(r) }

// wireHMS returns nil without a printer manager, which keeps the route off.
func wireHMS(_ context.Context, _ config.Config, d deps) (api.HMSActionService, error) {
	if d.manager == nil {
		return nil, nil
	}
	return hmsActions{manager: d.manager}, nil
}
