//go:build desktop

package main

import (
	"context"
	"fmt"

	"ragflow/internal/common"
	"ragflow/internal/server/bootstrap"
)

// Desktop has no admin console: it is a single-user local app with no login
// page, so the admin server and its superuser bootstrap are not built in.
func standaloneModes() []string {
	return []string{"api", "ingestor", "syncer"}
}

func runAdminServer(context.Context, common.ServerType, string, *bootstrap.ServerArgs) error {
	return fmt.Errorf("admin mode is not available in the desktop build")
}

func runStandaloneAdmin(context.Context, *bootstrap.ServerArgs) error {
	return fmt.Errorf("admin mode is not available in the desktop build")
}
