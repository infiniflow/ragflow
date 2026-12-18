//go:build !desktop

package main

import (
	"context"

	"ragflow/internal/admin"
	"ragflow/internal/common"
	"ragflow/internal/server/bootstrap"
)

func standaloneModes() []string {
	return []string{"admin", "api", "ingestor", "syncer", "chatter"}
}

func runAdminServer(ctx context.Context, serverType common.ServerType, serverName string, arguments *bootstrap.ServerArgs) error {
	return admin.Run(ctx, serverType, serverName, arguments)
}

func runStandaloneAdmin(ctx context.Context, arguments *bootstrap.ServerArgs) error {
	return admin.Run(ctx, common.ServerTypeStandalone, "standalone_admin", arguments)
}
