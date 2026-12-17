//go:build desktop

package dao

import (
	"context"

	"gorm.io/gorm"
)

// Desktop has no agent/workflow sessions; there is no legacy agent session
// DSL to migrate.
func migrateAgentSessionVersions(context.Context, *gorm.DB) error { return nil }
