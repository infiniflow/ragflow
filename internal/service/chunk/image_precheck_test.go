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

package chunk

import (
	"context"
	"errors"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/service"
)

// tinyPNG is a valid base64-encoded 1x1 PNG, used as the happy-path image input.
const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFAAH/q842iQAAAABJRU5ErkJggg=="

// imagePrecheckFixture sets up the DB/doc/service an image precheck needs and
// installs a spy that counts storeChunkImage calls so tests can prove the
// foreground validation performs no storage side effect.
func imagePrecheckFixture(t *testing.T, storeCalls *int) (*ChunkService, context.Context) {
	t.Helper()
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-1", "kb-1")

	engine := &updateChunkTestEngine{existingChunk: map[string]interface{}{
		"doc_id":              "doc-1",
		"content_with_weight": "body",
	}}
	svc := newContentGuardTestService(engine)
	svc.storeChunkImageFunc = func(bucket, chunkID, currentImageID string, imageBinary []byte, mode string) (string, error) {
		if storeCalls != nil {
			(*storeCalls)++
		}
		return "stored-image", nil
	}
	return svc, chunkTestContext(t, "user-1", "tenant-1")
}

// assertCodedError checks the error carries the expected application code — the
// foreground precheck must return a coded error a handler can respond with,
// not a bare error that would be swallowed after the "processing" ack.
func assertCodedError(t *testing.T, err error, code common.ErrorCode, contains string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected a coded error containing %q, got nil", contains)
	}
	var coded interface{ Code() common.ErrorCode }
	if !errors.As(err, &coded) {
		t.Fatalf("error %q is not coded", err.Error())
	}
	if coded.Code() != code {
		t.Fatalf("error code = %d, want %d (error: %q)", coded.Code(), code, err.Error())
	}
	if contains != "" && !strings.Contains(err.Error(), contains) {
		t.Fatalf("error = %q, want contains %q", err.Error(), contains)
	}
}

// TestPrecheckUpdateChunk_InvalidImageMode_SyncError pins R1: a bogus
// image_update_mode must be rejected synchronously by precheck. Today the mode
// is only parsed inside the background write, so the caller gets "processing"
// and the failure is merely logged.
func TestPrecheckUpdateChunk_InvalidImageMode_SyncError(t *testing.T) {
	svc, ctx := imagePrecheckFixture(t, nil)
	req := &service.UpdateChunkRequest{
		DatasetID:       "kb-1",
		DocumentID:      "doc-1",
		ChunkID:         "chunk-1",
		ImageUpdateMode: strPtr("bogus"),
	}
	assertCodedError(t, svc.PrecheckUpdateChunk(ctx, req), common.CodeDataError, "image_update_mode")
}

// TestPrecheckUpdateChunk_InvalidBase64_SyncError pins R2: malformed base64
// must fail precheck with a coded error instead of reaching the background.
func TestPrecheckUpdateChunk_InvalidBase64_SyncError(t *testing.T) {
	svc, ctx := imagePrecheckFixture(t, nil)
	req := &service.UpdateChunkRequest{
		DatasetID:   "kb-1",
		DocumentID:  "doc-1",
		ChunkID:     "chunk-1",
		ImageBase64: strPtr("not base64!!"),
	}
	assertCodedError(t, svc.PrecheckUpdateChunk(ctx, req), common.CodeDataError, "image_base64")
}

// TestPrecheckUpdateChunk_AppendWithoutBase64_SyncError pins R3: the coupled
// pair (mode=append/replace, image_base64) must be validated — omitting the
// base64 half is an error, not something to discover in the background.
func TestPrecheckUpdateChunk_AppendWithoutBase64_SyncError(t *testing.T) {
	svc, ctx := imagePrecheckFixture(t, nil)
	req := &service.UpdateChunkRequest{
		DatasetID:       "kb-1",
		DocumentID:      "doc-1",
		ChunkID:         "chunk-1",
		ImageUpdateMode: strPtr("append"),
	}
	assertCodedError(t, svc.PrecheckUpdateChunk(ctx, req), common.CodeDataError, "image_base64")
}

// TestPrecheckUpdateChunk_ReplaceWithoutBase64_SyncError is the adversarial
// companion for the replace half of the couple.
func TestPrecheckUpdateChunk_ReplaceWithoutBase64_SyncError(t *testing.T) {
	svc, ctx := imagePrecheckFixture(t, nil)
	req := &service.UpdateChunkRequest{
		DatasetID:       "kb-1",
		DocumentID:      "doc-1",
		ChunkID:         "chunk-1",
		ImageUpdateMode: strPtr("replace"),
	}
	assertCodedError(t, svc.PrecheckUpdateChunk(ctx, req), common.CodeDataError, "image_base64")
}

// TestPrecheckUpdateChunk_RemoveWithoutBase64_Passes pins R4: "remove" must NOT
// be rejected for a missing base64. An over-eager implementation that requires
// base64 for every non-nil mode would fail here.
func TestPrecheckUpdateChunk_RemoveWithoutBase64_Passes(t *testing.T) {
	svc, ctx := imagePrecheckFixture(t, nil)
	req := &service.UpdateChunkRequest{
		DatasetID:       "kb-1",
		DocumentID:      "doc-1",
		ChunkID:         "chunk-1",
		ImageUpdateMode: strPtr("remove"),
	}
	if err := svc.PrecheckUpdateChunk(ctx, req); err != nil {
		t.Fatalf("remove mode without base64 must pass precheck, got %v", err)
	}
}

// TestPrecheckUpdateChunk_ValidBase64_NoStoreSideEffect pins R5: valid image
// input passes precheck, and the foreground validation performs NO storage I/O.
func TestPrecheckUpdateChunk_ValidBase64_NoStoreSideEffect(t *testing.T) {
	storeCalls := 0
	svc, ctx := imagePrecheckFixture(t, &storeCalls)
	req := &service.UpdateChunkRequest{
		DatasetID:       "kb-1",
		DocumentID:      "doc-1",
		ChunkID:         "chunk-1",
		ImageUpdateMode: strPtr("append"),
		ImageBase64:     strPtr(tinyPNG),
	}
	if err := svc.PrecheckUpdateChunk(ctx, req); err != nil {
		t.Fatalf("valid image input must pass precheck, got %v", err)
	}
	if storeCalls != 0 {
		t.Fatalf("precheck called storeChunkImage %d times, want 0 (side effects belong in background)", storeCalls)
	}
}

// TestPrecheckAddChunk_InvalidBase64_SyncError pins R2 for the add path: the
// new-chunk precheck must reject malformed base64 synchronously too.
func TestPrecheckAddChunk_InvalidBase64_SyncError(t *testing.T) {
	svc, ctx := imagePrecheckFixture(t, nil)
	req := &service.AddChunkRequest{
		DatasetID:   "kb-1",
		DocumentID:  "doc-1",
		Content:     "body",
		ImageBase64: strPtr("not base64!!"),
	}
	assertCodedError(t, svc.PrecheckAddChunk(ctx, req), common.CodeDataError, "image_base64")
}

// TestPrecheckAddChunk_ValidBase64_NoStoreSideEffect pins the add happy path
// and the no-side-effect guarantee for add as well.
func TestPrecheckAddChunk_ValidBase64_NoStoreSideEffect(t *testing.T) {
	storeCalls := 0
	svc, ctx := imagePrecheckFixture(t, &storeCalls)
	req := &service.AddChunkRequest{
		DatasetID:   "kb-1",
		DocumentID:  "doc-1",
		Content:     "body",
		ImageBase64: strPtr(tinyPNG),
	}
	if err := svc.PrecheckAddChunk(ctx, req); err != nil {
		t.Fatalf("valid image input must pass add precheck, got %v", err)
	}
	if storeCalls != 0 {
		t.Fatalf("add precheck called storeChunkImage %d times, want 0", storeCalls)
	}
}

// TestPrecheckUpdateChunk_EmptyBase64_SyncError is an edge case: a present but
// whitespace-only image_base64 must be rejected, not treated as absent.
func TestPrecheckUpdateChunk_EmptyBase64_SyncError(t *testing.T) {
	svc, ctx := imagePrecheckFixture(t, nil)
	req := &service.UpdateChunkRequest{
		DatasetID:   "kb-1",
		DocumentID:  "doc-1",
		ChunkID:     "chunk-1",
		ImageBase64: strPtr("   "),
	}
	assertCodedError(t, svc.PrecheckUpdateChunk(ctx, req), common.CodeDataError, "image_base64")
}

// TestPrecheckUpdateChunk_NoImageFields_Passes pins the no-op case: when neither
// image field is supplied, precheck must not invent an image requirement.
func TestPrecheckUpdateChunk_NoImageFields_Passes(t *testing.T) {
	svc, ctx := imagePrecheckFixture(t, nil)
	req := &service.UpdateChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		ChunkID:    "chunk-1",
	}
	if err := svc.PrecheckUpdateChunk(ctx, req); err != nil {
		t.Fatalf("no image fields must pass precheck, got %v", err)
	}
}
