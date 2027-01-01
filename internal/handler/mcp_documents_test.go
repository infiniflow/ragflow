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

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/mcp"
	"ragflow/internal/permission"
	"ragflow/internal/service"
)

type recordingMCPDocumentService struct {
	listCalls int
	lastOpts  dao.DocumentListOptions
	lastPage  int
	lastSize  int

	metaCalls  int
	metaKbID   string
	metaDocIDs []string

	items    []*entity.DocumentListItem
	total    int64
	metadata map[string]map[string]interface{}
	listErr  error
	metaErr  error
}

func (f *recordingMCPDocumentService) ListDocumentsByDatasetIDWithOptions(_ context.Context, opts dao.DocumentListOptions, page, pageSize int) ([]*entity.DocumentListItem, int64, error) {
	f.listCalls++
	f.lastOpts = opts
	f.lastPage = page
	f.lastSize = pageSize
	return f.items, f.total, f.listErr
}

func (f *recordingMCPDocumentService) GetDocumentMetadataByIDs(_ context.Context, kbID string, docIDs []string) (map[string]map[string]interface{}, error) {
	f.metaCalls++
	f.metaKbID = kbID
	f.metaDocIDs = append([]string(nil), docIDs...)
	return f.metadata, f.metaErr
}

type recordingMCPChunkService struct {
	calls   int
	lastReq *service.ListChunksRequest
	userID  string
	resp    *service.ListChunksResponse
	err     error
}

func (f *recordingMCPChunkService) List(ctx context.Context, req *service.ListChunksRequest) (*service.ListChunksResponse, error) {
	f.calls++
	f.lastReq = req
	f.userID = permission.UserIDFromContext(ctx)
	return f.resp, f.err
}

func TestMCPListDocumentsAuthAndValidation(t *testing.T) {
	docs := &recordingMCPDocumentService{}
	scopeCalls := 0
	scopeFn := func(context.Context, string) (permission.QueryScope, error) {
		scopeCalls++
		return permission.QueryScope{}, nil
	}

	if _, err := mcpListDocuments(t.Context(), docs, scopeFn, mcp.ListDocumentsRequest{DatasetID: "ds-1"}); !errors.Is(err, permission.ErrUnauthenticated) {
		t.Fatalf("unauthenticated err = %v, want ErrUnauthenticated", err)
	}

	ctx := permission.WithIdentity(t.Context(), "user-1", "tenant-1")
	for _, req := range []mcp.ListDocumentsRequest{
		{DatasetID: ""},
		{DatasetID: "   "},
		{DatasetID: "ds-1", Page: -1}, {DatasetID: "ds-1", Page: math.MaxInt},
		{DatasetID: "ds-1", PageSize: -1},
		{DatasetID: "ds-1", PageSize: 101},
	} {
		if _, err := mcpListDocuments(ctx, docs, scopeFn, req); err == nil {
			t.Fatalf("expected validation error for %+v", req)
		}
	}
	if scopeCalls != 0 || docs.listCalls != 0 || docs.metaCalls != 0 {
		t.Fatalf("invalid requests reached downstream: scope=%d list=%d meta=%d", scopeCalls, docs.listCalls, docs.metaCalls)
	}

	denied := errors.New("forbidden")
	_, err := mcpListDocuments(ctx, docs, func(context.Context, string) (permission.QueryScope, error) {
		return permission.QueryScope{}, denied
	}, mcp.ListDocumentsRequest{DatasetID: "ds-secret"})
	if !errors.Is(err, denied) {
		t.Fatalf("permission err = %v, want %v", err, denied)
	}
	if docs.listCalls != 0 || docs.metaCalls != 0 {
		t.Fatalf("unauthorized request reached document service: list=%d meta=%d", docs.listCalls, docs.metaCalls)
	}
}

func TestMCPListDocumentsBatchMetadataAndProjection(t *testing.T) {
	doc := batchTestDoc("ds-1", "doc-1", "contract.pdf")
	status := "COMPLETED"
	doc.IngestionStatus = &status
	docs := &recordingMCPDocumentService{
		items: []*entity.DocumentListItem{doc, batchTestDoc("ds-1", "doc-2", "appendix.docx")},
		total: 35, metadata: map[string]map[string]any{"doc-1": {"department": "legal"}},
	}
	var checkedDataset string
	scopeFn := func(_ context.Context, datasetID string) (permission.QueryScope, error) {
		checkedDataset = datasetID
		return permission.QueryScope{}, nil
	}

	ctx := permission.WithIdentity(t.Context(), "user-1", "tenant-1")
	out, err := mcpListDocuments(ctx, docs, scopeFn, mcp.ListDocumentsRequest{
		DatasetID: " ds-1 ",
		Keywords:  " contract ",
		Name:      " contract.pdf ",
		Page:      2,
		PageSize:  15,
	})
	if err != nil {
		t.Fatalf("mcpListDocuments failed: %v", err)
	}
	if checkedDataset != "ds-1" {
		t.Fatalf("checked dataset = %q, want ds-1", checkedDataset)
	}
	if docs.listCalls != 1 || docs.lastPage != 2 || docs.lastSize != 15 {
		t.Fatalf("list calls=%d page=%d size=%d", docs.listCalls, docs.lastPage, docs.lastSize)
	}
	if docs.lastOpts.KbID != "ds-1" || docs.lastOpts.Keywords != "contract" || docs.lastOpts.Name != " contract.pdf " || docs.lastOpts.OrderBy != "create_time" || !docs.lastOpts.Desc {
		t.Fatalf("unexpected list options: %+v", docs.lastOpts)
	}
	if docs.lastOpts.AccessScope == nil {
		t.Fatal("AccessScope should be attached to DocumentListOptions")
	}
	if docs.metaCalls != 1 || docs.metaKbID != "ds-1" || !reflect.DeepEqual(docs.metaDocIDs, []string{"doc-1", "doc-2"}) {
		t.Fatalf("expected one batched metadata call, got calls=%d kb=%q ids=%v", docs.metaCalls, docs.metaKbID, docs.metaDocIDs)
	}
	if out.DatasetID != "ds-1" || len(out.Documents) != 2 {
		t.Fatalf("unexpected output: %+v", out)
	}
	first := out.Documents[0]
	if first["id"] != "doc-1" || first["name"] != "contract.pdf" || first["chunk_count"] != int64(3) || first["ingestion_status"] != "COMPLETED" {
		t.Fatalf("unexpected first document: %+v", first)
	}
	if !reflect.DeepEqual(first["meta_fields"], map[string]any{"department": "legal"}) {
		t.Fatalf("first meta_fields = %#v", first["meta_fields"])
	}
	if len(first) != 14 {
		t.Fatalf("unexpected document fields: %v", first)
	}
	second := out.Documents[1]
	if !reflect.DeepEqual(second["meta_fields"], map[string]any{}) {
		t.Fatalf("missing metadata should stay empty map, got %#v", second["meta_fields"])
	}
	wantPagination := map[string]any{"page": 2, "page_size": 15, "total_documents": int64(35), "total_pages": int64(3)}
	if !reflect.DeepEqual(out.Pagination, wantPagination) {
		t.Fatalf("pagination = %#v, want %#v", out.Pagination, wantPagination)
	}
}

func TestMCPListDocumentsEmptyAndMetadataDegradation(t *testing.T) {
	ctx := permission.WithIdentity(t.Context(), "user-1", "")
	allowAll := func(context.Context, string) (permission.QueryScope, error) {
		return permission.QueryScope{}, nil
	}

	emptyDocs := &recordingMCPDocumentService{}
	out, err := mcpListDocuments(ctx, emptyDocs, allowAll, mcp.ListDocumentsRequest{DatasetID: "ds-1"})
	if err != nil {
		t.Fatalf("empty list failed: %v", err)
	}
	if emptyDocs.metaCalls != 0 {
		t.Fatalf("empty page should skip metadata lookup, got %d", emptyDocs.metaCalls)
	}
	encoded, err := json.Marshal(out)
	if err != nil || !strings.Contains(string(encoded), `"documents":[]`) {
		t.Fatalf("empty documents did not marshal as []: %s err=%v", encoded, err)
	}

	name := "readme.md"
	degradedDocs := &recordingMCPDocumentService{
		items:   []*entity.DocumentListItem{{ID: "doc-1", KbID: "ds-1", Name: &name}},
		total:   1,
		metaErr: errors.New("metadata backend unavailable"),
	}
	out, err = mcpListDocuments(ctx, degradedDocs, allowAll, mcp.ListDocumentsRequest{DatasetID: "ds-1"})
	if err != nil {
		t.Fatalf("metadata error should degrade gracefully, got: %v", err)
	}
	if !reflect.DeepEqual(out.Documents[0]["meta_fields"], map[string]any{}) {
		t.Fatalf("degraded meta_fields = %#v, want {}", out.Documents[0]["meta_fields"])
	}
}

func TestMCPListDocumentChunksForwardingAndProjection(t *testing.T) {
	rawChunk := map[string]any{
		"id": "c-1", "content": "Paragraph one.", "available": true, "image_id": "img-1",
		"positions": [][]int{{1, 0, 100, 0, 50}}, "important_keywords": []string{"alpha"},
		"questions": []string{}, "entities_kwd": []any{},
	}
	chunksSvc := &recordingMCPChunkService{resp: &service.ListChunksResponse{
		Doc:    map[string]any{"name": "spec.pdf", "chunk_count": int64(25), "token_count": int64(6000), "thumbnail": "private", "parser_config": map[string]any{}},
		Chunks: []map[string]any{rawChunk, {"id": "c-2", "content": "Two", "available": true}}, Total: 25,
	}}
	if _, err := mcpListDocumentChunks(t.Context(), chunksSvc, mcp.ListDocumentChunksRequest{DatasetID: "ds-1", DocumentID: "doc-1"}); !errors.Is(err, permission.ErrUnauthenticated) {
		t.Fatalf("unauthenticated err = %v, want ErrUnauthenticated", err)
	}

	ctx := permission.WithIdentity(t.Context(), "alice", "tenant-1")
	for _, req := range []mcp.ListDocumentChunksRequest{
		{DatasetID: "", DocumentID: "doc-1"},
		{DatasetID: "ds-1", DocumentID: ""},
		{DatasetID: "ds-1", DocumentID: "doc-1", Page: -1},
		{DatasetID: "ds-1", DocumentID: "doc-1", PageSize: 101},
		{DatasetID: "ds-1", DocumentID: "doc-1", MaxChars: 511},
		{DatasetID: "ds-1", DocumentID: "doc-1", MaxChars: 100001},
	} {
		if _, err := mcpListDocumentChunks(ctx, chunksSvc, req); err == nil {
			t.Fatalf("expected validation error for %+v", req)
		}
	}
	if chunksSvc.calls != 0 {
		t.Fatalf("invalid input reached chunk service: %d calls", chunksSvc.calls)
	}

	out, err := mcpListDocumentChunks(ctx, chunksSvc, mcp.ListDocumentChunksRequest{
		DatasetID:  " ds-1 ",
		DocumentID: " doc-1 ",
	})
	if err != nil {
		t.Fatalf("mcpListDocumentChunks failed: %v", err)
	}
	if chunksSvc.calls != 1 || chunksSvc.userID != "alice" {
		t.Fatalf("calls=%d user=%q", chunksSvc.calls, chunksSvc.userID)
	}
	if chunksSvc.lastReq.DatasetID != "ds-1" || chunksSvc.lastReq.DocID != "doc-1" || *chunksSvc.lastReq.Page != 1 || *chunksSvc.lastReq.Size != 20 {
		t.Fatalf("unexpected chunk list req: %+v", chunksSvc.lastReq)
	}
	if chunksSvc.lastReq.AvailableInt == nil || *chunksSvc.lastReq.AvailableInt != 1 {
		t.Fatalf("expected default AvailableInt=1, got %v", chunksSvc.lastReq.AvailableInt)
	}
	if out.Document["name"] != "spec.pdf" || out.Document["chunk_count"] != int64(25) || out.Document["token_count"] != int64(6000) {
		t.Fatalf("unexpected document summary: %+v", out.Document)
	}
	if len(out.Document) != 5 || len(out.Chunks) != 2 || out.Chunks[1]["id"] != "c-2" {
		t.Fatalf("unexpected projection or order: %+v", out)
	}
	want := map[string]any{"id": "c-1", "content": "Paragraph one.", "available": true, "image_id": "img-1", "positions": rawChunk["positions"], "important_keywords": []string{"alpha"}}
	if !reflect.DeepEqual(out.Chunks[0], want) || len(rawChunk) != 8 {
		t.Fatalf("chunk projection: %v, source: %v", out.Chunks[0], rawChunk)
	}
	wantPagination := map[string]any{"page": 1, "page_size": 20, "total_chunks": int64(25), "total_pages": int64(2)}
	if !reflect.DeepEqual(out.Pagination, wantPagination) {
		t.Fatalf("pagination = %#v, want %#v", out.Pagination, wantPagination)
	}

	// IncludeDisabled=true must leave AvailableInt nil so disabled chunks are returned.
	_, err = mcpListDocumentChunks(ctx, chunksSvc, mcp.ListDocumentChunksRequest{
		DatasetID:       "ds-1",
		DocumentID:      "doc-1",
		Keywords:        " payment ",
		IncludeDisabled: true,
		Page:            2,
		PageSize:        50,
	})
	if err != nil {
		t.Fatalf("include_disabled call failed: %v", err)
	}
	if chunksSvc.lastReq.AvailableInt != nil || chunksSvc.lastReq.Keywords != "payment" || *chunksSvc.lastReq.Page != 2 || *chunksSvc.lastReq.Size != 50 {
		t.Fatalf("unexpected include_disabled req: %+v", chunksSvc.lastReq)
	}
}

func TestMCPDocumentChunksStatusAndAccess(t *testing.T) {
	ctx := permission.WithIdentity(t.Context(), "alice", "tenant")
	req := mcp.ListDocumentChunksRequest{DatasetID: "ds", DocumentID: "doc"}
	svc := &recordingMCPChunkService{err: errors.New("document not found")}
	if _, err := mcpListDocumentChunks(ctx, svc, req); !errors.Is(err, svc.err) {
		t.Fatalf("access error: %v", err)
	}
	svc.err = nil
	svc.resp = &service.ListChunksResponse{Doc: map[string]any{"chunk_count": int64(0)}}
	for _, status := range []string{"UNSTART", "RUNNING", "FAILED", "STOPPED"} {
		svc.resp.Doc["ingestion_status"] = status
		if _, err := mcpListDocumentChunks(ctx, svc, req); err == nil || !strings.Contains(err.Error(), status) {
			t.Errorf("status %s: expected parse status error, got %v", status, err)
		}
	}
	svc.resp.Doc["chunk_count"] = int64(3)
	if _, err := mcpListDocumentChunks(ctx, svc, req); err != nil {
		t.Fatalf("filtered page with existing chunks: %v", err)
	}
	svc.resp.Doc["chunk_count"] = int64(0)
	svc.resp.Doc["ingestion_status"] = "COMPLETED"
	out, err := mcpListDocumentChunks(ctx, svc, req)
	if err != nil || out.Chunks == nil || len(out.Chunks) != 0 {
		t.Fatalf("completed empty document: %+v %v", out, err)
	}
}

func TestMCPListDocumentChunksBudget(t *testing.T) {
	const special = "合同条款😀\n\"\\<&>"
	text := strings.Repeat(special, 120)
	build := func(contents ...string) *mcp.DocumentChunksOutput {
		raw := make([]map[string]any, len(contents))
		for i, c := range contents {
			raw[i] = map[string]any{"id": string(rune('a' + i)), "content": c, "available": true}
		}
		return mcpDocumentChunksResult("ds-1", "doc-1", 1, 20, &service.ListChunksResponse{
			Doc:    map[string]any{"name": "contract.pdf", "chunk_count": int64(25)},
			Chunks: raw,
			Total:  25,
		})
	}
	measure := func(out *mcp.DocumentChunksOutput) int {
		b, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		return utf8.RuneCount(b)
	}
	apply := func(out *mcp.DocumentChunksOutput, limit int) {
		t.Helper()
		if err := limitDocumentChunks(out, limit); err != nil {
			t.Fatal(err)
		}
		if n := measure(out); n > limit {
			t.Fatalf("got %d runes for limit %d", n, limit)
		}
	}

	empty := build()
	apply(empty, 512)
	if empty.Chunks == nil || empty.Pagination["truncated"] != false || empty.Pagination["returned_count"] != 0 {
		t.Fatalf("unexpected empty budget result: %+v", empty)
	}

	whole := build(text)
	apply(whole, 100000)
	exact := measure(whole)
	for _, delta := range []int{0, -1, -2, -9, -37} {
		out := build(text)
		apply(out, exact+delta)
		got := out.Chunks[0]["content"].(string)
		if !utf8.ValidString(got) || !strings.HasPrefix(text, got) || (got == text) != (delta == 0) || out.Pagination["truncated"] != (delta < 0) {
			t.Fatalf("boundary %d: valid=%v prefix=%v truncated=%v", delta, utf8.ValidString(got), strings.HasPrefix(text, got), out.Pagination["truncated"])
		}
	}

	// Empty-content (image-only) leading chunk followed by text chunks preserves order.
	mixed := build("", text, text)
	apply(mixed, exact+150)
	if len(mixed.Chunks) < 2 || mixed.Chunks[0]["content"] != "" || mixed.Pagination["truncated"] != true {
		t.Fatalf("unexpected mixed budget result: count=%d pagination=%+v", len(mixed.Chunks), mixed.Pagination)
	}

	omitted := build("first", "", "last")
	omitted.Chunks[1]["image_id"] = strings.Repeat("x", 1024)
	apply(omitted, 512)
	if len(omitted.Chunks) != 1 || omitted.Pagination["omitted_chunks"] != 2 || omitted.Chunks[0]["content"] != "first" {
		t.Fatalf("skipped oversized chunk: %+v", omitted)
	}
	// Header larger than budget must fail instead of returning an empty misleading page.
	oversized := build("short")
	oversized.Document["name"] = strings.Repeat("x", 1024)
	if err := limitDocumentChunks(oversized, 512); err == nil {
		t.Fatal("expected error when document header exceeds max_chars")
	}
}
