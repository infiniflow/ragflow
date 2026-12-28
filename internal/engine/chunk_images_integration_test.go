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

package engine_test

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/elasticsearch"
	"ragflow/internal/engine/infinity"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/server/config"
	"ragflow/internal/service/chunkversion"
	"ragflow/internal/service/nlp"

	"github.com/google/uuid"
)

func TestPDFImageRefsEngineRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	t.Run("elasticsearch", func(t *testing.T) {
		host := os.Getenv("RAGFLOW_PDF_IMAGE_TEST_ES")
		if host == "" {
			t.Skip("RAGFLOW_PDF_IMAGE_TEST_ES is not set")
		}
		eng, err := elasticsearch.NewEngine(ctx, config.ElasticsearchConfig{
			Hosts: host, Username: common.GetEnv(common.EnvESUsername), Password: common.GetEnv(common.EnvESPassword),
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = eng.Close() })
		testPDFImageRefsEngine(t, ctx, eng)
	})

	t.Run("infinity", func(t *testing.T) {
		uri := os.Getenv("RAGFLOW_INFINITY_URI")
		if uri == "" {
			t.Skip("RAGFLOW_INFINITY_URI is not set")
		}
		eng, err := infinity.NewEngine(ctx, config.InfinityConfig{URI: uri, DBName: "default_db"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = eng.Close() })
		testPDFImageRefsEngine(t, ctx, eng)
	})
}

func testPDFImageRefsEngine(t *testing.T, ctx context.Context, eng engine.DocEngine) {
	t.Helper()
	index := "ragflow_pdfimg_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	const datasetID, docID, chunkID = "pdfimgtest", "doc-1", "0a9187c60d310e18"
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		if err := eng.DropChunkStore(cleanupCtx, index, datasetID); err != nil {
			t.Error(err)
		}
	})
	refs := []entity.ChunkImageRef{
		{ImageID: datasetID + "-figure-1", TextOffset: 8, Caption: "retry", Page: 1},
		{ImageID: datasetID + "-figure-2", TextOffset: 14, Page: 1},
	}
	row := map[string]any{
		"id": chunkID, "doc_id": docID, "docnm_kwd": "fixture.pdf",
		"available_int": 1, "doc_type_kwd": "text",
		"content_with_weight":      "gateway\nretry\nqueue",
		"content_ltks":             "gateway retry queue",
		"content_sm_ltks":          "gateway retry queue",
		common.VectorColumnName(4): []float64{1, 0, 0, 0},
		"extra":                    map[string]any{"producer": "pdf"},
	}
	entity.SetChunkImageRefs(row, refs)
	// CAD can establish a text mapping for extra before the first PDF is indexed.
	if _, err := eng.InsertChunks(ctx, []map[string]any{{
		"id": "0a9187c60d310e17", "doc_id": docID, "available_int": 1,
		"content_with_weight": "standard", "content_ltks": "standard",
		"extra":                    `{"kind":"dimension"}`,
		common.VectorColumnName(4): []float64{0, 1, 0, 0},
	}}, index, datasetID, "English"); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.InsertChunks(ctx, []map[string]any{row}, index, datasetID, "English"); err != nil {
		t.Fatal(err)
	}
	read := func(want []entity.ChunkImageRef) map[string]any {
		t.Helper()
		raw, err := eng.GetChunk(ctx, index, chunkID, []string{datasetID})
		if err != nil {
			t.Fatal(err)
		}
		stored, ok := raw.(map[string]any)
		if !ok || !reflect.DeepEqual(entity.StoredChunkImageRefs(stored), want) {
			t.Fatalf("read refs = %#v, want %#v", raw, want)
		}
		return stored
	}
	stored := read(refs)
	for _, term := range []string{"gateway", "retry", "queue"} {
		result, err := eng.Search(ctx, &types.SearchRequest{
			IndexNames: []string{index}, KbIDs: []string{datasetID},
			Limit:        3,
			SelectFields: []string{"content_with_weight", "doc_id", "kb_id", "extra"},
			MatchExprs: []any{&types.MatchTextExpr{
				Fields: []string{"content_ltks"}, MatchingText: term, TopN: 3,
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if result == nil || len(result.Chunks) == 0 || !reflect.DeepEqual(entity.StoredChunkImageRefs(result.Chunks[0]), refs) {
			t.Fatalf("query %q returned %#v", term, result)
		}
	}

	snapshot := chunkversion.FullSnapshot(stored, chunkversion.SnapshotMeta{EmbeddingID: "fixture"})
	const editedText = "edited\ngateway\nretry\nqueue"
	updated := map[string]any{"content_with_weight": editedText, "extra": stored["extra"]}
	next := append([]entity.ChunkImageRef(nil), refs...)
	for i := range next {
		next[i].TextOffset += 7
	}
	entity.SetChunkImageRefs(updated, next)
	if err := eng.UpdateChunks(ctx, map[string]any{"id": chunkID, "doc_id": docID}, updated, index, datasetID); err != nil {
		t.Fatal(err)
	}
	if got := read(next)["content_with_weight"]; got != editedText {
		t.Fatalf("edited content = %q, want %q", got, editedText)
	}
	restored := chunkversion.SnapshotRow(snapshot)
	restored["id"], restored["doc_id"] = chunkID, docID
	// SnapshotRow intentionally preserves the engine's native extra encoding.
	if _, err := eng.InsertChunks(ctx, []map[string]any{restored}, index, datasetID, "English"); err != nil {
		t.Fatal(err)
	}
	read(refs)
	clearImages := map[string]any{"extra": stored["extra"]}
	entity.SetChunkImageRefs(clearImages, nil)
	if err := eng.UpdateChunks(ctx, map[string]any{"id": chunkID, "doc_id": docID}, clearImages, index, datasetID); err != nil {
		t.Fatal(err)
	}
	read(nil)

	// Check a generated child through the same storage and parent lookup as a search hit.
	const parentID, childID = "0a9187c60d310e19", "0a9187c60d310e20"
	parent := map[string]any{"id": parentID, "doc_id": docID, "content_with_weight": "original", "available_int": 1, "img_id": "pdfimgtest-preview", "doc_type_kwd": "table", common.VectorColumnName(4): []float64{1, 0, 0, 0}}
	entity.SetChunkImageRefs(parent, refs)
	description := map[string]any{"id": childID, "doc_id": docID, "available_int": 1, "mom_id": parentID,
		"content_with_weight": "diagnostic", "content_ltks": "diagnostic", "content_sm_ltks": "diagnostic",
		"extra": map[string]any{"source_image_id": refs[1].ImageID}, common.VectorColumnName(4): []float64{0, 1, 0, 0}}
	if _, err := eng.InsertChunks(ctx, []map[string]any{description, parent}, index, datasetID, "English"); err != nil {
		t.Fatal(err)
	}
	tenant := strings.TrimPrefix(index, "ragflow_")
	old := dao.DB
	dao.DB = metadataParityDB(t, tenant, datasetID)
	defer func() { dao.DB = old }()
	if err := nlp.InitQueryBuilder(""); err != nil {
		t.Fatal(err)
	}
	threshold := 0.0
	result, err := nlp.NewRetrievalService(eng, &dao.DocumentDAO{}).Retrieval(ctx, &nlp.RetrievalRequest{
		Question: "diagnostic", TenantIDs: []string{tenant}, KbIDs: []string{datasetID}, Page: 1, PageSize: 3, SimilarityThreshold: &threshold,
	})
	if err != nil || len(result.Chunks) != 1 || result.Chunks[0]["source_image_id"] != refs[1].ImageID {
		t.Fatalf("search: %v, %v", result, err)
	}
	parents := nlp.RetrievalByChildren(result.Chunks, []string{tenant}, eng, ctx)
	if len(parents) != 1 || parents[0]["chunk_id"] != parentID || parents[0]["image_id"] != "pdfimgtest-preview" || !reflect.DeepEqual(parents[0]["matched_image_descriptions"], []string{"diagnostic"}) {
		t.Fatalf("wrong parent: %v", parents)
	}
	got := entity.DecodeChunkImageRefs(parents[0])
	if len(got) != 2 || got[0].MatchRank != 0 || got[1].MatchRank != 1 {
		t.Fatalf("wrong matched image: %v", got)
	}
	if err := eng.UpdateChunks(ctx, map[string]any{"id": parentID, "doc_id": docID}, map[string]any{"available_int": 0}, index, datasetID); err != nil {
		t.Fatal(err)
	}
	if len(nlp.RetrievalByChildren(result.Chunks, []string{tenant}, eng, ctx)) != 0 {
		t.Fatal("description exposed disabled owner")
	}

}
