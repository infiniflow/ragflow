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

//go:build integration

package infinity

import (
	"fmt"
	"os"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/engine/types"
	"ragflow/internal/server/config"

	sdk "github.com/infiniflow/infinity-go-sdk"
)

// TestMemoryOldTableMissingAgentColumns exercises read-only memory queries
// against an Infinity table created before origin_kwd/host_kwd/raw_input_json
// existed. Startup, search-messages and consolidation must not fail on the
// missing projection columns, while a host source filter must still exclude
// rows rather than become an unfiltered read.
func TestMemoryOldTableMissingAgentColumns(t *testing.T) {
	common.InitLogger("error", common.FileOutput{}, "sdk_message_old_table")
	uri := os.Getenv("RAGFLOW_INFINITY_URI")
	if uri == "" {
		uri = "localhost:23817"
	}
	e, err := NewEngine(t.Context(), config.InfinityConfig{URI: uri, DBName: "default_db"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close() })
	db, release, err := e.client.checkoutDatabase(t.Context(), "old_table")
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	name := fmt.Sprintf("memory_old_%d", time.Now().UnixNano())
	schema := sdk.TableSchema{
		&sdk.ColumnDefinition{Name: "id", DataType: "varchar", Default: ""},
		&sdk.ColumnDefinition{Name: "message_id", DataType: "bigint", Default: 0},
		&sdk.ColumnDefinition{Name: "message_type_kwd", DataType: "varchar", Default: ""},
		&sdk.ColumnDefinition{Name: "source_id", DataType: "bigint", Default: 0},
		&sdk.ColumnDefinition{Name: "memory_id", DataType: "varchar", Default: ""},
		&sdk.ColumnDefinition{Name: "user_id", DataType: "varchar", Default: ""},
		&sdk.ColumnDefinition{Name: "agent_id", DataType: "varchar", Default: ""},
		&sdk.ColumnDefinition{Name: "session_id", DataType: "varchar", Default: ""},
		&sdk.ColumnDefinition{Name: "valid_at", DataType: "varchar", Default: ""},
		&sdk.ColumnDefinition{Name: "valid_at_flt", DataType: "float", Default: 0.0},
		&sdk.ColumnDefinition{Name: "mentioned_at", DataType: "varchar", Default: ""},
		&sdk.ColumnDefinition{Name: "invalid_at", DataType: "varchar", Default: ""},
		&sdk.ColumnDefinition{Name: "forget_at", DataType: "varchar", Default: ""},
		&sdk.ColumnDefinition{Name: "status_int", DataType: "integer", Default: 1},
		&sdk.ColumnDefinition{Name: "fact_type_kwd", DataType: "varchar", Default: ""},
		&sdk.ColumnDefinition{Name: "consolidated_at", DataType: "varchar", Default: ""},
		&sdk.ColumnDefinition{Name: "consolidation_failed_at", DataType: "varchar", Default: ""},
		&sdk.ColumnDefinition{Name: "meta", DataType: "varchar", Default: ""},
		&sdk.ColumnDefinition{Name: "content", DataType: "varchar", Default: ""},
	}
	table, err := db.CreateTable(name, schema, sdk.ConflictTypeError)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.DropTable(name, sdk.ConflictTypeIgnore)
	})
	if _, err := table.Insert([]map[string]interface{}{
		{
			"id": "mem-old_1", "message_id": int64(1), "message_type_kwd": "raw", "source_id": int64(0),
			"memory_id": "mem-old", "user_id": "user-1", "agent_id": "codex", "session_id": "s-old",
			"valid_at": "2026-12-24 10:00:00", "valid_at_flt": float64(1),
			"mentioned_at": "2026-12-24 10:00:00", "invalid_at": "", "forget_at": "",
			"status_int": 1, "fact_type_kwd": "", "consolidated_at": "",
			"consolidation_failed_at": "", "meta": "", "content": "old raw content",
		},
		{
			"id": "mem-old_2", "message_id": int64(2), "message_type_kwd": "memory_facts", "source_id": int64(0),
			"memory_id": "mem-old", "user_id": "user-1", "agent_id": "codex", "session_id": "s-old",
			"valid_at": "2026-12-24 10:00:00", "valid_at_flt": float64(1),
			"mentioned_at": "2026-12-24 10:00:00", "invalid_at": "", "forget_at": "",
			"status_int": 1, "fact_type_kwd": "world", "consolidated_at": "",
			"consolidation_failed_at": "", "meta": "", "content": "old fact content",
		},
	}); err != nil {
		t.Fatal(err)
	}

	rawResult, err := e.Search(t.Context(), &types.SearchRequest{
		IndexNames: []string{name},
		Limit:      10,
		SelectFields: []string{
			"message_id", "message_type", "source_id", "memory_id",
			"valid_at", "mentioned_at", "invalid_at", "forget_at", "status", "content",
			"origin_kwd", "host_kwd", "raw_input_json",
		},
		Filter: map[string]interface{}{
			"memory_id":    []string{"mem-old"},
			"message_type": []string{"raw"},
			"status":       1,
			"must_not":     []interface{}{map[string]interface{}{"exists": "forget_at"}},
		},
		OrderBy: (&types.OrderByExpr{}).Desc("valid_at"),
	})
	if err != nil {
		t.Fatalf("read-only raw search on old table: %v", err)
	}
	if len(rawResult.Chunks) != 1 || rawResult.Chunks[0]["content"] != "old raw content" {
		t.Fatalf("old raw search rows = %+v", rawResult.Chunks)
	}
	if _, ok := rawResult.Chunks[0]["origin"]; ok {
		t.Fatalf("old table unexpectedly returned origin: %+v", rawResult.Chunks[0])
	}
	if _, ok := rawResult.Chunks[0]["host"]; ok {
		t.Fatalf("old table unexpectedly returned host: %+v", rawResult.Chunks[0])
	}

	hostFiltered, err := e.Search(t.Context(), &types.SearchRequest{
		IndexNames:   []string{name},
		Limit:        10,
		SelectFields: []string{"message_id", "message_type", "origin_kwd", "host_kwd", "content"},
		Filter: map[string]interface{}{
			"memory_id":    []string{"mem-old"},
			"message_type": []string{"raw"},
			"status":       1,
			"host":         []string{"codex"},
		},
	})
	if err != nil {
		t.Fatalf("host-filtered search on old table: %v", err)
	}
	if len(hostFiltered.Chunks) != 0 || hostFiltered.Total != 0 {
		t.Fatalf("host filter on missing column leaked rows: %+v", hostFiltered)
	}

	consolidation, err := e.Search(t.Context(), &types.SearchRequest{
		IndexNames: []string{name},
		Limit:      10,
		SelectFields: []string{
			"id", "message_id", "message_type", "fact_type", "content",
			"valid_at", "mentioned_at", "invalid_at", "meta", "consolidation_failed_at",
			"user_id", "agent_id", "session_id", "host",
		},
		Filter: map[string]interface{}{
			"memory_id":    []string{"mem-old"},
			"message_type": []string{"memory_facts"},
			"status":       1,
			"must_not": []interface{}{
				map[string]interface{}{"exists": "consolidated_at"},
				map[string]interface{}{"exists": "consolidation_failed_at"},
				map[string]interface{}{"exists": "forget_at"},
			},
		},
		OrderBy: (&types.OrderByExpr{}).Asc("message_id"),
	})
	if err != nil {
		t.Fatalf("consolidation host projection on old table: %v", err)
	}
	if len(consolidation.Chunks) != 1 || consolidation.Chunks[0]["content"] != "old fact content" {
		t.Fatalf("old consolidation rows = %+v", consolidation.Chunks)
	}
	if _, ok := consolidation.Chunks[0]["host"]; ok {
		t.Fatalf("old table unexpectedly returned host for consolidation: %+v", consolidation.Chunks[0])
	}
}
