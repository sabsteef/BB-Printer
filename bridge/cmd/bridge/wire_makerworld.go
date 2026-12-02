package main

import (
	"context"

	"lanbridge/internal/api"
	"lanbridge/internal/config"
	"lanbridge/internal/files"
	"lanbridge/internal/makerworld"
)

// wireMakerWorld builds the MakerWorld importer on top of the files service. Without files it stays off.
func wireMakerWorld(_ context.Context, cfg config.Config, d deps, fs api.FileService) (api.MakerWorldService, error) {
	svc, ok := fs.(*files.Service)
	if !ok || svc == nil {
		return nil, nil
	}
	return makerworld.New(cfg.DataDir, svc, d.log)
}
