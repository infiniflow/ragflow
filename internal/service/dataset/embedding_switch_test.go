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
	"errors"
	"fmt"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service"

	"ragflow/internal/engine/types"
)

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
	code, err := svc.validateEmbeddingSwitch(context.Background(), switchTestKB(5), "big-1024@Builtin")
	if err != nil {
		t.Fatalf("expected the switch to be allowed, got %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected CodeSuccess, got %v", code)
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
