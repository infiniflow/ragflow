package migration

import (
	"encoding/json"
	"testing"
)

func TestRepairJSONModelBackupIDsUsesExactLegacyReference(t *testing.T) {
	db := openMigrationTestDB(t)
	createModelConfigMigrationTables(t, db)

	legacy := "BAAI/bge-m3@default@SILICONFLOW#" + modelConfigTenantID
	missing := "missing@default@SILICONFLOW#" + modelConfigTenantID
	config, err := json.Marshal(map[string]any{
		"graph": map[string]any{
			"nodes": []any{
				map[string]any{"data": map[string]any{"form": map[string]any{
					"llm_id": legacy, "tenant_llm_id": json.Number("598"),
				}}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	unmatchedConfig, err := json.Marshal(map[string]any{"llm_id": missing, "tenant_llm_id": json.Number("598")})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO user_canvas (id, dsl) VALUES (?, ?), (?, ?)", "matched", string(config), "unmatched", string(unmatchedConfig)).Error; err != nil {
		t.Fatal(err)
	}

	step, ok := steps[17]
	if !ok {
		t.Fatal("migration v000017 was not registered")
	}
	if err := step.apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	var raw string
	if err := db.Table("user_canvas").Select("dsl").Where("id = ?", "matched").Scan(&raw).Error; err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	form := got["graph"].(map[string]any)["nodes"].([]any)[0].(map[string]any)["data"].(map[string]any)["form"].(map[string]any)
	if form["llm_id"] != modelConfigModelID || form["tenant_llm_id"] != modelConfigModelID {
		t.Fatalf("matched Agent DSL model reference and backup were not normalized: %#v", form)
	}

	if err := db.Table("user_canvas").Select("dsl").Where("id = ?", "unmatched").Scan(&raw).Error; err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if got["llm_id"] != missing || got["tenant_llm_id"] != float64(598) {
		t.Fatalf("unmatched legacy reference should remain unchanged: %#v", got)
	}
}
