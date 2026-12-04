//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package legacy

import (
	"context"
	"fmt"
	"ragflow/internal/migration/legacy/snapshot"

	dslpkg "ragflow/internal/agent/dsl"
	"ragflow/internal/common"
	"ragflow/internal/entity"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

const agentSessionVersionTargetVersion = "v1.0.0.6"

func migrateAgentSessionVersions(ctx context.Context, db *gorm.DB) error {
	version, err := GetDatabaseMigrationVersion(ctx, db)
	if err != nil || shouldSkipMigration(version, agentSessionVersionTargetVersion) {
		return err
	}
	scoped := db.WithContext(ctx)
	migrator := scoped.Migrator()
	if !migrator.HasIndex(&snapshot.API4Conversation{}, "AgentVersionID") {
		if err := migrator.CreateIndex(&snapshot.API4Conversation{}, "AgentVersionID"); err != nil {
			return err
		}
	}
	if !shouldSkipMigration(version, "v1.0.0.5") {
		if err := removeLegacyAgentSessionWorkflows(scoped); err != nil {
			return err
		}
	}

	columns, err := migrator.ColumnTypes(&snapshot.UserCanvasVersion{})
	if err != nil {
		return err
	}
	for _, column := range columns {
		if column.Name() != "session_snapshot" {
			continue
		}
		if err := scoped.Transaction(func(tx *gorm.DB) error {
			snapshots := tx.Model(&snapshot.UserCanvasVersion{}).Where("session_snapshot = ?", true)
			if err := tx.Model(&snapshot.API4Conversation{}).
				Where("agent_version_id IN (?)", snapshots.Select("id")).
				UpdateColumn("agent_version_id", nil).Error; err != nil {
				return fmt.Errorf("unpin sessions from automatic draft versions: %w", err)
			}
			return tx.Where("session_snapshot = ?", true).Delete(&snapshot.UserCanvasVersion{}).Error
		}); err != nil {
			return err
		}
		if err := scoped.Exec("ALTER TABLE user_canvas_version DROP COLUMN session_snapshot").Error; err != nil {
			return fmt.Errorf("drop automatic draft version flag: %w", err)
		}
		break
	}
	return setDatabaseMigrationVersion(ctx, db, agentSessionVersionTargetVersion)
}

func removeLegacyAgentSessionWorkflows(db *gorm.DB) error {
	migrator := db.Migrator()
	columns, err := migrator.ColumnTypes(&snapshot.API4Conversation{})
	if err != nil {
		return err
	}
	fields := []string{"id", "runtime_state"}
	var drops []string
	for _, column := range columns {
		switch column.Name() {
		case "dsl":
			fields = append(fields, "dsl")
			drops = append(drops, "dsl")
		case "version_title":
			drops = append(drops, "version_title")
		}
	}
	type session struct {
		ID           string
		RuntimeState entity.JSONMap
		DSL          *string
	}
	const batchSize = 100
	lastID := ""
	for {
		var rows []session
		query := db.Table("api_4_conversation").Select(fields).Order("id").Limit(batchSize)
		if lastID != "" {
			query = query.Where("id > ?", lastID)
		}
		if err := query.Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			for _, row := range rows {
				state := row.RuntimeState
				if len(state) == 0 && row.DSL != nil {
					var legacy entity.JSONMap
					if err := legacy.Scan(*row.DSL); err != nil {
						common.Warn("Clearing unreadable legacy agent session DSL", zap.String("session_id", row.ID))
					} else {
						state = dslpkg.ExtractSessionState(legacy)
					}
				}
				delete(state, "checkpoint_dsl")
				delete(state, "checkpoint_workflow_id")
				delete(state, "variables")
				if err := tx.Table("api_4_conversation").Where("id = ?", row.ID).Update("runtime_state", state).Error; err != nil {
					return fmt.Errorf("migrate agent session state %s: %w", row.ID, err)
				}
			}
			return nil
		}); err != nil {
			return err
		}
		lastID = rows[len(rows)-1].ID
	}
	for _, column := range drops {
		if err := db.Exec("ALTER TABLE api_4_conversation DROP COLUMN " + column).Error; err != nil {
			return fmt.Errorf("drop obsolete agent session column %s: %w", column, err)
		}
	}
	if migrator.HasTable("agent_checkpoint_workflow") {
		return migrator.DropTable("agent_checkpoint_workflow")
	}
	return nil
}
