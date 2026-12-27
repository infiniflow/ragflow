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

package service

import (
	"reflect"
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

// --- extractDocID ---

func TestExtractDocID_FromID(t *testing.T) {
	chunk := map[string]interface{}{"id": "doc1", "doc_id": "doc2"}
	if got := extractDocID(chunk); got != "doc1" {
		t.Errorf("expected doc1, got %q", got)
	}
}

func TestExtractDocID_FromDocID(t *testing.T) {
	chunk := map[string]interface{}{"doc_id": "doc2"}
	if got := extractDocID(chunk); got != "doc2" {
		t.Errorf("expected doc2, got %q", got)
	}
}

func TestExtractDocID_Empty(t *testing.T) {
	chunk := map[string]interface{}{"title": "no id"}
	if got := extractDocID(chunk); got != "" {
		t.Errorf("expected empty, got %q", got)
	}
}

// --- ConvertSearchResultToDocMeta ---

func TestConvertSearchResultToDocMeta_Empty(t *testing.T) {
	result := ConvertSearchResultToDocMeta(nil)
	if len(result) != 0 {
		t.Errorf("expected empty, got %d", len(result))
	}
}

func TestConvertSearchResultToDocMeta_Single(t *testing.T) {
	chunks := []map[string]interface{}{
		{"id": "doc1", "meta_fields": map[string]interface{}{"author": "Zhang San"}},
	}
	result := ConvertSearchResultToDocMeta(chunks)
	if len(result) != 1 {
		t.Fatalf("expected 1 doc, got %d", len(result))
	}
	if result["doc1"]["author"] != "Zhang San" {
		t.Errorf("expected 'Zhang San', got %v", result["doc1"]["author"])
	}
}

func TestConvertSearchResultToDocMeta_Multiple(t *testing.T) {
	chunks := []map[string]interface{}{
		{"id": "doc1", "meta_fields": map[string]interface{}{"author": "Zhang San"}},
		{"id": "doc2", "meta_fields": map[string]interface{}{"author": "Li Si"}},
	}
	result := ConvertSearchResultToDocMeta(chunks)
	if len(result) != 2 {
		t.Fatalf("expected 2 docs, got %d", len(result))
	}
}

func TestConvertSearchResultToDocMeta_SkipEmptyDocID(t *testing.T) {
	chunks := []map[string]interface{}{
		{"meta_fields": map[string]interface{}{"author": "Zhang San"}},
	}
	result := ConvertSearchResultToDocMeta(chunks)
	if len(result) != 0 {
		t.Errorf("expected empty for missing doc_id, got %d", len(result))
	}
}

func TestConvertSearchResultToDocMeta_SkipEmptyMeta(t *testing.T) {
	chunks := []map[string]interface{}{
		{"id": "doc1"},
	}
	result := ConvertSearchResultToDocMeta(chunks)
	if len(result) != 0 {
		t.Errorf("expected empty for missing meta_fields, got %d", len(result))
	}
}

func TestConvertSearchResultToDocMeta_LastWins(t *testing.T) {
	chunks := []map[string]interface{}{
		{"id": "doc1", "meta_fields": map[string]interface{}{"author": "Zhang San"}},
		{"id": "doc1", "meta_fields": map[string]interface{}{"author": "Li Si"}},
	}
	result := ConvertSearchResultToDocMeta(chunks)
	if result["doc1"]["author"] != "Li Si" {
		t.Errorf("expected last value 'Li Si', got %v", result["doc1"]["author"])
	}
}

// --- CollectDocIDsByKB ---

func TestCollectDocIDsByKB_Empty(t *testing.T) {
	result := CollectDocIDsByKB(nil)
	if len(result) != 0 {
		t.Errorf("expected empty, got %v", result)
	}
}

func TestCollectDocIDsByKB_Single(t *testing.T) {
	chunks := []map[string]interface{}{
		{"doc_id": "doc1", "kb_id": "kb1"},
	}
	result := CollectDocIDsByKB(chunks)
	if len(result) != 1 || len(result["kb1"]) != 1 || result["kb1"][0] != "doc1" {
		t.Errorf("unexpected: %v", result)
	}
}

func TestCollectDocIDsByKB_Dedup(t *testing.T) {
	chunks := []map[string]interface{}{
		{"doc_id": "doc1", "kb_id": "kb1"},
		{"doc_id": "doc1", "kb_id": "kb1"},
		{"doc_id": "doc1", "kb_id": "kb1"},
	}
	result := CollectDocIDsByKB(chunks)
	if len(result["kb1"]) != 1 {
		t.Errorf("expected 1 doc after dedup, got %v", result["kb1"])
	}
}

func TestCollectDocIDsByKB_MultipleKBs(t *testing.T) {
	chunks := []map[string]interface{}{
		{"doc_id": "doc1", "kb_id": "kb1"},
		{"doc_id": "doc2", "kb_id": "kb2"},
	}
	result := CollectDocIDsByKB(chunks)
	if len(result) != 2 {
		t.Errorf("expected 2 KBs, got %d", len(result))
	}
	if len(result["kb1"]) != 1 || result["kb1"][0] != "doc1" {
		t.Errorf("unexpected kb1: %v", result["kb1"])
	}
	if len(result["kb2"]) != 1 || result["kb2"][0] != "doc2" {
		t.Errorf("unexpected kb2: %v", result["kb2"])
	}
}

func TestCollectDocIDsByKB_UsesIDField(t *testing.T) {
	chunks := []map[string]interface{}{
		{"id": "doc1", "kb_id": "kb1"},
	}
	result := CollectDocIDsByKB(chunks)
	if len(result["kb1"]) != 1 || result["kb1"][0] != "doc1" {
		t.Errorf("expected doc1 from id field, got %v", result["kb1"])
	}
}

func TestCollectDocIDsByKB_PrefersIDOverDocID(t *testing.T) {
	chunks := []map[string]interface{}{
		{"id": "doc-from-id", "doc_id": "doc-from-doc-id", "kb_id": "kb1"},
	}
	result := CollectDocIDsByKB(chunks)
	if result["kb1"][0] != "doc-from-id" {
		t.Errorf("expected doc-from-id (id takes precedence), got %v", result["kb1"])
	}
}

func TestCollectDocIDsByKB_SkipEmpty(t *testing.T) {
	chunks := []map[string]interface{}{
		{"doc_id": "", "kb_id": "kb1"},
		{"doc_id": "doc1", "kb_id": ""},
		{},
	}
	result := CollectDocIDsByKB(chunks)
	if len(result) != 0 {
		t.Errorf("expected empty, got %v", result)
	}
}

// --- AttachDocMetaToChunks ---

func TestAttachDocMetaToChunks_NoMatch(t *testing.T) {
	chunks := []map[string]interface{}{{"doc_id": "doc1"}}
	metaByDoc := DocMetaMap{"doc2": {"author": "Zhang San"}}
	AttachDocMetaToChunks(chunks, metaByDoc, nil)
	if _, ok := chunks[0]["document_metadata"]; ok {
		t.Error("should not attach metadata for no match")
	}
}

func TestAttachDocMetaToChunks_Match(t *testing.T) {
	chunks := []map[string]interface{}{{"doc_id": "doc1"}}
	metaByDoc := DocMetaMap{"doc1": {"author": "Zhang San", "date": "2024-01-01"}}
	AttachDocMetaToChunks(chunks, metaByDoc, nil)
	meta, ok := chunks[0]["document_metadata"].(map[string]interface{})
	if !ok {
		t.Fatal("expected document_metadata")
	}
	if meta["author"] != "Zhang San" {
		t.Errorf("expected 'Zhang San', got %v", meta["author"])
	}
	if meta["date"] != "2024-01-01" {
		t.Errorf("expected '2024-01-01', got %v", meta["date"])
	}
}

func TestAttachDocMetaToChunks_FilterFields(t *testing.T) {
	chunks := []map[string]interface{}{{"doc_id": "doc1"}}
	metaByDoc := DocMetaMap{"doc1": {"author": "Zhang San", "date": "2024-01-01", "category": "A"}}
	AttachDocMetaToChunks(chunks, metaByDoc, []string{"author", "date"})
	meta, ok := chunks[0]["document_metadata"].(map[string]interface{})
	if !ok {
		t.Fatal("expected document_metadata")
	}
	if len(meta) != 2 {
		t.Errorf("expected 2 fields, got %d: %v", len(meta), meta)
	}
	if _, ok := meta["category"]; ok {
		t.Error("category should be filtered out")
	}
}

func TestAttachDocMetaToChunks_UsesIDField(t *testing.T) {
	chunks := []map[string]interface{}{{"id": "doc1"}}
	metaByDoc := DocMetaMap{"doc1": {"author": "Zhang San"}}
	AttachDocMetaToChunks(chunks, metaByDoc, nil)
	meta, ok := chunks[0]["document_metadata"].(map[string]interface{})
	if !ok {
		t.Fatal("expected document_metadata when chunk uses id field")
	}
	if meta["author"] != "Zhang San" {
		t.Errorf("expected 'Zhang San', got %v", meta["author"])
	}
}

func TestAttachDocMetaToChunks_EmptyMeta(t *testing.T) {
	chunks := []map[string]interface{}{{"doc_id": "doc1"}}
	AttachDocMetaToChunks(chunks, nil, nil)
	if _, ok := chunks[0]["document_metadata"]; ok {
		t.Error("should not attach when metaByDoc is empty")
	}
}

// --- EnrichChunksWithDocMetadata (integration) ---

func TestEnrichChunksWithDocMetadata_NoChunks(t *testing.T) {
	ctx := t.Context()
	svc := NewMetadataService()
	svc.EnrichChunksWithDocMetadata(ctx, nil, "tenant-1", nil)
	// Should not panic
}

func TestEnrichChunksWithDocMetadata_EmptyChunks(t *testing.T) {
	ctx := t.Context()
	svc := NewMetadataService()
	svc.EnrichChunksWithDocMetadata(ctx, []map[string]interface{}{}, "tenant-1", nil)
	// Should not panic
}

// A chat can use its own datasets next to datasets shared by another tenant.
// Each tenant has its own metadata index, so both must be read. A chunk that
// names a dataset outside the chat must not reach that dataset's metadata.
func TestChatMetadataReadsEachDatasetFromItsOwner(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-own", "tenant-a", 0, 0, 0)
	insertTestKB(t, "kb-shared", "tenant-b", 0, 0, 0)
	insertTestKB(t, "kb-outside", "tenant-c", 0, 0, 0)
	kbs := []*entity.Knowledgebase{{ID: "kb-own", TenantID: "tenant-a"}, {ID: "kb-shared", TenantID: "tenant-b"}}
	chat := &entity.Chat{TenantID: "tenant-a", KBIDs: entity.JSONSlice{"kb-own", "kb-shared"}}
	want := map[string]interface{}{"author": "Alice"}

	newPipeline := func() (*ChatPipelineService, *tenantMetadataEngine) {
		eng := &tenantMetadataEngine{}
		return &ChatPipelineService{MetadataSvc: NewMetadataServiceForTest(nil, eng), kbDAO: dao.NewKnowledgebaseDAO()}, eng
	}
	checkRequests := func(t *testing.T, eng *tenantMetadataEngine) {
		t.Helper()
		got := map[string]interface{}{}
		for _, req := range eng.requests {
			got[req.TenantID] = req.Filter["kb_id"]
		}
		wantRequests := map[string]interface{}{"tenant-a": []string{"kb-own"}, "tenant-b": []string{"kb-shared"}}
		if len(eng.requests) != 2 || !reflect.DeepEqual(got, wantRequests) {
			t.Errorf("metadata requests = %v, want one per owner: %v", got, wantRequests)
		}
	}

	t.Run("chat", func(t *testing.T) {
		pipeline, eng := newPipeline()
		chunks := []map[string]interface{}{
			{"chunk_id": "c1", "doc_id": "doc-tenant-a", "kb_id": "kb-own"},
			{"chunk_id": "c2", "doc_id": "doc-tenant-b", "kb_id": "kb-shared"},
			{"chunk_id": "c3", "doc_id": "doc-tenant-c", "kb_id": "kb-outside"},
			{"chunk_id": "web", "doc_id": "web"},
		}
		pipeline.enrichChunksWithMetadata(t.Context(), map[string]interface{}{"chunks": chunks}, kbs, nil)
		for _, chunk := range chunks[:2] {
			if !reflect.DeepEqual(chunk["document_metadata"], want) {
				t.Errorf("%v document_metadata = %v, want %v", chunk["kb_id"], chunk["document_metadata"], want)
			}
		}
		for _, chunk := range chunks[2:] {
			if got, ok := chunk["document_metadata"]; ok {
				t.Errorf("chunk %v got document_metadata %v, want none", chunk["chunk_id"], got)
			}
		}
		checkRequests(t, eng)
	})

	t.Run("OpenAI-compatible chat", func(t *testing.T) {
		pipeline, eng := newPipeline()
		chunks := []FormattedChunk{
			{DocumentID: "doc-tenant-a", DatasetID: "kb-own"},
			{DocumentID: "doc-tenant-b", DatasetID: "kb-shared"},
			{DocumentID: "doc-tenant-c", DatasetID: "kb-outside"},
		}
		(&OpenAIChatService{pipeline: pipeline}).enrichChunksWithDocumentMetadata(t.Context(), chunks, chat, true, nil)
		for _, chunk := range chunks[:2] {
			if !reflect.DeepEqual(chunk.DocumentMetadata, want) {
				t.Errorf("%s document_metadata = %v, want %v", chunk.DatasetID, chunk.DocumentMetadata, want)
			}
		}
		if got := chunks[2].DocumentMetadata; got != nil {
			t.Errorf("kb-outside document_metadata = %v, want none", got)
		}
		checkRequests(t, eng)
	})

	t.Run("OpenAI-compatible chat, owner lookup fails", func(t *testing.T) {
		if err := dao.DB.Migrator().DropTable(&entity.Knowledgebase{}); err != nil {
			t.Fatal(err)
		}
		pipeline, eng := newPipeline()
		chunks := []FormattedChunk{
			{DocumentID: "doc-tenant-a", DatasetID: "kb-own"},
			{DocumentID: "doc-tenant-b", DatasetID: "kb-shared"},
		}
		(&OpenAIChatService{pipeline: pipeline}).enrichChunksWithDocumentMetadata(t.Context(), chunks, chat, true, nil)
		if !reflect.DeepEqual(chunks[0].DocumentMetadata, want) {
			t.Errorf("kb-own document_metadata = %v, want %v", chunks[0].DocumentMetadata, want)
		}
		if got := chunks[1].DocumentMetadata; got != nil {
			t.Errorf("kb-shared document_metadata = %v, want none", got)
		}
		for _, req := range eng.requests {
			if req.TenantID != "tenant-a" {
				t.Errorf("read the metadata index of %s without knowing the owner", req.TenantID)
			}
		}
	})
}
