package dataset

import (
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service"
)

// delimiterList reads the canonical delimiter list stored on the General
// chunker node of a parser_config, accepting both the in-memory []string form
// and the []any form a JSON round trip produces. A bare string is a failure:
// the settings page maps over this value, so it must be stored as a list.
func delimiterList(t *testing.T, parserConfig any) []string {
	t.Helper()
	config, ok := parserConfig.(entity.JSONMap)
	if !ok {
		m, isMap := parserConfig.(map[string]any)
		if !isMap {
			t.Fatalf("parser_config type = %T, want entity.JSONMap", parserConfig)
		}
		config = entity.JSONMap(m)
	}
	node, ok := config[service.GeneralChunkerNodeID].(map[string]any)
	if !ok {
		t.Fatalf("no %s node in parser_config: %#v", service.GeneralChunkerNodeID, config)
	}
	switch value := node["delimiters"].(type) {
	case []string:
		return value
	case []any:
		out := make([]string, 0, len(value))
		for _, item := range value {
			text, ok := item.(string)
			if !ok {
				t.Fatalf("delimiters entry = %#v, want a string", item)
			}
			out = append(out, text)
		}
		return out
	case string:
		t.Fatalf("delimiters stored as the bare string %q; the canonical form is a list", value)
	}
	t.Fatalf("delimiters = %#v, want a list", node["delimiters"])
	return nil
}

// chunkerParams reads the General chunker node's params map out of a
// parser_config, in memory or after a JSON round trip.
func chunkerParams(t *testing.T, parserConfig entity.JSONMap) map[string]any {
	t.Helper()
	node, ok := parserConfig[service.GeneralChunkerNodeID].(map[string]any)
	if !ok {
		t.Fatalf("no %s node in parser_config: %#v", service.GeneralChunkerNodeID, parserConfig)
	}
	return node
}

// loadStoredDataset reads the dataset row back so assertions run against what
// was persisted, not against the response map.
func loadStoredDataset(t *testing.T, datasetID string) entity.Knowledgebase {
	t.Helper()
	var stored entity.Knowledgebase
	if err := dao.DB.Where("id = ?", datasetID).Take(&stored).Error; err != nil {
		t.Fatalf("load persisted dataset: %v", err)
	}
	return stored
}

// TestCreateDataset_BridgesFlatDelimiter pins #20497 Defect 1 on the create
// path: a flat parser_config delimiter must reach the canonical chunker node,
// stored as the canonical delimiter list rather than the raw string.
func TestCreateDataset_BridgesFlatDelimiter(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	chunkMethod := "general"
	parseType := 1
	result, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:         "ds-flat-delimiter",
		ParserID:     &chunkMethod,
		ParseType:    &parseType,
		ParserConfig: map[string]interface{}{"delimiter": "。"},
	})
	if err != nil {
		t.Fatalf("CreateDataset failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected success code, got %d", code)
	}
	got := delimiterList(t, result["parser_config"])
	if len(got) != 1 || got[0] != "。" {
		t.Fatalf("persisted delimiters = %#v, want the canonical list [\"。\"]", got)
	}
}

// TestUpdateDataset_BridgesFlatDelimiterOverExistingValue pins the update path:
// a flat singular delimiter must replace an existing persisted delimiter and
// land as the canonical list.
func TestUpdateDataset_BridgesFlatDelimiterOverExistingValue(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	chunkMethod := "general"
	parseType := 1
	created, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:         "ds-flat-delimiter-update",
		ParserID:     &chunkMethod,
		ParseType:    &parseType,
		ParserConfig: map[string]interface{}{"delimiter": "。"},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CreateDataset failed: code=%d err=%v", code, err)
	}
	datasetID, _ := created["id"].(string)
	if datasetID == "" {
		t.Fatalf("created dataset has no id: %#v", created)
	}

	if _, code, err := testDatasetUpdateService(t).UpdateDataset(ctx, datasetID, service.UpdateDatasetRequest{
		ParserConfig:         map[string]interface{}{"delimiter": "？"},
		ParserConfigProvided: true,
	}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset failed: code=%d err=%v", code, err)
	}

	stored := loadStoredDataset(t, datasetID)
	got := delimiterList(t, stored.ParserConfig)
	if len(got) != 1 || got[0] != "？" {
		t.Fatalf("persisted delimiters = %#v, want the canonical list [\"？\"]", got)
	}
}

// TestCreateDataset_RejectsFlatDelimiterForCanvas pins the pipeline-mode
// decision: a canvas dataset has no unambiguous chunker node, so a flat
// delimiter is rejected with an argument error instead of being mapped to a
// node the API picked.
func TestCreateDataset_RejectsFlatDelimiterForCanvas(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	insertDatasetUpdateCanvas(t, "abcdef0123456789abcdef0123456789", "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	pipelineID := "abcdef0123456789abcdef0123456789"
	parseType := 2
	_, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:         "ds-flat-delimiter-canvas",
		PipelineID:   &pipelineID,
		ParseType:    &parseType,
		ParserConfig: map[string]interface{}{"delimiter": "。"},
	})
	if err == nil {
		t.Fatal("expected an argument error for a flat delimiter on a canvas dataset")
	}
	if code != common.CodeArgumentError {
		t.Fatalf("code = %d, want %d", code, common.CodeArgumentError)
	}
}

// TestCreateDataset_RejectsFlatDelimiterWithoutGeneralChunker pins the parser
// case: a built-in parser whose pipeline chunks with some other component has
// no General chunker node, so accepting the delimiter would persist a value
// that never takes effect.
func TestCreateDataset_RejectsFlatDelimiterWithoutGeneralChunker(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	chunkMethod := "book"
	parseType := 1
	_, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:         "ds-flat-delimiter-book",
		ParserID:     &chunkMethod,
		ParseType:    &parseType,
		ParserConfig: map[string]interface{}{"delimiter": "。"},
	})
	if err == nil {
		t.Fatal("expected an argument error for a flat delimiter on a parser with no general chunker")
	}
	if code != common.CodeArgumentError {
		t.Fatalf("code = %d, want %d", code, common.CodeArgumentError)
	}
}

// TestUpdateDataset_FlatDelimiterKeepsExistingOverrides guards the path a
// delimiter-only PATCH takes when the request omits the selection: it must
// change the delimiter without resetting the other component overrides the
// dataset already carries.
func TestUpdateDataset_FlatDelimiterKeepsExistingOverrides(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	chunkMethod := "general"
	parseType := 1
	created, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:      "ds-flat-delimiter-overrides",
		ParserID:  &chunkMethod,
		ParseType: &parseType,
		ParserConfig: map[string]interface{}{
			service.GeneralChunkerNodeID: map[string]interface{}{"chunk_token_size": 300},
		},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CreateDataset failed: code=%d err=%v", code, err)
	}
	datasetID, _ := created["id"].(string)

	if _, code, err := testDatasetUpdateService(t).UpdateDataset(ctx, datasetID, service.UpdateDatasetRequest{
		ParserConfig:         map[string]interface{}{"delimiter": "。"},
		ParserConfigProvided: true,
	}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset failed: code=%d err=%v", code, err)
	}

	stored := loadStoredDataset(t, datasetID)
	node := chunkerParams(t, stored.ParserConfig)
	if got := delimiterList(t, stored.ParserConfig); len(got) != 1 || got[0] != "。" {
		t.Fatalf("delimiters = %#v, want the canonical list [\"。\"]", got)
	}
	if got, _ := node["chunk_token_size"].(float64); got != 300 {
		t.Fatalf("chunk_token_size = %#v, want the existing 300 preserved", node["chunk_token_size"])
	}
}

// TestUpdateDataset_RepeatedSelectionKeepsExistingOverrides pins the same rule
// when the caller repeats the selection it already has: the selection did not
// change, so the update is still delimiter-only and must not rebuild the config
// from the DSL.
func TestUpdateDataset_RepeatedSelectionKeepsExistingOverrides(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	chunkMethod := "general"
	parseType := 1
	created, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:      "ds-flat-delimiter-repeated-selection",
		ParserID:  &chunkMethod,
		ParseType: &parseType,
		ParserConfig: map[string]interface{}{
			service.GeneralChunkerNodeID: map[string]interface{}{"chunk_token_size": 300},
		},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CreateDataset failed: code=%d err=%v", code, err)
	}
	datasetID, _ := created["id"].(string)

	if _, code, err := testDatasetUpdateService(t).UpdateDataset(ctx, datasetID, service.UpdateDatasetRequest{
		ParseType:            &parseType,
		ParserID:             &chunkMethod,
		ParserConfig:         map[string]interface{}{"delimiter": "。"},
		ParserConfigProvided: true,
	}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset failed: code=%d err=%v", code, err)
	}

	stored := loadStoredDataset(t, datasetID)
	node := chunkerParams(t, stored.ParserConfig)
	if got := delimiterList(t, stored.ParserConfig); len(got) != 1 || got[0] != "。" {
		t.Fatalf("delimiters = %#v, want the canonical list [\"。\"]", got)
	}
	if got, _ := node["chunk_token_size"].(float64); got != 300 {
		t.Fatalf("chunk_token_size = %#v, want the existing 300 preserved when the selection is only repeated", node["chunk_token_size"])
	}
}

// TestUpdateDataset_FlatDelimiterKeepsChildDelimiters pins that the
// delimiter-only path writes the delimiter onto the persisted config instead of
// re-deriving it, so an explicit child delimiter survives.
func TestUpdateDataset_FlatDelimiterKeepsChildDelimiters(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	chunkMethod := "general"
	parseType := 1
	created, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:      "ds-flat-delimiter-children",
		ParserID:  &chunkMethod,
		ParseType: &parseType,
		ParserConfig: map[string]interface{}{
			service.GeneralChunkerNodeID: map[string]interface{}{
				"chunk_token_size":    300,
				"parent_child":        true,
				"children_delimiters": []string{"\n\n"},
			},
		},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CreateDataset failed: code=%d err=%v", code, err)
	}
	datasetID, _ := created["id"].(string)

	before := chunkerParams(t, loadStoredDataset(t, datasetID).ParserConfig)
	beforeChildren, hadChildren := before["children_delimiters"]
	if !hadChildren {
		t.Fatalf("create did not persist children_delimiters: %#v", before)
	}

	if _, code, err := testDatasetUpdateService(t).UpdateDataset(ctx, datasetID, service.UpdateDatasetRequest{
		ParserConfig:         map[string]interface{}{"delimiter": "。"},
		ParserConfigProvided: true,
	}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset failed: code=%d err=%v", code, err)
	}

	after := chunkerParams(t, loadStoredDataset(t, datasetID).ParserConfig)
	if !datasetJSONEqual(after["children_delimiters"], beforeChildren) {
		t.Fatalf("children_delimiters = %#v, want the saved value %#v preserved", after["children_delimiters"], beforeChildren)
	}
	if got, _ := after["chunk_token_size"].(float64); got != 300 {
		t.Fatalf("chunk_token_size = %#v, want 300 preserved", after["chunk_token_size"])
	}
}

// TestUpdateDataset_StoredNaiveRowKeepsOverridesOnRepeatedGeneral pins the
// resolved-selection comparison: a migrated row stores "naive" while the API
// reports "general", so repeating "general" with the delimiter the row already
// carries is a no-op. The later parser-switch fallback must not read that raw ID
// difference as a switch and rebuild the config from defaults.
func TestUpdateDataset_StoredNaiveRowKeepsOverridesOnRepeatedGeneral(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	chunkMethod := "general"
	parseType := 1
	created, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:      "ds-flat-delimiter-naive-row",
		ParserID:  &chunkMethod,
		ParseType: &parseType,
		ParserConfig: map[string]interface{}{
			"delimiter":                  "。",
			service.GeneralChunkerNodeID: map[string]interface{}{"chunk_token_size": 300},
		},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CreateDataset failed: code=%d err=%v", code, err)
	}
	datasetID, _ := created["id"].(string)
	// A migrated row keeps the legacy parser ID that the API canonicalises.
	if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", datasetID).
		Update("parser_id", "naive").Error; err != nil {
		t.Fatalf("seed legacy parser_id: %v", err)
	}

	if _, code, err := testDatasetUpdateService(t).UpdateDataset(ctx, datasetID, service.UpdateDatasetRequest{
		ParseType:            &parseType,
		ParserID:             &chunkMethod,
		ParserConfig:         map[string]interface{}{"delimiter": "。"},
		ParserConfigProvided: true,
	}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset failed: code=%d err=%v", code, err)
	}

	node := chunkerParams(t, loadStoredDataset(t, datasetID).ParserConfig)
	if got, _ := node["chunk_token_size"].(float64); got != 300 {
		t.Fatalf("chunk_token_size = %#v, want the existing 300 preserved when the selection only repeats", node["chunk_token_size"])
	}
}

// TestUpdateDataset_EmptyStoredPipelineIDKeepsOverrides pins the second
// resolved-selection case: a stored empty pipeline_id resolves to the built-in
// selection, so a delimiter-only update with the selection omitted must not read
// it as a mode change and rebuild the config.
func TestUpdateDataset_EmptyStoredPipelineIDKeepsOverrides(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	chunkMethod := "general"
	parseType := 1
	created, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:      "ds-flat-delimiter-empty-pipeline",
		ParserID:  &chunkMethod,
		ParseType: &parseType,
		ParserConfig: map[string]interface{}{
			service.GeneralChunkerNodeID: map[string]interface{}{"chunk_token_size": 300},
		},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CreateDataset failed: code=%d err=%v", code, err)
	}
	datasetID, _ := created["id"].(string)
	if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", datasetID).
		Update("pipeline_id", "").Error; err != nil {
		t.Fatalf("seed empty pipeline_id: %v", err)
	}

	if _, code, err := testDatasetUpdateService(t).UpdateDataset(ctx, datasetID, service.UpdateDatasetRequest{
		ParserConfig:         map[string]interface{}{"delimiter": "。"},
		ParserConfigProvided: true,
	}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset failed: code=%d err=%v", code, err)
	}

	node := chunkerParams(t, loadStoredDataset(t, datasetID).ParserConfig)
	if got, _ := node["chunk_token_size"].(float64); got != 300 {
		t.Fatalf("chunk_token_size = %#v, want 300 preserved for an empty stored pipeline_id", node["chunk_token_size"])
	}
}

// TestUpdateDataset_RetiredFlatKeyDoesNotResetOverrides pins that a retired flat
// key dropped by validation does not count as a settings edit: the request is
// still delimiter-only, so the saved overrides survive.
func TestUpdateDataset_RetiredFlatKeyDoesNotResetOverrides(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	chunkMethod := "general"
	parseType := 1
	created, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:      "ds-flat-delimiter-retired-key",
		ParserID:  &chunkMethod,
		ParseType: &parseType,
		ParserConfig: map[string]interface{}{
			service.GeneralChunkerNodeID: map[string]interface{}{"chunk_token_size": 300},
		},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CreateDataset failed: code=%d err=%v", code, err)
	}
	datasetID, _ := created["id"].(string)

	if _, code, err := testDatasetUpdateService(t).UpdateDataset(ctx, datasetID, service.UpdateDatasetRequest{
		ParserConfig: map[string]interface{}{
			"delimiter":       "。",
			"chunk_token_num": 100,
		},
		ParserConfigProvided: true,
	}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset failed: code=%d err=%v", code, err)
	}

	node := chunkerParams(t, loadStoredDataset(t, datasetID).ParserConfig)
	if got := delimiterList(t, loadStoredDataset(t, datasetID).ParserConfig); len(got) != 1 || got[0] != "。" {
		t.Fatalf("delimiters = %#v, want the canonical list [\"。\"]", got)
	}
	if got, _ := node["chunk_token_size"].(float64); got != 300 {
		t.Fatalf("chunk_token_size = %#v, want 300 preserved when only a retired flat key accompanied the delimiter", node["chunk_token_size"])
	}
}

// TestUpdateDataset_RebuildBranchAppliesSubmittedSettings pins the rebuild
// branch: a submission that really changes a parsing setting is built from the
// DSL with those settings and stored.
func TestUpdateDataset_RebuildBranchAppliesSubmittedSettings(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	chunkMethod := "general"
	parseType := 1
	created, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:      "ds-rebuild-branch",
		ParserID:  &chunkMethod,
		ParseType: &parseType,
		ParserConfig: map[string]interface{}{
			service.GeneralChunkerNodeID: map[string]interface{}{"chunk_token_size": 300},
		},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CreateDataset failed: code=%d err=%v", code, err)
	}
	datasetID, _ := created["id"].(string)

	if _, code, err := testDatasetUpdateService(t).UpdateDataset(ctx, datasetID, service.UpdateDatasetRequest{
		ParserConfig: map[string]interface{}{
			service.GeneralChunkerNodeID: map[string]interface{}{"chunk_token_size": 640},
		},
		ParserConfigProvided: true,
	}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset failed: code=%d err=%v", code, err)
	}

	node := chunkerParams(t, loadStoredDataset(t, datasetID).ParserConfig)
	if got, _ := node["chunk_token_size"].(float64); got != 640 {
		t.Fatalf("chunk_token_size = %#v, want the submitted 640", node["chunk_token_size"])
	}
}

// TestUpdateDataset_ParserSwitchBranchResetsDefaults pins the parser-switch
// branch: moving to a different built-in parser replaces the saved overrides
// with that parser's defaults.
func TestUpdateDataset_ParserSwitchBranchResetsDefaults(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	chunkMethod := "general"
	parseType := 1
	created, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:      "ds-parser-switch-branch",
		ParserID:  &chunkMethod,
		ParseType: &parseType,
		ParserConfig: map[string]interface{}{
			service.GeneralChunkerNodeID: map[string]interface{}{"chunk_token_size": 300},
		},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CreateDataset failed: code=%d err=%v", code, err)
	}
	datasetID, _ := created["id"].(string)

	switched := "book"
	if _, code, err := testDatasetUpdateService(t).UpdateDataset(ctx, datasetID, service.UpdateDatasetRequest{
		ParserID:  &switched,
		ParseType: &parseType,
	}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset failed: code=%d err=%v", code, err)
	}

	stored := loadStoredDataset(t, datasetID)
	node, ok := stored.ParserConfig[service.GeneralChunkerNodeID].(map[string]any)
	if ok {
		if got, _ := node["chunk_token_size"].(float64); got == 300 {
			t.Fatalf("chunk_token_size = %#v, want the new parser's defaults after a switch", node["chunk_token_size"])
		}
	}
}

// TestUpdateDataset_DescriptionOnlyUpdateKeepsParserConfig pins the guard that
// no parsing change means no parser_config write: a rename must not reach any
// of the branches that reset the config.
func TestUpdateDataset_DescriptionOnlyUpdateKeepsParserConfig(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	chunkMethod := "general"
	parseType := 1
	created, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:      "ds-description-only",
		ParserID:  &chunkMethod,
		ParseType: &parseType,
		ParserConfig: map[string]interface{}{
			service.GeneralChunkerNodeID: map[string]interface{}{"chunk_token_size": 300},
		},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CreateDataset failed: code=%d err=%v", code, err)
	}
	datasetID, _ := created["id"].(string)

	renamed := "ds-description-only-renamed"
	if _, code, err := testDatasetUpdateService(t).UpdateDataset(ctx, datasetID, service.UpdateDatasetRequest{
		Name: &renamed,
	}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset failed: code=%d err=%v", code, err)
	}

	node := chunkerParams(t, loadStoredDataset(t, datasetID).ParserConfig)
	if got, _ := node["chunk_token_size"].(float64); got != 300 {
		t.Fatalf("chunk_token_size = %#v, want the saved 300 untouched by a rename", node["chunk_token_size"])
	}
}
