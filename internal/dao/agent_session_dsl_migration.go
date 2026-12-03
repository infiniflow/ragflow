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

package dao

import (
	"context"
	"errors"
	"fmt"

	dslpkg "ragflow/internal/agent/dsl"
	"ragflow/internal/entity"

	"gorm.io/gorm"
)

const agentSessionVersionTargetVersion = "v1.0.0.5"

func migrateAgentSessionVersions(ctx context.Context, db *gorm.DB) error {
	version, err := GetDatabaseMigrationVersion(ctx, db)
	if err != nil || shouldSkipMigration(version, agentSessionVersionTargetVersion) {
		return err
	}
	scoped := db.WithContext(ctx)
	migrator := scoped.Migrator()
	if !migrator.HasIndex(&entity.API4Conversation{}, "AgentVersionID") {
		if err := migrator.CreateIndex(&entity.API4Conversation{}, "AgentVersionID"); err != nil {
			return err
		}
	}
	columns, err := migrator.ColumnTypes(&entity.API4Conversation{})
	if err != nil {
		return err
	}
	fields := []string{"s.id", "a.id AS agent_id", "v.id AS version_id", "s.runtime_state"}
	var drops []string
	for _, column := range columns {
		switch column.Name() {
		case "dsl", "version_title":
			fields = append(fields, "s."+column.Name())
			drops = append(drops, column.Name())
		}
	}
	const checkpointTable = "agent_checkpoint_workflow"
	hasCheckpointTable := migrator.HasTable(checkpointTable)
	type session struct {
		ID           string
		AgentID      *string
		VersionID    *string
		RuntimeState entity.JSONMap
		DSL          *string
		VersionTitle *string
	}
	const batchSize = 100
	lastID := ""
	versions := NewUserCanvasVersionDAO()
	for {
		var rows []session
		query := scoped.Table("api_4_conversation AS s").Select(fields).
			Joins("LEFT JOIN user_canvas a ON a.id = s.dialog_id").
			Joins("LEFT JOIN user_canvas_version v ON v.id = s.agent_version_id AND v.user_canvas_id = a.id").
			Order("s.id").Limit(batchSize)
		if lastID != "" {
			query = query.Where("s.id > ?", lastID)
		}
		if err := query.Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}

		if err := scoped.Transaction(func(tx *gorm.DB) error {
			drafts := make(map[string]string)
			for _, row := range rows {
				state := row.RuntimeState
				workflow, hasWorkflow := state["checkpoint_dsl"].(map[string]any)
				checkpointID, _ := state["checkpoint_workflow_id"].(string)
				delete(state, "checkpoint_dsl")
				delete(state, "checkpoint_workflow_id")
				delete(state, "variables")
				if row.AgentID != nil {
					agentID := *row.AgentID
					if !hasWorkflow && checkpointID != "" {
						var checkpoint struct{ DSL entity.JSONMap }
						if !hasCheckpointTable {
							return fmt.Errorf("session %s references a missing checkpoint table", row.ID)
						}
						if err := tx.Table(checkpointTable).Select("dsl").
							Take(&checkpoint, "id = ? AND agent_id = ?", checkpointID, agentID).Error; err != nil {
							return fmt.Errorf("load checkpoint workflow for session %s: %w", row.ID, err)
						}
						workflow, hasWorkflow = checkpoint.DSL, true
					}
					if !hasWorkflow && row.VersionID == nil && row.DSL != nil {
						var legacy entity.JSONMap
						if err := legacy.Scan(*row.DSL); err == nil && len(legacy) > 0 {
							if len(state) == 0 {
								state = dslpkg.ExtractSessionState(legacy)
							}
							for _, key := range []string{"globals", "history", "memory"} {
								delete(legacy, key)
							}
							workflow, hasWorkflow = legacy, true
						}
					}
					if hasWorkflow {
						snapshot, err := versions.SaveSessionSnapshot(ctx, tx, agentID, workflow, row.VersionTitle)
						if err != nil {
							return err
						}
						row.VersionID = &snapshot.ID
					} else if row.VersionID == nil {
						id, ok := drafts[agentID]
						if !ok {
							var agent entity.UserCanvas
							if err := tx.Select("dsl").Take(&agent, "id = ?", agentID).Error; err != nil {
								return err
							}
							snapshot, err := versions.SaveSessionSnapshot(ctx, tx, agentID, agent.DSL, nil)
							if err != nil {
								return err
							}
							id = snapshot.ID
							drafts[agentID] = id
						}
						row.VersionID = &id
					}
				}
				if err := tx.Table("api_4_conversation").Where("id = ?", row.ID).
					Updates(map[string]any{"agent_version_id": row.VersionID, "runtime_state": state}).Error; err != nil {
					return fmt.Errorf("pin workflow for agent session %s: %w", row.ID, err)
				}
			}
			return nil
		}); err != nil {
			return err
		}
		lastID = rows[len(rows)-1].ID
	}
	for _, column := range drops {
		if err := scoped.Exec("ALTER TABLE api_4_conversation DROP COLUMN " + column).Error; err != nil {
			return fmt.Errorf("drop obsolete agent session column %s: %w", column, err)
		}
	}
	if hasCheckpointTable {
		if err := migrator.DropTable(checkpointTable); err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
	}
	return setDatabaseMigrationVersion(ctx, db, agentSessionVersionTargetVersion)
}
