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
	"encoding/json"
	"reflect"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/testutil"
	"ragflow/internal/service/chunkversion"
	"ragflow/internal/service/nlp"
)

func TestPDFImageRefsEngineRoundTrip(t *testing.T) {
	const datasetID = "pdfimgtest"
	testutil.RunPDFEngines(t, datasetID, func(t *testing.T, ctx context.Context, eng engine.DocEngine, tenant string) {
		testPDFImageRefsEngine(t, ctx, eng, tenant, datasetID)
	})
}

const imageDocID, imageChunkID = "doc-1", "0a9187c60d310e18"

func testPDFImageRefsEngine(t *testing.T, ctx context.Context, eng engine.DocEngine, tenant, datasetID string) {
	t.Helper()
	index := "ragflow_" + tenant
	refs := []entity.ChunkImageRef{
		{ImageID: datasetID + "-figure-1", TextOffset: 8, Caption: "retry", Page: 1},
		{ImageID: datasetID + "-figure-2", TextOffset: 14, Page: 1},
	}
	row := map[string]any{
		"id": imageChunkID, "doc_id": imageDocID, "docnm_kwd": "fixture.pdf",
		"available_int": 1, "doc_type_kwd": "text",
		"content_with_weight":      "gateway\nretry\nqueue",
		"content_ltks":             "gateway retry queue",
		"content_sm_ltks":          "gateway retry queue",
		common.VectorColumnName(4): []float64{1, 0, 0, 0},
		"extra":                    map[string]any{"producer": "pdf", "handle": uint64(1<<64 - 1)},
	}
	if err := entity.SetChunkImageRefs(row, refs); err != nil {
		t.Fatal(err)
	}
	// A second document must retain independent metadata.
	if _, err := eng.InsertChunks(ctx, []map[string]any{{
		"id": "0a9187c60d310e17", "doc_id": imageDocID, "available_int": 1,
		"content_with_weight": "standard", "content_ltks": "standard",
		"extra":                    map[string]any{"kind": "dimension"},
		common.VectorColumnName(4): []float64{0, 1, 0, 0},
	}}, index, datasetID, "English"); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.InsertChunks(ctx, []map[string]any{row}, index, datasetID, "English"); err != nil {
		t.Fatal(err)
	}
	checkImageRefSearch(t, ctx, eng, index, datasetID, refs)
	checkImageRefEdits(t, ctx, eng, index, datasetID, refs)
	if eng.GetType() == "elasticsearch" || eng.GetType() == "opensearch" {
		checkChunkFieldUpdates(t, ctx, eng, index, datasetID)
	}
	checkImageParent(t, ctx, eng, tenant, datasetID, refs)
}

func checkImageRefSearch(t *testing.T, ctx context.Context, eng engine.DocEngine, index, datasetID string, refs []entity.ChunkImageRef) {
	t.Helper()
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
		if extra, ok := result.Chunks[0]["extra"].(map[string]any); !ok || extra["handle"] != json.Number("18446744073709551615") {
			t.Fatalf("Search extra lost precision: %#v", result.Chunks[0]["extra"])
		}
	}
}

func checkImageRefEdits(t *testing.T, ctx context.Context, eng engine.DocEngine, index, datasetID string, refs []entity.ChunkImageRef) {
	t.Helper()
	read := func(want []entity.ChunkImageRef) map[string]any {
		t.Helper()
		raw, err := eng.GetChunk(ctx, index, imageChunkID, []string{datasetID})
		if err != nil {
			t.Fatal(err)
		}
		stored, ok := raw.(map[string]any)
		if !ok || !reflect.DeepEqual(entity.StoredChunkImageRefs(stored), want) {
			t.Fatalf("read refs = %#v, want %#v", raw, want)
		}
		if extra, ok := stored["extra"].(map[string]any); !ok || extra["handle"] != json.Number("18446744073709551615") {
			t.Fatalf("GetChunk extra lost precision: %#v", stored["extra"])
		}
		return stored
	}
	stored := read(refs)
	snapshot := chunkversion.FullSnapshot(stored, chunkversion.SnapshotMeta{EmbeddingID: "fixture"})
	const editedText = "edited\ngateway\nretry\nqueue"
	updated := map[string]any{"content_with_weight": editedText, "extra": stored["extra"]}
	next := append([]entity.ChunkImageRef(nil), refs...)
	for i := range next {
		next[i].TextOffset += 7
	}
	if err := entity.SetChunkImageRefs(updated, next); err != nil {
		t.Fatal(err)
	}
	if err := eng.UpdateChunks(ctx, map[string]any{"id": imageChunkID, "doc_id": imageDocID}, updated, index, datasetID); err != nil {
		t.Fatal(err)
	}
	if _, ok := updated["extra"].(map[string]any); !ok {
		t.Fatalf("update mutated caller extra into %T", updated["extra"])
	}
	if got := read(next)["content_with_weight"]; got != editedText {
		t.Fatalf("edited content = %q, want %q", got, editedText)
	}
	restored := chunkversion.SnapshotRow(snapshot)
	restored["id"], restored["doc_id"] = imageChunkID, imageDocID
	if _, err := eng.InsertChunks(ctx, []map[string]any{restored}, index, datasetID, "English"); err != nil {
		t.Fatal(err)
	}
	read(refs)
	clearImages := map[string]any{"extra": stored["extra"]}
	if err := entity.SetChunkImageRefs(clearImages, nil); err != nil {
		t.Fatal(err)
	}
	if err := eng.UpdateChunks(ctx, map[string]any{"id": imageChunkID, "doc_id": imageDocID}, clearImages, index, datasetID); err != nil {
		t.Fatal(err)
	}
	read(nil)
}

func checkChunkFieldUpdates(t *testing.T, ctx context.Context, eng engine.DocEngine, index, datasetID string) {
	t.Helper()
	for _, filter := range []map[string]any{{"id": imageChunkID}, {"doc_id": imageDocID}} {
		initial := map[string]any{
			"extra": map[string]any{"stale": 1}, "tag_feas": map[string]int{"obsolete": 1},
			"tag_kwd":  []string{"keep", "old"},
			"metadata": map[string]any{"nested": map[string]any{"keep": "value", "change": "before"}},
		}
		patch := map[string]any{
			"extra": map[string]any{}, "tag_feas": map[string]int{"current": 2},
			"remove":   map[string]any{"tag_kwd": "old"},
			"metadata": map[string]any{"nested": map[string]any{"change": "after"}},
		}
		tags := []any{"keep"}
		if filter["id"] == nil {
			patch["add"] = map[string]any{"tag_kwd": "new"}
			tags = append(tags, "new")
		}
		for _, fields := range []map[string]any{initial, patch} {
			if err := eng.UpdateChunks(ctx, filter, fields, index, datasetID); err != nil {
				t.Fatal(err)
			}
		}
		raw, err := eng.GetChunk(ctx, index, imageChunkID, []string{datasetID})
		if err != nil {
			t.Fatal(err)
		}
		got := raw.(map[string]any)
		want := map[string]any{"nested": map[string]any{"keep": "value", "change": "after"}}
		if !reflect.DeepEqual(got["tag_kwd"], tags) || !reflect.DeepEqual(got["tag_feas"], map[string]any{"current": float64(2)}) {
			t.Fatalf("filter %v: tag_kwd=%v tag_feas=%v", filter, got["tag_kwd"], got["tag_feas"])
		}
		if !reflect.DeepEqual(got["extra"], map[string]any{}) || !reflect.DeepEqual(got["metadata"], want) {
			t.Fatalf("filter %v: extra=%v metadata=%v", filter, got["extra"], got["metadata"])
		}
	}
}

func checkImageParent(t *testing.T, ctx context.Context, eng engine.DocEngine, tenant, datasetID string, refs []entity.ChunkImageRef) {
	t.Helper()
	index := "ragflow_" + tenant
	// Check a generated child through the same storage and parent lookup as a search hit.
	const parentID, childID = "0a9187c60d310e19", "0a9187c60d310e20"
	parent := map[string]any{"id": parentID, "doc_id": imageDocID, "content_with_weight": "original", "available_int": 1, "img_id": "pdfimgtest-preview", "doc_type_kwd": "table", common.VectorColumnName(4): []float64{1, 0, 0, 0}}
	if err := entity.SetChunkImageRefs(parent, refs); err != nil {
		t.Fatal(err)
	}
	description := map[string]any{"id": childID, "doc_id": imageDocID, "available_int": 1, "mom_id": parentID,
		"content_with_weight": "diagnostic", "content_ltks": "diagnostic", "content_sm_ltks": "diagnostic",
		"extra": map[string]any{"source_image_id": refs[1].ImageID}, common.VectorColumnName(4): []float64{0, 1, 0, 0}}
	if _, err := eng.InsertChunks(ctx, []map[string]any{description, parent}, index, datasetID, "English"); err != nil {
		t.Fatal(err)
	}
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
	checkParentMatch(t, parents, parentID)
	if err := eng.UpdateChunks(ctx, map[string]any{"id": parentID, "doc_id": imageDocID}, map[string]any{"available_int": 0}, index, datasetID); err != nil {
		t.Fatal(err)
	}
	if len(nlp.RetrievalByChildren(result.Chunks, []string{tenant}, eng, ctx)) != 0 {
		t.Fatal("description exposed disabled owner")
	}
}

func checkParentMatch(t *testing.T, parents []map[string]any, parentID string) {
	t.Helper()
	if len(parents) != 1 || parents[0]["chunk_id"] != parentID || parents[0]["image_id"] != "pdfimgtest-preview" || !reflect.DeepEqual(parents[0]["matched_image_descriptions"], []string{"diagnostic"}) {
		t.Fatalf("wrong parent: %v", parents)
	}
	got := entity.DecodeChunkImageRefs(parents[0])
	if len(got) != 2 || got[0].MatchRank != 0 || got[1].MatchRank != 1 {
		t.Fatalf("wrong matched image: %v", got)
	}
}
