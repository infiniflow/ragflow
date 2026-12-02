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
	"fmt"
	"reflect"

	dslpkg "ragflow/internal/agent/dsl"
	"ragflow/internal/common"
	"ragflow/internal/entity"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

const agentSessionDSLTargetVersion = "v1.0.0.3"

func migrateAgentSessionDSL(ctx context.Context, db *gorm.DB) error {
	version, err := GetDatabaseMigrationVersion(ctx, db)
	if err != nil || shouldSkipMigration(version, agentSessionDSLTargetVersion) {
		return err
	}

	type legacySession struct {
		ID             string
		DialogID       string
		AgentVersionID *string
		VersionTitle   *string
		DSL            string
		RuntimeState   entity.JSONMap
	}
	const batchSize = 100
	scoped := db.WithContext(ctx)
	migrator := scoped.Migrator()
	if !migrator.HasIndex(&entity.API4Conversation{}, "AgentVersionID") {
		if err := migrator.CreateIndex(&entity.API4Conversation{}, "AgentVersionID"); err != nil {
			return err
		}
	}
	lastID := ""
	for {
		var rows []legacySession
		query := scoped.Table("api_4_conversation").Select("id", "dialog_id", "agent_version_id", "version_title", "dsl", "runtime_state").
			Where("dsl IS NOT NULL").Order("id").Limit(batchSize)
		if lastID != "" {
			query = query.Where("id > ?", lastID)
		}
		if err := query.Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}

		var canvasIDs, titles []string
		for _, row := range rows {
			if row.AgentVersionID == nil && row.VersionTitle != nil && *row.VersionTitle != "" {
				canvasIDs = append(canvasIDs, row.DialogID)
				titles = append(titles, *row.VersionTitle)
			}
		}
		var versions []entity.UserCanvasVersion
		if len(titles) > 0 {
			if err := scoped.Select("id", "user_canvas_id", "title", "dsl").
				Where("user_canvas_id IN ? AND title IN ?", canvasIDs, titles).Find(&versions).Error; err != nil {
				return err
			}
		}
		type versionKey struct{ canvasID, title string }
		candidates := make(map[versionKey][]entity.UserCanvasVersion)
		for _, version := range versions {
			key := versionKey{version.UserCanvasID, *version.Title}
			candidates[key] = append(candidates[key], version)
		}

		var invalid int
		if err := scoped.Transaction(func(tx *gorm.DB) error {
			for _, row := range rows {
				updates := map[string]any{"dsl": nil}
				var snapshot entity.JSONMap
				if err := snapshot.Scan(row.DSL); err != nil {
					invalid++
				}
				if len(snapshot) > 0 {
					if len(row.RuntimeState) == 0 {
						// Pause status lives in the run tracker. Keep the old graph
						// available until each migrated session next persists a turn.
						updates["runtime_state"] = entity.JSONMap(dslpkg.ExtractSessionState(snapshot, true))
					}
					if row.AgentVersionID == nil && row.VersionTitle != nil {
						matches := candidates[versionKey{row.DialogID, *row.VersionTitle}]
						if len(matches) == 1 && sameAgentWorkflow(snapshot, matches[0].DSL) {
							updates["agent_version_id"] = matches[0].ID
						}
					}
				}
				if err := tx.Table("api_4_conversation").Where("id = ? AND dsl IS NOT NULL", row.ID).Updates(updates).Error; err != nil {
					return fmt.Errorf("migrate agent session %s: %w", row.ID, err)
				}
			}
			return nil
		}); err != nil {
			return err
		}
		if invalid > 0 {
			common.Warn("Cleared unreadable legacy agent session DSL", zap.Int("rows", invalid))
		}
		lastID = rows[len(rows)-1].ID
	}
	return setDatabaseMigrationVersion(ctx, db, agentSessionDSLTargetVersion)
}

func sameAgentWorkflow(left, right entity.JSONMap) bool {
	a := dslpkg.NormalizeForRun(left)
	b := dslpkg.NormalizeForRun(right)
	for _, key := range []string{"components", "graph", "variables"} {
		if !reflect.DeepEqual(a[key], b[key]) {
			return false
		}
	}
	return true
}
