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

package dataset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/task"
	"ragflow/internal/ingestion/task/indexdoc"
	"ragflow/internal/service"

	"ragflow/internal/engine/types"
)

type embeddingCheckRoundTripper func(*http.Request) (*http.Response, error)

func (f embeddingCheckRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestCheckEmbeddingMatchesIngestion(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	const (
		tenantID  = "tenant-1"
		datasetID = "kb-1"
		modelID   = "aabbccdd11223344aabbccdd11223344"
		name      = "钟楼里的地图.md"
		content   = "钟楼里的地图\n\n失踪的铃声\n钟楼突然不再报时。"
	)
	insertDatasetUpdateKB(t, datasetID, tenantID, "Map")
	insertDatasetUpdateModelProvider(t, "provider-1", tenantID, "SILICONFLOW")
	insertDatasetUpdateModelInstance(t, "instance-1", "provider-1", "test")
	insertDatasetUpdateTenantModel(t, modelID, "provider-1", "instance-1", "test-embedding", int(entity.ModelTypeEmbedding))

	params := map[string]any{
		"search_method": []string{"embedding"}, "fields": "text", "filename_embd_weight": 0.1,
	}
	doc := &entity.Document{
		ID: "doc-1", KbID: datasetID, Name: sptr(name),
		ParserConfig: entity.JSONMap{"Tokenizer:Map": params},
	}
	if err := db.Create(doc).Error; err != nil {
		t.Fatal(err)
	}

	client := common.GetSSRFHTTPClient()
	originalTransport := client.Transport
	t.Cleanup(func() { client.Transport = originalTransport })
	var inputs [][]string
	client.Transport = embeddingCheckRoundTripper(func(req *http.Request) (*http.Response, error) {
		var payload struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			return nil, err
		}
		inputs = append(inputs, payload.Input)
		vector := "[0,0,1]"
		if reflect.DeepEqual(payload.Input, []string{name}) {
			vector = "[1,0,0]"
		} else if reflect.DeepEqual(payload.Input, []string{content}) {
			vector = "[0,1,0]"
		}
		body := fmt.Sprintf(`{"data":[{"embedding":%s,"index":0}]}`, vector)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})

	ctx := withDatasetTestContext(t.Context(), tenantID, tenantID)
	model, err := service.NewModelFactory().NewEmbeddingModel(ctx, modelID)
	if err != nil {
		t.Fatal(err)
	}
	tokenizer, err := component.NewTokenizerComponentWithResolver(params, func(context.Context, string, string) (component.Embedder, string, error) {
		return task.NewEmbeddingEncoder(model), modelID, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := tokenizer.Invoke(ctx, db, map[string]any{
		"name": name, "tenant_id": tenantID, "kb_id": datasetID,
		"chunks": []map[string]any{{"text": content, "questions": []string{"铃声在哪？"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rows := out["chunks"].([]map[string]any)
	if _, err := indexdoc.ProcessChunksForPipeline(rows, doc.ID, name, time.Time{}); err != nil {
		t.Fatal(err)
	}
	row := rows[0]
	if _, exists := row["extra"]; exists {
		t.Fatalf("tokenizer wrote extra: %v", row["extra"])
	}
	row["title_tks"] = "钟楼 里 的 地图"
	row["content_ltks"] = "钟楼 里 的 地图 失踪 的 铃声 钟楼 突然 不再 报时"
	svc := testDatasetUpdateService(t)
	want := [][]string{{name}, {content}}
	if !reflect.DeepEqual(inputs, want) {
		t.Fatalf("ingestion inputs = %q, want %q", inputs, want)
	}
	checkRequest := &service.CheckEmbeddingRequest{EmbeddingID: modelID, CheckNum: new(1)}
	for _, tc := range []struct {
		name     string
		docName  string
		settings entity.JSONMap
	}{
		{name: "fresh"},
		{name: "renamed with recorded input", docName: "new name.md"},
		{name: "changed weight", settings: entity.JSONMap{"Tokenizer:Map": map[string]any{
			"fields": "text", "filename_embd_weight": 0,
		}}},
		{name: "changed fields", settings: entity.JSONMap{"Tokenizer:Map": map[string]any{
			"fields": "questions", "filename_embd_weight": 0.75,
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docName, settings := name, doc.ParserConfig
			if tc.docName != "" {
				docName = tc.docName
			}
			if tc.settings != nil {
				settings = tc.settings
			}
			if err := db.Model(&entity.Document{}).Where("id = ?", doc.ID).
				Updates(map[string]any{"name": docName, "parser_config": settings}).Error; err != nil {
				t.Fatal(err)
			}
			// A document rename mirrors the name into the chunk, leaving its
			// vector in place. Saving parser settings changes only the document.
			stored := maps.Clone(row)
			stored["docnm_kwd"] = docName
			if tc.docName != "" {
				stored["extra"] = map[string]any{"embedding_input": types.ChunkEmbeddingInput{
					Title: name, Fields: []string{"text"}, TitleWeight: 0.75,
				}}
				stored["q_3_vec"] = []float64{0.75, 0.25, 0}
			}
			svc.docEngine = &switchProbeEngine{chunk: stored}
			inputs = nil
			result, code, err := svc.CheckEmbedding(ctx, datasetID, checkRequest)
			if err != nil || code != common.CodeSuccess {
				t.Fatalf("CheckEmbedding = %+v, code %v, err %v", result, code, err)
			}
			if !reflect.DeepEqual(inputs, want) {
				t.Fatalf("embedding inputs = %q, want %q", inputs, want)
			}
			if result.Summary.Valid != 1 || result.Summary.AvgCosSim != 1 || result.Summary.MatchMode != "title_and_content" {
				t.Fatalf("embedding check summary = %+v", result.Summary)
			}
			if result.Results[0].DocName != docName {
				t.Fatalf("result document name = %q, want %q", result.Results[0].DocName, docName)
			}
		})
	}
	t.Run("reject invalid extra before embedding", func(t *testing.T) {
		stored := maps.Clone(row)
		stored["extra"] = "{bad"
		svc.docEngine = &switchProbeEngine{chunk: stored}
		inputs = nil
		if _, _, err := svc.CheckEmbedding(ctx, datasetID, checkRequest); err == nil || len(inputs) != 0 {
			t.Fatalf("invalid extra: err=%v, provider calls=%d", err, len(inputs))
		}
	})
	t.Run("legacy content vector", func(t *testing.T) {
		stored := maps.Clone(row)
		delete(stored, "extra")
		stored["q_3_vec"] = []float64{0, 1, 0}
		svc.docEngine = &switchProbeEngine{chunk: stored}
		inputs = nil
		result, code, err := svc.CheckEmbedding(ctx, datasetID, checkRequest)
		if err != nil || code != common.CodeSuccess {
			t.Fatalf("CheckEmbedding = %+v, code %v, err %v", result, code, err)
		}
		if result.Summary.AvgCosSim != 0.9939 || result.Summary.MatchMode != "title_and_content" ||
			!reflect.DeepEqual(inputs, want) {
			t.Fatalf("summary = %+v, inputs = %q", result.Summary, inputs)
		}
	})
	t.Run("find five valid chunks within the candidate budget", func(t *testing.T) {
		engine := &embeddingCheckCandidateEngine{}
		for i := range 105 {
			stored := maps.Clone(row)
			stored["id"] = fmt.Sprintf("candidate-%d", i)
			if i < 95 {
				switch i % 3 {
				case 0:
					stored["type_kwd"] = "wiki_page"
				case 1:
					delete(stored, "q_3_vec")
				case 2:
					stored["content_with_weight"] = "<table><td></td></table>"
				}
			}
			engine.rows = append(engine.rows, stored)
		}
		svc.docEngine = engine
		inputs = nil
		result, code, err := svc.CheckEmbedding(ctx, datasetID, &service.CheckEmbeddingRequest{EmbeddingID: modelID})
		if err != nil || code != common.CodeSuccess {
			t.Fatalf("CheckEmbedding = %+v, code %v, err %v", result, code, err)
		}
		if result.Summary.Sampled != 5 || result.Summary.Valid != 5 || result.Summary.AvgCosSim != 1 || len(inputs) != 10 {
			t.Fatalf("summary = %+v, provider calls = %d", result.Summary, len(inputs))
		}
		if engine.searchHits != 1 || engine.limit != 100 || engine.chunkReads > 100 {
			t.Fatalf("searches = %d, row limit = %d, chunk reads = %d", engine.searchHits, engine.limit, engine.chunkReads)
		}
	})
	for _, tc := range []struct {
		name  string
		chunk map[string]any
		code  common.ErrorCode
	}{
		{name: "empty", code: common.CodeSuccess},
		{name: "only compiled sample", chunk: map[string]any{"id": "compiled", "compile_kwd": "graph"}, code: common.CodeDataError},
		{name: "only unavailable sample", chunk: map[string]any{"id": "unavailable", "available_int": 0}, code: common.CodeDataError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc.docEngine = &switchProbeEngine{chunk: tc.chunk}
			inputs = nil
			result, code, err := svc.CheckEmbedding(ctx, datasetID, checkRequest)
			if code != tc.code || (err == nil) != (code == common.CodeSuccess) {
				t.Fatalf("CheckEmbedding = %+v, code %v, err %v", result, code, err)
			}
			if result == nil || result.Summary.Valid != 0 || len(inputs) > 0 {
				t.Fatalf("expected no comparisons, got %+v and inputs %q", result, inputs)
			}
		})
	}
}

type embeddingCheckCandidateEngine struct {
	fakeChatDocEngine
	rows       []map[string]any
	limit      int
	searchHits int
	chunkReads int
}

func (e *embeddingCheckCandidateEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	e.searchHits++
	e.limit = req.Limit
	return &types.SearchResult{Total: int64(len(e.rows)), Chunks: e.rows[req.Offset:min(req.Offset+req.Limit, len(e.rows))]}, nil
}

func (e *embeddingCheckCandidateEngine) GetChunk(_ context.Context, _, id string, _ []string) (interface{}, error) {
	e.chunkReads++
	for _, row := range e.rows {
		if row["id"] == id {
			return row, nil
		}
	}
	return nil, nil
}

// switchProbeEngine answers the two calls the dimension check makes: a one-hit
// search and the chunk read that follows it.
type switchProbeEngine struct {
	fakeChatDocEngine
	chunk      map[string]interface{}
	searchErr  error
	searchHits int
}

func (e *switchProbeEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	e.searchHits++
	if e.searchErr != nil {
		return nil, e.searchErr
	}
	if e.chunk == nil || (e.chunk["available_int"] == 0 && !req.IncludeUnavailable) {
		return &types.SearchResult{}, nil
	}
	id, _ := e.chunk["id"].(string)
	return &types.SearchResult{
		Chunks: []map[string]interface{}{{"id": id, "chunk_id": id}},
		Total:  1,
	}, nil
}

func (e *switchProbeEngine) GetChunk(context.Context, string, string, []string) (interface{}, error) {
	if e.chunk == nil {
		return nil, nil
	}
	return e.chunk, nil
}

// chunkWithVector builds a stored chunk carrying a vector of the given size.
func chunkWithVector(dim int) map[string]interface{} {
	return map[string]interface{}{
		"id":                         "chunk-1",
		"kb_id":                      "kb-1",
		fmt.Sprintf("q_%d_vec", dim): make([]float64, dim),
		"content_with_weight":        "hello",
	}
}

// stubDimensionProbe answers the candidate model's dimension without a provider.
func stubDimensionProbe(t *testing.T, dim int, err error) {
	t.Helper()
	previous := embeddingDimensionProbe
	embeddingDimensionProbe = func(context.Context, string, string) (int, error) {
		return dim, err
	}
	t.Cleanup(func() { embeddingDimensionProbe = previous })
}

func switchTestKB(chunkNum int64) *entity.Knowledgebase {
	return &entity.Knowledgebase{
		ID:       "kb-1",
		TenantID: "tenant-1",
		EmbdID:   "bge-384@Builtin",
		ChunkNum: chunkNum,
	}
}

func TestValidateEmbeddingSwitchSkipsDatasetWithoutChunks(t *testing.T) {
	engine := &switchProbeEngine{chunk: chunkWithVector(384)}
	stubDimensionProbe(t, 1024, nil)

	svc := &DatasetService{docEngine: engine}
	code, err := svc.validateEmbeddingSwitch(context.Background(), switchTestKB(0), "big-1024@Builtin")
	if err != nil {
		t.Fatalf("expected the switch to be allowed, got %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected CodeSuccess, got %v", code)
	}
	if engine.searchHits != 0 {
		t.Fatalf("expected no engine round trip for a chunkless dataset, got %d", engine.searchHits)
	}
}

func TestValidateEmbeddingSwitchSkipsUnchangedModel(t *testing.T) {
	engine := &switchProbeEngine{chunk: chunkWithVector(384)}
	stubDimensionProbe(t, 1024, nil)

	svc := &DatasetService{docEngine: engine}
	code, err := svc.validateEmbeddingSwitch(context.Background(), switchTestKB(5), "bge-384@Builtin")
	if err != nil {
		t.Fatalf("expected the same model to be allowed, got %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected CodeSuccess, got %v", code)
	}
	if engine.searchHits != 0 {
		t.Fatalf("expected no engine round trip when the model does not change, got %d", engine.searchHits)
	}
}

func TestValidateEmbeddingSwitchRejectsDimensionChange(t *testing.T) {
	engine := &switchProbeEngine{chunk: chunkWithVector(384)}
	stubDimensionProbe(t, 1024, nil)

	svc := &DatasetService{docEngine: engine}
	code, err := svc.validateEmbeddingSwitch(context.Background(), switchTestKB(5), "big-1024@Builtin")
	if err == nil {
		t.Fatal("expected the dimension change to be rejected")
	}
	if code != common.CodeDataError {
		t.Fatalf("expected CodeDataError, got %v", code)
	}
	for _, want := range []string{"384", "1024", "q_384_vec"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("expected the error to mention %q, got %q", want, err.Error())
		}
	}
}

func TestValidateEmbeddingSwitchAcceptsSameDimension(t *testing.T) {
	engine := &switchProbeEngine{chunk: chunkWithVector(384)}
	stubDimensionProbe(t, 384, nil)

	svc := &DatasetService{docEngine: engine}
	code, err := svc.validateEmbeddingSwitch(context.Background(), switchTestKB(5), "other-384@Builtin")
	if err != nil {
		t.Fatalf("expected a same-dimension switch to be allowed, got %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected CodeSuccess, got %v", code)
	}
}

func TestValidateEmbeddingSwitchAllowsWhenNoStoredVector(t *testing.T) {
	// The dataset counts a chunk but the sampled row holds no vector (embedding
	// disabled): there is no stored dimension to strand.
	engine := &switchProbeEngine{chunk: map[string]interface{}{"id": "chunk-1", "content_with_weight": "hello"}}
	stubDimensionProbe(t, 1024, nil)

	svc := &DatasetService{docEngine: engine}
	code, err := svc.validateEmbeddingSwitch(context.Background(), switchTestKB(5), "big-1024@Builtin")
	if err != nil {
		t.Fatalf("expected the switch to be allowed, got %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected CodeSuccess, got %v", code)
	}
}

func TestValidateEmbeddingSwitchFailsClosedWhenSampleFails(t *testing.T) {
	engine := &switchProbeEngine{searchErr: errors.New("engine unavailable")}
	stubDimensionProbe(t, 384, nil)

	svc := &DatasetService{docEngine: engine}
	code, err := svc.validateEmbeddingSwitch(context.Background(), switchTestKB(5), "other-384@Builtin")
	if err == nil {
		t.Fatal("expected an unreadable sample to reject the switch")
	}
	if code != common.CodeServerError {
		t.Fatalf("expected CodeServerError, got %v", code)
	}
}

func TestValidateEmbeddingSwitchRejectsUnresolvableCandidate(t *testing.T) {
	engine := &switchProbeEngine{chunk: chunkWithVector(384)}
	stubDimensionProbe(t, 0, errors.New("model not found"))

	svc := &DatasetService{docEngine: engine}
	code, err := svc.validateEmbeddingSwitch(context.Background(), switchTestKB(5), "missing@Builtin")
	if err == nil {
		t.Fatal("expected an unresolvable candidate model to be rejected")
	}
	if code != common.CodeDataError {
		t.Fatalf("expected CodeDataError, got %v", code)
	}
}

// TestUpdateDatasetRejectsIncompatibleEmbeddingSwitch covers the API path: a
// request that skips the console still cannot move a dataset holding vectors to
// a model of another dimension, and nothing is persisted.
func TestUpdateDatasetRejectsIncompatibleEmbeddingSwitch(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Dataset")
	if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("chunk_num", 5).Error; err != nil {
		t.Fatalf("seed chunk_num: %v", err)
	}
	stubDimensionProbe(t, 1024, nil)

	svc := testDatasetUpdateService(t)
	svc.docEngine = &switchProbeEngine{chunk: chunkWithVector(384)}

	embeddingModel := "big-1024@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &embeddingModel})
	if err == nil {
		t.Fatal("expected the update to be rejected")
	}
	if code != common.CodeDataError {
		t.Fatalf("expected CodeDataError, got %v", code)
	}

	var persisted entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").First(&persisted).Error; err != nil {
		t.Fatalf("load dataset: %v", err)
	}
	if persisted.EmbdID != "BAAI/bge-large-zh-v1.5@Builtin" {
		t.Fatalf("expected embd_id to stay unchanged, got %q", persisted.EmbdID)
	}
}
