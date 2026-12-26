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
	"slices"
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

	"gorm.io/gorm"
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
		"search_method": []string{"embedding"}, "fields": "text", "filename_embd_weight": 0.75,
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
		{name: "renamed", docName: "new name.md"},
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
				// Infinity returns extra as a JSON string.
				extra, err := json.Marshal(stored["extra"])
				if err != nil {
					t.Fatal(err)
				}
				stored["extra"] = string(extra)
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
		if result.Summary.AvgCosSim != 1 || result.Summary.MatchMode != "content_only" ||
			!reflect.DeepEqual(inputs, [][]string{{content}}) {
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

// switchProbeEngine answers the two calls the dimension check makes: the
// sampled search and the chunk reads that follow it.
type switchProbeEngine struct {
	fakeChatDocEngine
	chunk      map[string]interface{}
	chunks     []map[string]interface{}
	searchErr  error
	searchHits int
	// unreadable lists chunk ids the search returns but the read cannot produce,
	// which is how Infinity answers a failed table query: no row, no error.
	unreadable map[string]bool
	// includeUnavailable records whether the scan asked the engine for the rows
	// the retrieval path hides.
	includeUnavailable bool
	// onGetChunk runs after the stored chunk was read, inside the preflight
	// window before the update takes its row lock.
	onGetChunk func()
}

// scanSeesRow mirrors how the engines treat availability: an explicit
// available_int filter keeps only the rows it matches, and a caller that does
// not opt out of the retrieval default never sees a disabled chunk.
func scanSeesRow(row map[string]interface{}, req *types.SearchRequest) bool {
	avail, ok := row["available_int"].(int)
	if !ok {
		return true
	}
	if wanted, explicit := req.Filter["available_int"]; explicit {
		if w, ok := wanted.(int); ok {
			return avail == w
		}
	}
	return req.IncludeUnavailable || avail != 0
}

func (e *switchProbeEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	e.searchHits++
	e.includeUnavailable = req.IncludeUnavailable
	if e.searchErr != nil {
		return nil, e.searchErr
	}
	rows := e.chunks
	if rows == nil && e.chunk != nil {
		rows = []map[string]interface{}{e.chunk}
	}
	visible := make([]map[string]interface{}, 0, len(rows))
	for _, row := range rows {
		if scanSeesRow(row, req) {
			visible = append(visible, row)
		}
	}
	rows = visible
	total := len(rows)
	start := req.Offset
	if start > total {
		start = total
	}
	end := total
	if req.Limit > 0 && start+req.Limit < end {
		end = start + req.Limit
	}
	hits := make([]map[string]interface{}, 0, end-start)
	for _, row := range rows[start:end] {
		id, _ := row["id"].(string)
		hits = append(hits, map[string]interface{}{"id": id, "chunk_id": id})
	}
	return &types.SearchResult{Chunks: hits, Total: int64(total)}, nil
}

func (e *switchProbeEngine) GetChunk(_ context.Context, _ string, chunkID string, _ []string) (interface{}, error) {
	if e.onGetChunk != nil {
		e.onGetChunk()
	}
	if e.unreadable[chunkID] {
		return nil, nil
	}
	if e.chunk != nil && e.chunk["id"] == chunkID {
		return e.chunk, nil
	}
	for _, row := range e.chunks {
		if row["id"] == chunkID {
			return row, nil
		}
	}
	return nil, nil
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
	code, err := svc.validateEmbeddingSwitch(context.Background(), switchTestKB(1), "big-1024@Builtin")
	if err != nil {
		t.Fatalf("expected the switch to be allowed, got %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected CodeSuccess, got %v", code)
	}
}

// A complete scan reads every chunk the row counts. Fewer inspected rows than
// chunks means an offset page moved under the walk (a row was deleted after it
// was read) or the index is behind the count; neither proves absence.
func TestValidateEmbeddingSwitchRejectsWhenTheScanSeesFewerChunksThanCounted(t *testing.T) {
	engine := &switchProbeEngine{chunk: map[string]interface{}{"id": "chunk-1", "content_with_weight": "hello"}}
	stubDimensionProbe(t, 1024, nil)

	svc := &DatasetService{docEngine: engine}
	code, err := svc.validateEmbeddingSwitch(context.Background(), switchTestKB(2), "big-1024@Builtin")
	if err == nil || code != common.CodeDataError {
		t.Fatalf("validateEmbeddingSwitch = (%d, %v), want the switch rejected as unproven", code, err)
	}
	if !strings.Contains(err.Error(), "cannot be proven safe") {
		t.Fatalf("error %q does not explain that the switch is unproven", err)
	}
}

// The chunk count alone cannot prove the vector state stayed still: a delete
// followed by a reservation restores the count while the reserved write is
// still about to store the old model's vector. The write sequence advances on
// every reservation, so the locked check must ask for a retry here.
func TestUpdateDatasetRetriesWhenADeleteAndReservationRestoreTheChunkCount(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Dataset")
	if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("chunk_num", 5).Error; err != nil {
		t.Fatalf("seed chunk_num: %v", err)
	}
	stubDimensionProbe(t, 384, nil)

	eng := &switchProbeEngine{chunk: chunkWithVector(384)}
	eng.onGetChunk = func() {
		// Delete one chunk and reserve another: the count returns to 5 while
		// the reservation advances the write sequence.
		if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").
			Updates(map[string]interface{}{
				"chunk_num":       4,
				"chunk_write_seq": gorm.Expr("chunk_write_seq + 1"),
			}).Error; err != nil {
			t.Fatalf("delete a chunk: %v", err)
		}
		if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").
			Updates(map[string]interface{}{
				"chunk_num":       5,
				"chunk_write_seq": gorm.Expr("chunk_write_seq + 1"),
			}).Error; err != nil {
			t.Fatalf("reserve a chunk: %v", err)
		}
	}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng

	embeddingModel := "big-384@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &embeddingModel})
	if err == nil || code != common.CodeServerError {
		t.Fatalf("UpdateDataset = (%d, %v), want a retry request", code, err)
	}
	if !strings.Contains(err.Error(), "retry the request") {
		t.Fatalf("error %q does not ask for a retry", err)
	}

	var persisted entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").First(&persisted).Error; err != nil {
		t.Fatalf("load dataset: %v", err)
	}
	if persisted.EmbdID != "BAAI/bge-large-zh-v1.5@Builtin" {
		t.Fatalf("embd_id = %q, want the binding kept until the reservation settles", persisted.EmbdID)
	}
}

// shiftingTotalEngine answers pages from a fixed row set while reporting a
// total that shrinks between pages, which is how offset paging sees a row
// deleted mid-walk: the next offset starts past a row it never read.
type shiftingTotalEngine struct {
	fakeChatDocEngine
	rows   []map[string]interface{}
	totals []int64
	calls  int
}

func (e *shiftingTotalEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	total := e.totals[len(e.totals)-1]
	if e.calls < len(e.totals) {
		total = e.totals[e.calls]
	}
	e.calls++
	start := req.Offset
	if start > len(e.rows) {
		start = len(e.rows)
	}
	end := len(e.rows)
	if req.Limit > 0 && start+req.Limit < end {
		end = start + req.Limit
	}
	hits := make([]map[string]interface{}, 0, end-start)
	for _, row := range e.rows[start:end] {
		id, _ := row["id"].(string)
		hits = append(hits, map[string]interface{}{"id": id, "chunk_id": id})
	}
	return &types.SearchResult{Chunks: hits, Total: total}, nil
}

func (e *shiftingTotalEngine) GetChunk(_ context.Context, _ string, chunkID string, _ []string) (interface{}, error) {
	for _, row := range e.rows {
		if row["id"] == chunkID {
			return row, nil
		}
	}
	return nil, nil
}

// Hidden parent rows are scanned but not counted in the dataset's chunk count.
// If a delete shrinks the set between pages, the offset walk skips a row while
// the scanned count still reaches the chunk count. The changed total must turn
// that walk into an unproven scan instead of a vectorless verdict.
func TestValidateEmbeddingSwitchRejectsWhenTheScanSetShrinksMidWalk(t *testing.T) {
	rows := make([]map[string]interface{}, 0, 51)
	rows = append(rows, map[string]interface{}{"id": "parent-1", "content_with_weight": "parent", "available_int": 0})
	for i := 0; i < 50; i++ {
		rows = append(rows, map[string]interface{}{
			"id":                  fmt.Sprintf("chunk-%02d", i),
			"content_with_weight": "no vector",
		})
	}
	// First page reports 51 rows (50 chunks + 1 hidden parent); the second
	// reports 50 after a row was deleted. scanned reaches the 50 counted
	// chunks either way, so only the total check can refuse the switch.
	engine := &shiftingTotalEngine{rows: rows, totals: []int64{51, 50}}
	stubDimensionProbe(t, 1024, nil)

	svc := &DatasetService{docEngine: engine}
	code, err := svc.validateEmbeddingSwitch(context.Background(), switchTestKB(50), "big-1024@Builtin")
	if err == nil || code != common.CodeDataError {
		t.Fatalf("validateEmbeddingSwitch = (%d, %v), want the switch rejected as unproven", code, err)
	}
	if !strings.Contains(err.Error(), "cannot be proven safe") {
		t.Fatalf("error %q does not explain that the switch is unproven", err)
	}
}

// A chunk write reserves its count while the old model is bound and inserts
// its vector afterwards. A reservation that lands after the preflight scan
// leaves the validated chunk count stale, so the locked check must ask for a
// retry instead of committing a binding the in-flight write did not see.
func TestUpdateDatasetRetriesWhenAChunkReservationLandsDuringPreflight(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Dataset")
	if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("chunk_num", 5).Error; err != nil {
		t.Fatalf("seed chunk_num: %v", err)
	}
	stubDimensionProbe(t, 384, nil)

	eng := &switchProbeEngine{chunk: chunkWithVector(384)}
	eng.onGetChunk = func() {
		if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").
			Update("chunk_num", 6).Error; err != nil {
			t.Fatalf("reserve a chunk: %v", err)
		}
	}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng

	embeddingModel := "big-384@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &embeddingModel})
	if err == nil || code != common.CodeServerError {
		t.Fatalf("UpdateDataset = (%d, %v), want a retry request", code, err)
	}
	if !strings.Contains(err.Error(), "retry the request") {
		t.Fatalf("error %q does not ask for a retry", err)
	}

	var persisted entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").First(&persisted).Error; err != nil {
		t.Fatalf("load dataset: %v", err)
	}
	if persisted.EmbdID != "BAAI/bge-large-zh-v1.5@Builtin" {
		t.Fatalf("embd_id = %q, want the binding kept until the reservation settles", persisted.EmbdID)
	}
}

func TestValidateEmbeddingSwitchFindsVectorBeyondAVectorlessSample(t *testing.T) {
	// The first sampled row carries no vector; the dataset still stores one in
	// its neighbour, so the switch into another dimension must be rejected.
	vectorless := map[string]interface{}{"id": "chunk-1", "content_with_weight": "no vector"}
	withVector := chunkWithVector(384)
	withVector["id"] = "chunk-2"
	engine := &switchProbeEngine{chunks: []map[string]interface{}{vectorless, withVector}}
	stubDimensionProbe(t, 1024, nil)

	svc := &DatasetService{docEngine: engine}
	code, err := svc.validateEmbeddingSwitch(context.Background(), switchTestKB(5), "big-1024@Builtin")
	if err == nil {
		t.Fatal("expected the dimension change to be rejected once a stored vector is found")
	}
	if code != common.CodeDataError {
		t.Fatalf("expected CodeDataError, got %v", code)
	}
	if !strings.Contains(err.Error(), "q_384_vec") {
		t.Fatalf("expected the error to name the stored vector column, got %q", err.Error())
	}
}

// A model switch can leave an empty vector column next to a populated one on
// the same row. Go does not fix map iteration order, so reading a single
// column could sample the empty one and let an incompatible switch through.
func TestValidateEmbeddingSwitchReadsEveryVectorColumnOfARow(t *testing.T) {
	chunk := chunkWithVector(384)
	chunk["q_1024_vec"] = []float64{}
	engine := &switchProbeEngine{chunk: chunk}
	stubDimensionProbe(t, 1024, nil)

	svc := &DatasetService{docEngine: engine}
	code, err := svc.validateEmbeddingSwitch(context.Background(), switchTestKB(5), "big-1024@Builtin")
	if err == nil {
		t.Fatal("expected the dimension change to be rejected despite the empty vector column")
	}
	if code != common.CodeDataError {
		t.Fatalf("expected CodeDataError, got %v", code)
	}
	if !strings.Contains(err.Error(), "q_384_vec") {
		t.Fatalf("expected the error to name the populated vector column, got %q", err.Error())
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

// The probe compared the vectors of the binding it read. When another update
// moves that binding before the row lock is taken, the stored vectors were
// rebuilt or replaced in between: the recorded validation no longer describes
// them, so the switch is rejected and the caller reopens the settings against
// the current row.
func TestUpdateDatasetRejectsSwitchWhenBindingMovesBeforeTheRowLock(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Dataset")
	if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("chunk_num", 5).Error; err != nil {
		t.Fatalf("seed chunk_num: %v", err)
	}
	stubDimensionProbe(t, 384, nil)

	engine := &switchProbeEngine{chunk: chunkWithVector(384)}
	engine.onGetChunk = func() {
		if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").
			Update("embd_id", "rebuilt-384@Builtin").Error; err != nil {
			t.Fatalf("move the binding: %v", err)
		}
	}
	svc := testDatasetUpdateService(t)
	svc.docEngine = engine

	embeddingModel := "big-384@Builtin"
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	_, code, err := svc.UpdateDataset(ctx, "kb-1", service.UpdateDatasetRequest{EmbeddingModel: &embeddingModel})
	if err == nil || code != common.CodeConflict {
		t.Fatalf("UpdateDataset = (%d, %v), want the switch rejected until the row is re-validated", code, err)
	}
	if !strings.Contains(err.Error(), "embedding model changed") {
		t.Fatalf("error %q does not report the moved binding", err)
	}

	var persisted entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").First(&persisted).Error; err != nil {
		t.Fatalf("load dataset: %v", err)
	}
	if persisted.EmbdID != "rebuilt-384@Builtin" {
		t.Fatalf("embd_id = %q, want the concurrent binding kept", persisted.EmbdID)
	}
}

// vectorlessChunks builds n stored chunks that carry no vector column, as a
// dataset whose pipeline skipped embedding would hold.
func vectorlessChunks(n int) []map[string]interface{} {
	rows := make([]map[string]interface{}, n)
	for i := range rows {
		rows[i] = map[string]interface{}{
			"id":                  fmt.Sprintf("chunk-%d", i),
			"kb_id":               "kb-1",
			"content_with_weight": "x",
		}
	}
	return rows
}

// A scan that never meets a vector must not be read as proof that the dataset
// holds none: approving the switch there strands the chunks the scan did not
// reach.
func TestValidateEmbeddingSwitchRejectsWhenTheScanCannotProveVectorless(t *testing.T) {
	engine := &switchProbeEngine{chunks: vectorlessChunks(vectorScanRows + 100)}
	stubDimensionProbe(t, 1024, nil)

	svc := &DatasetService{docEngine: engine}
	kb := switchTestKB(int64(vectorScanRows + 100))

	code, err := svc.validateEmbeddingSwitch(context.Background(), kb, "big-1024@Builtin")
	if err == nil || code != common.CodeDataError {
		t.Fatalf("validateEmbeddingSwitch = (%d, %v), want the switch rejected", code, err)
	}
	if !strings.Contains(err.Error(), "cannot be proven safe") {
		t.Fatalf("error %q does not explain that the switch is unproven", err)
	}
	if engine.searchHits < 2 {
		t.Fatalf("search hits = %d, want the scan to read past the first page", engine.searchHits)
	}
}

// A dataset with no bound model never wrote a vector, so the check has nothing
// to protect and must not spend a scan on it.
func TestValidateEmbeddingSwitchSkipsDatasetWithoutABoundModel(t *testing.T) {
	engine := &switchProbeEngine{chunks: vectorlessChunks(3)}
	stubDimensionProbe(t, 1024, nil)

	svc := &DatasetService{docEngine: engine}
	kb := switchTestKB(3)
	kb.EmbdID = ""

	code, err := svc.validateEmbeddingSwitch(context.Background(), kb, "big-1024@Builtin")
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("validateEmbeddingSwitch = (%d, %v), want the switch accepted", code, err)
	}
	if engine.searchHits != 0 {
		t.Fatalf("search hits = %d, want no scan for a dataset without a model", engine.searchHits)
	}
}

// The vector may sit beyond the first page: the scan must keep reading instead
// of reporting the dataset as vectorless after one bounded sample.
// stalledPageEngine reports the same total on every page but returns no row
// after the first one, modelling a deletion that lands between the count and
// the page query: the total does not move, the page comes back empty.
type stalledPageEngine struct {
	fakeChatDocEngine
	rows  []map[string]interface{}
	total int64
	calls int
}

func (e *stalledPageEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	e.calls++
	if e.calls > 1 {
		return &types.SearchResult{Total: e.total}, nil
	}
	end := len(e.rows)
	if req.Limit > 0 && req.Limit < end {
		end = req.Limit
	}
	hits := make([]map[string]interface{}, 0, end)
	for _, row := range e.rows[:end] {
		id, _ := row["id"].(string)
		hits = append(hits, map[string]interface{}{"id": id, "chunk_id": id})
	}
	return &types.SearchResult{Chunks: hits, Total: e.total}, nil
}

// A deletion between the count and the page query leaves the reported total
// unchanged while the page returns no row. An empty page before the reported
// total was reached is not the end of the walk: the absence is unproven.
func TestWalkVectorScanPagesRejectsEmptyPageBeforeReportedTotal(t *testing.T) {
	rows := vectorlessChunks(vectorScanPageSize)
	engine := &stalledPageEngine{rows: rows, total: int64(len(rows) + 1)}
	svc := &DatasetService{docEngine: engine}

	err := svc.walkVectorScanPages(context.Background(),
		&types.SearchRequest{IndexNames: []string{"ragflow_t1"}, Limit: vectorScanPageSize},
		func([]map[string]interface{}) error { return nil })
	if !errors.Is(err, errVectorsNotProven) {
		t.Fatalf("walkVectorScanPages() error = %v, want errVectorsNotProven", err)
	}
}

// Without a reported total an empty first page is the only end-of-result
// signal the engine gives, so the walk ends normally.
func TestWalkVectorScanPagesEndsOnEmptyPageWithoutReportedTotal(t *testing.T) {
	engine := &stalledPageEngine{}
	svc := &DatasetService{docEngine: engine}

	err := svc.walkVectorScanPages(context.Background(),
		&types.SearchRequest{IndexNames: []string{"ragflow_t1"}, Limit: vectorScanPageSize},
		func([]map[string]interface{}) error { return nil })
	if err != nil {
		t.Fatalf("walkVectorScanPages() error = %v, want nil", err)
	}
}

func TestValidateEmbeddingSwitchFindsVectorOnALaterPage(t *testing.T) {
	rows := vectorlessChunks(vectorScanPageSize + 5)
	rows = append(rows, map[string]interface{}{
		"id":                  "chunk-with-vector",
		"kb_id":               "kb-1",
		"q_384_vec":           make([]float64, 384),
		"content_with_weight": "hello",
	})
	engine := &switchProbeEngine{chunks: rows}
	stubDimensionProbe(t, 1024, nil)

	svc := &DatasetService{docEngine: engine}
	code, err := svc.validateEmbeddingSwitch(context.Background(), switchTestKB(int64(len(rows))), "big-1024@Builtin")
	if err == nil || code != common.CodeDataError {
		t.Fatalf("validateEmbeddingSwitch = (%d, %v), want the 384-dimension vectors to block the switch", code, err)
	}
	if !strings.Contains(err.Error(), "384-dimensional") {
		t.Fatalf("error %q does not name the stored dimension", err)
	}
}

// A disabled chunk keeps its vector. SwitchChunks re-enables chunks without
// re-embedding them, so a vector that only sits in a disabled row comes back
// into the index in the old space. The proof of absence must cover it.
func TestValidateEmbeddingSwitchCountsVectorOfDisabledChunk(t *testing.T) {
	disabled := chunkWithVector(384)
	disabled["id"] = "chunk-disabled"
	disabled["available_int"] = 0
	rows := append(vectorlessChunks(3), disabled)
	engine := &switchProbeEngine{chunks: rows}
	stubDimensionProbe(t, 1024, nil)

	svc := &DatasetService{docEngine: engine}
	code, err := svc.validateEmbeddingSwitch(context.Background(), switchTestKB(int64(len(rows))), "big-1024@Builtin")
	if err == nil || code != common.CodeDataError {
		t.Fatalf("validateEmbeddingSwitch = (%d, %v), want the disabled chunk's vector to block the switch", code, err)
	}
	if !strings.Contains(err.Error(), "384-dimensional") {
		t.Fatalf("error %q does not name the stored dimension", err)
	}
	if !engine.includeUnavailable {
		t.Fatal("the scan must ask the engine for disabled rows, not only the retrievable ones")
	}
}

// cursorProbeEngine answers the scan through the engine cursor capability, so
// the test can tell a cursor walk from offset paging.
type cursorProbeEngine struct {
	*switchProbeEngine
	pages     [][]map[string]interface{}
	walkCalls int
}

func (e *cursorProbeEngine) Walk(_ context.Context, req *types.SearchRequest, visit func([]map[string]interface{}) error) error {
	e.walkCalls++
	e.includeUnavailable = req.IncludeUnavailable
	for _, page := range e.pages {
		if err := visit(page); err != nil {
			if errors.Is(err, types.ErrStopWalk) {
				return nil
			}
			return err
		}
	}
	return nil
}

// Offset paging cannot prove absence: with no total order, a replica serving a
// later page with a different tie order can return a row the previous page
// already handed back and skip the vector-bearing row behind it. The scan must
// take the engine cursor when one is offered.
func TestValidateEmbeddingSwitchScansThroughTheEngineCursor(t *testing.T) {
	first := vectorlessChunks(3)
	vector := chunkWithVector(384)
	vector["id"] = "chunk-vector"
	second := []map[string]interface{}{vector}
	all := append(append([]map[string]interface{}{}, first...), second...)
	probe := &cursorProbeEngine{
		switchProbeEngine: &switchProbeEngine{chunks: all},
		pages:             [][]map[string]interface{}{first, second},
	}
	stubDimensionProbe(t, 1024, nil)

	svc := &DatasetService{docEngine: probe}
	code, err := svc.validateEmbeddingSwitch(context.Background(), switchTestKB(int64(len(all))), "big-1024@Builtin")
	if err == nil || code != common.CodeDataError {
		t.Fatalf("validateEmbeddingSwitch = (%d, %v), want the 384-dimension vectors to block the switch", code, err)
	}
	if !strings.Contains(err.Error(), "384-dimensional") {
		t.Fatalf("error %q does not name the stored dimension", err)
	}
	if probe.walkCalls != 1 {
		t.Fatalf("walk calls = %d, want 1", probe.walkCalls)
	}
	if probe.searchHits != 0 {
		t.Fatalf("offset searches = %d, want 0 when the engine offers a cursor", probe.searchHits)
	}
	if !probe.includeUnavailable {
		t.Fatal("the walk must ask the engine for disabled rows")
	}
}

// A chunk the scan listed but the engine cannot read back must abort the proof
// instead of counting as vectorless. Infinity answers a failed table query with
// an empty result, so the vector such a chunk may hold would otherwise go
// unseen and be stranded by the switch.
func TestValidateEmbeddingSwitchRejectsUnreadableChunk(t *testing.T) {
	hidden := chunkWithVector(384)
	hidden["id"] = "chunk-unreadable"
	rows := append(vectorlessChunks(3), hidden)
	engine := &switchProbeEngine{
		chunks:     rows,
		unreadable: map[string]bool{"chunk-unreadable": true},
	}
	stubDimensionProbe(t, 1024, nil)

	svc := &DatasetService{docEngine: engine}
	code, err := svc.validateEmbeddingSwitch(context.Background(), switchTestKB(int64(len(rows))), "big-1024@Builtin")
	if err == nil {
		t.Fatal("a chunk the engine cannot return must not prove the dataset vectorless")
	}
	if code != common.CodeServerError {
		t.Fatalf("expected CodeServerError, got %v", code)
	}
	if !strings.Contains(err.Error(), "chunk-unreadable") {
		t.Fatalf("error %q does not name the unreadable chunk", err)
	}
}

// reorderingProbeEngine simulates an offset engine without a total order on
// filter-only requests: every later page is served in a different tie order, so
// an unsorted page 2 can repeat a row from page 1 and skip the vector-bearing
// row behind it. A request sorted by the unique chunk id enumerates one stable
// order across pages.
type reorderingProbeEngine struct {
	*switchProbeEngine
	rows   []map[string]interface{}
	orders []*types.OrderByExpr
}

func (e *reorderingProbeEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	e.orders = append(e.orders, req.OrderBy)
	rows := slices.Clone(e.rows)
	if req.OrderBy != nil && len(req.OrderBy.Fields) > 0 && req.OrderBy.Fields[0].Field == "id" {
		slices.SortFunc(rows, func(a, b map[string]interface{}) int {
			return strings.Compare(a["id"].(string), b["id"].(string))
		})
	} else if req.Offset > 0 {
		slices.Reverse(rows)
	}
	total := len(rows)
	start := min(max(req.Offset, 0), total)
	end := total
	if req.Limit > 0 && start+req.Limit < end {
		end = start + req.Limit
	}
	hits := make([]map[string]interface{}, 0, end-start)
	for _, row := range rows[start:end] {
		id, _ := row["id"].(string)
		hits = append(hits, map[string]interface{}{"id": id, "chunk_id": id})
	}
	return &types.SearchResult{Chunks: hits, Total: int64(total)}, nil
}

// On an offset-only engine the proof of absence needs a total order: without
// one, a later page served in a different tie order repeats an earlier row and
// hides the vector-bearing row behind it. The scan must ask for the unique
// chunk id ascending, and the reordered page must still surface the vector.
func TestValidateEmbeddingSwitchSortsOffsetPagesByUniqueID(t *testing.T) {
	rows := vectorlessChunks(vectorScanPageSize + 2)
	vector := chunkWithVector(384)
	vector["id"] = "chunk-vector"
	rows = append(rows, vector)
	probe := &reorderingProbeEngine{
		switchProbeEngine: &switchProbeEngine{chunks: rows},
		rows:              rows,
	}
	stubDimensionProbe(t, 1024, nil)

	svc := &DatasetService{docEngine: probe}
	code, err := svc.validateEmbeddingSwitch(context.Background(), switchTestKB(int64(len(rows))), "big-1024@Builtin")
	if err == nil || code != common.CodeDataError {
		t.Fatalf("validateEmbeddingSwitch = (%d, %v), want the 384-dimension vectors to block the switch", code, err)
	}
	if !strings.Contains(err.Error(), "384-dimensional") {
		t.Fatalf("error %q does not name the stored dimension", err)
	}
	if len(probe.orders) == 0 || probe.orders[0] == nil || len(probe.orders[0].Fields) == 0 ||
		probe.orders[0].Fields[0].Field != "id" || probe.orders[0].Fields[0].Type != types.SortAsc {
		t.Fatalf("scan order_by = %+v, want the unique chunk id ascending", probe.orders)
	}
}
