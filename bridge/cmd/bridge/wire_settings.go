package main

import (
	"context"

	"lanbridge/internal/api"
	"lanbridge/internal/config"
)

// wireSettings returns nil while the feature is not built, which keeps its routes off.
func wireSettings(_ context.Context, _ config.Config, _ deps) (api.BridgeSettingsService, error) {
	return nil, nil
}
