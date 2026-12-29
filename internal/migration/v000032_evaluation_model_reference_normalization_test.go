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

package migration

import (
	"encoding/json"
	"testing"
)

func TestNormalizeEvaluationModelReferences(t *testing.T) {
	db := modelRefDB(t)
	seedModelRefs(t, db, "tenant", "owner")
	for _, statement := range []string{
		"CREATE TABLE evaluation_collections (id TEXT PRIMARY KEY, user_id TEXT, tenant_id TEXT)",
		"CREATE TABLE evaluation_runs (id TEXT PRIMARY KEY, collection_id TEXT, config_snapshot TEXT, execution_config TEXT)",
		"INSERT INTO evaluation_collections (id, user_id, tenant_id) VALUES ('collection', 'owner', 'tenant')",
		`INSERT INTO evaluation_runs (id, collection_id, config_snapshot, execution_config) VALUES ('run', 'collection', '{"llm_id":"glm-4-flash@admin@ZHIPU-AI"}', '{"metrics":[{"llm_id":"glm-4-flash@admin@ZHIPU-AI"}]}')`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := normalizeEvaluationModelReferences(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	var row struct {
		ConfigSnapshot  string `gorm:"column:config_snapshot"`
		ExecutionConfig string `gorm:"column:execution_config"`
	}
	if err := db.Table("evaluation_runs").Select("config_snapshot, execution_config").Where("id = ?", "run").Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string]string{"config_snapshot": row.ConfigSnapshot, "execution_config": row.ExecutionConfig} {
		var config map[string]any
		if err := json.Unmarshal([]byte(raw), &config); err != nil {
			t.Fatalf("decode %s: %v", name, err)
		}
		var modelID string
		if name == "config_snapshot" {
			modelID, _ = config["llm_id"].(string)
		} else {
			metrics, _ := config["metrics"].([]any)
			metric, _ := metrics[0].(map[string]any)
			modelID, _ = metric["llm_id"].(string)
		}
		if modelID != chatID {
			t.Errorf("%s model ID = %q, want %q", name, modelID, chatID)
		}
	}
}
