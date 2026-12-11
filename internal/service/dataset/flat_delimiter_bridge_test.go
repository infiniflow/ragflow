package dataset

import (
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service"
)

// chunkerDelimiters reads the canonical delimiters value persisted on the
// General chunker node of a parser_config map.
func chunkerDelimiters(t *testing.T, parserConfig any) any {
	t.Helper()
	config, ok := parserConfig.(entity.JSONMap)
	if !ok {
		if m, isMap := parserConfig.(map[string]any); isMap {
			config = entity.JSONMap(m)
		} else {
			t.Fatalf("parser_config type = %T, want entity.JSONMap", parserConfig)
		}
	}
	node, ok := config[service.GeneralChunkerNodeID].(map[string]any)
	if !ok {
		t.Fatalf("no %s node in parser_config: %#v", service.GeneralChunkerNodeID, config)
	}
	return node["delimiters"]
}

// TestCreateDataset_BridgesFlatDelimiter pins #20497 Defect 1: a flat
// parser_config delimiter submitted to POST /api/v1/datasets must be persisted
// on the canonical chunker node instead of being dropped by validation and
// replaced with the template default.
func TestCreateDataset_BridgesFlatDelimiter(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	chunkMethod := "naive"
	parseType := 1
	result, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:         "ds-flat-delimiter",
		ParserID:     &chunkMethod,
		ParseType:    &parseType,
		ParserConfig: map[string]interface{}{"delimiter": "\n##\n"},
	})
	if err != nil {
		t.Fatalf("CreateDataset failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected success code, got %d", code)
	}
	if got := chunkerDelimiters(t, result["parser_config"]); got != "\n##\n" {
		t.Fatalf("persisted delimiters = %#v, want the submitted flat value", got)
	}
}

// TestUpdateDataset_BridgesFlatDelimiterOverExistingValue pins the update path:
// a flat singular delimiter must replace an existing persisted delimiter even
// though validation empties the request map before the rebuild.
func TestUpdateDataset_BridgesFlatDelimiterOverExistingValue(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	chunkMethod := "naive"
	parseType := 1
	created, code, err := testDatasetCreateService(t).CreateDataset(ctx, &service.CreateDatasetRequest{
		Name:         "ds-flat-delimiter-update",
		ParserID:     &chunkMethod,
		ParseType:    &parseType,
		ParserConfig: map[string]interface{}{"delimiter": "\n##\n"},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CreateDataset failed: code=%d err=%v", code, err)
	}
	datasetID, _ := created["id"].(string)
	if datasetID == "" {
		t.Fatalf("created dataset has no id: %#v", created)
	}

	if _, code, err := testDatasetUpdateService(t).UpdateDataset(ctx, datasetID, service.UpdateDatasetRequest{
		ParserConfig:         map[string]interface{}{"delimiter": "\n--\n"},
		ParserConfigProvided: true,
	}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset failed: code=%d err=%v", code, err)
	}

	var stored entity.Knowledgebase
	if err := dao.DB.Where("id = ?", datasetID).Take(&stored).Error; err != nil {
		t.Fatalf("load persisted dataset: %v", err)
	}
	if got := chunkerDelimiters(t, stored.ParserConfig); got != "\n--\n" {
		t.Fatalf("persisted delimiters = %#v, want the flat update value", got)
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
		ParserConfig: map[string]interface{}{"delimiter": "\n##\n"},
	})
	if err == nil {
		t.Fatal("expected an argument error for a flat delimiter on a canvas dataset")
	}
	if code != common.CodeArgumentError {
		t.Fatalf("code = %d, want %d", code, common.CodeArgumentError)
	}
}

// TestUpdateDataset_FlatDelimiterKeepsExistingOverrides guards the path a
// delimiter-only PATCH takes: it must change the delimiter without resetting
// the other component overrides the dataset already carries.
func TestUpdateDataset_FlatDelimiterKeepsExistingOverrides(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertCreateDatasetTenant(t, "tenant-1")
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")

	chunkMethod := "naive"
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
		ParserConfig:         map[string]interface{}{"delimiter": "\n##\n"},
		ParserConfigProvided: true,
	}); err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDataset failed: code=%d err=%v", code, err)
	}

	var stored entity.Knowledgebase
	if err := dao.DB.Where("id = ?", datasetID).Take(&stored).Error; err != nil {
		t.Fatalf("load persisted dataset: %v", err)
	}
	node, ok := stored.ParserConfig[service.GeneralChunkerNodeID].(map[string]any)
	if !ok {
		t.Fatalf("no chunker node after the delimiter update: %#v", stored.ParserConfig)
	}
	if got := node["delimiters"]; got != "\n##\n" {
		t.Fatalf("delimiters = %#v, want the flat update value", got)
	}
	if got, _ := node["chunk_token_size"].(float64); got != 300 {
		t.Fatalf("chunk_token_size = %#v, want the existing 300 preserved", node["chunk_token_size"])
	}
}

