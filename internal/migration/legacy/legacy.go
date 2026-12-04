//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package legacy

import (
	"context"
	"fmt"
	"gorm.io/gorm"
	"ragflow/internal/common"
)

// Run applies the historical metadata schema and data upgrades.
func Run(ctx context.Context, db *gorm.DB) error {
	var err error
	dataModels := autoMigrateModels()
	if db.Dialector.Name() == "sqlite" {
		// A desktop store is created by this binary and only ever upgraded by
		// it, so it needs "create what is missing", not the convergence the
		// other branches perform. AutoMigrate cannot do that on SQLite: it has
		// no ALTER COLUMN, so GORM converges an existing table by rebuilding it,
		// and the rebuild fails as soon as the model and the file disagree.
		common.Info("Migrating the desktop SQLite store...")
		if err = migrateSQLiteStore(ctx, db, dataModels); err != nil {
			return err
		}
		if err = migrateAgentSessionVersions(ctx, db); err != nil {
			return fmt.Errorf("failed to migrate agent session versions: %w", err)
		}
	} else {
		if err = RunMigrations(ctx, db); err != nil {
			return fmt.Errorf("failed to run manual migrations: %w", err)
		}
		if err = migrateIngestionLogRunIdentity(ctx, db); err != nil {
			return err
		}
		if err = migrateUserTenantDuplicates(ctx, db); err != nil {
			return fmt.Errorf("failed to deduplicate user_tenant memberships: %w", err)
		}

		common.Info("Migrating database schema...")
		for _, m := range dataModels {
			if err = autoMigrateSafely(ctx, db, m); err != nil {
				return fmt.Errorf("failed to migrate model %T: %w", m, err)
			}
		}

		if err = migrateBillingSchemaEE(ctx, db); err != nil {
			return fmt.Errorf("failed to migrate billing schema: %w", err)
		}

		// Split the conversation message and reference payloads out of their
		// parent tables. It has to run after AutoMigrate, which unlike
		// RunMigrations creates the child tables this backfill writes to.
		if err = migrateConversationHistory(ctx, db); err != nil {
			return fmt.Errorf("failed to migrate conversation history: %w", err)
		}
		// Run ingestion conversion after the conversation split. It invokes the
		// dataset cleanup last because both use the same version marker.
		if err = migrateIngestionParserConfigs(ctx, db); err != nil {
			return fmt.Errorf("failed to migrate ingestion parser configs: %w", err)
		}

		if err = migrateTenantModelMaxTokens(ctx, db); err != nil {
			return fmt.Errorf("failed to backfill tenant model max_tokens: %w", err)
		}
		if err = migratePermissions(ctx, db); err != nil {
			return fmt.Errorf("failed to migrate permissions: %w", err)
		}
		if err = migrateTenantDefaultModels(ctx, db); err != nil {
			return fmt.Errorf("failed to migrate tenant default models: %w", err)
		}
		if err = migrateTenantModelProviderUserUniqueIndex(ctx, db); err != nil {
			return fmt.Errorf("failed to migrate tenant model provider unique index: %w", err)
		}
		if err = migrateKnowledgeCompileQueues(ctx, db); err != nil {
			return fmt.Errorf("failed to split knowledge compilation queues: %w", err)
		}

		// Add pipeline_version_id columns and lock existing dataflow bindings to a
		// version. Runs after the lower-target migrations so the marker advances to
		// v1.0.0-rc3.dev6 after every lower-target migration (notably the
		// v1.0.0-rc3.dev5 tenant default-model column drop) has already run.
		if err = MigrateDSLVersionColumns(ctx, db); err != nil {
			return fmt.Errorf("failed to add DSL version columns: %w", err)
		}
		if err = BackfillDSLVersionBindings(ctx, db); err != nil {
			return fmt.Errorf("failed to backfill DSL version bindings: %w", err)
		}
		if err = migrateConversationReferences(ctx, db); err != nil {
			return fmt.Errorf("failed to move references into messages: %w", err)
		}
		if err = migrateResourceUserIDs(ctx, db); err != nil {
			return fmt.Errorf("failed to backfill resource user IDs: %w", err)
		}
		// Normalize the Python / early-Go ingestion shapes that the earlier
		// parser-config step deliberately left in component nodes and custom canvas DSLs.
		if err = migrateIngestionLegacyConfigs(ctx, db); err != nil {
			return fmt.Errorf("failed to normalize legacy ingestion configs: %w", err)
		}
		if err = migrateAgentSessionVersions(ctx, db); err != nil {
			return fmt.Errorf("failed to migrate agent session versions: %w", err)
		}
		common.Info("Database schema migrated successfully")
	}
	if err = ensureLastLoginTenantColumn(ctx, db); err != nil {
		return fmt.Errorf("failed to ensure user.last_login_tenant: %w", err)
	}
	if err = SeedSystemSettings(ctx, db); err != nil {
		return fmt.Errorf("failed to seed system settings: %w", err)
	}
	// Conversation lists filter by dialog and usually order by update time.
	for _, table := range []string{"conversation", "api_4_conversation"} {
		indexName := "idx_" + table + "_dialog_updated"
		if !db.WithContext(ctx).Migrator().HasIndex(table, indexName) {
			if err = db.WithContext(ctx).Exec("CREATE INDEX " + indexName + " ON " + table + " (dialog_id, update_time, id)").Error; err != nil {
				return fmt.Errorf("create conversation list index for %s: %w", table, err)
			}
		}
	}
	// Older databases may still need this column after legacy schema convergence.
	if err = migrateIngestionTaskPipelineLogID(ctx, db); err != nil {
		return err
	}
	// Seed built-in agent templates so the Go backend can serve the
	// "create agent from template" catalogue without relying on Python-side
	// initialization.
	if err = SeedCanvasTemplates(ctx, db); err != nil {
		return fmt.Errorf("seed canvas templates: %w", err)
	}
	return nil
}
