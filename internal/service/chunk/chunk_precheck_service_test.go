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
	"errors"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/service"
)

// TestPrecheckUpdateChunkGrandfathersStoredExternalImage pins the grandfather
// rule at the synchronous boundary: editing a chunk whose stored body already
// carries an external image may reuse that source. Passing an empty "previous"
// content here (as an early version did) rejected such edits with code 102
// before the background write ever ran, even though UpdateChunk itself allows
// them. The precheck and the write must apply the same rule.
func TestPrecheckUpdateChunkGrandfathersStoredExternalImage(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-1", "kb-1")

	stored := "text ![old](http://legacy.example.com/x.png)"
	engine := &updateChunkTestEngine{existingChunk: map[string]interface{}{
		"doc_id":              "doc-1",
		"content_with_weight": stored,
	}}
	svc := newContentGuardTestService(engine)

	edited := "edited " + stored
	if err := svc.PrecheckUpdateChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.UpdateChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		ChunkID:    "chunk-1",
		Content:    &edited,
	}); err != nil {
		t.Fatalf("reusing the stored image source must pass precheck, got %v", err)
	}
}

// TestPrecheckUpdateChunkRejectsNewExternalImage is the companion: a source
// the stored chunk does NOT already hold must still be rejected synchronously.
func TestPrecheckUpdateChunkRejectsNewExternalImage(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-1", "kb-1")

	engine := &updateChunkTestEngine{existingChunk: map[string]interface{}{
		"doc_id":              "doc-1",
		"content_with_weight": "plain body",
	}}
	svc := newContentGuardTestService(engine)

	edited := "body ![new](https://cdn.example.com/y.png)"
	err := svc.PrecheckUpdateChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.UpdateChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		ChunkID:    "chunk-1",
		Content:    &edited,
	})
	if err == nil || !strings.Contains(err.Error(), "image_base64") {
		t.Fatalf("a new external source must be rejected, got %v", err)
	}
}

// TestPrecheckUpdateChunkRejectsChunkFromAnotherDocument pins the synchronous
// ownership check that the pre-async UpdateChunk performed after fetching the
// engine row. With the check left only in the background write, a PATCH aimed
// at another document's chunk was acknowledged with code 0 ("processing") and
// the rejection appeared only in a log. The caller must get "chunk not found"
// inline, before the work is dispatched.
func TestPrecheckUpdateChunkRejectsChunkFromAnotherDocument(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-1", "kb-1")
	insertChunkTestDoc(t, "other-doc", "kb-1")

	engine := &updateChunkTestEngine{existingChunk: map[string]interface{}{
		"doc_id":              "other-doc",
		"content_with_weight": "body owned by another document",
	}}
	svc := newContentGuardTestService(engine)
	edited := "Must not overwrite the source."
	err := svc.PrecheckUpdateChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.UpdateChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		ChunkID:    "chunk-1",
		Content:    &edited,
	})
	assertCodedError(t, err, common.CodeDataError, "chunk not found")
}

// TestPrecheckUpdateChunkRejectsForeignChunkWithoutContent is the adversarial
// companion: ownership must be checked for ANY edit, not only edits that also
// change the body. An implementation that only reads the engine row inside the
// content branch would let a content-free PATCH through synchronously.
func TestPrecheckUpdateChunkRejectsForeignChunkWithoutContent(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-1", "kb-1")

	engine := &updateChunkTestEngine{existingChunk: map[string]interface{}{
		"doc_id":              "other-doc",
		"content_with_weight": "body",
	}}
	svc := newContentGuardTestService(engine)
	err := svc.PrecheckUpdateChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.UpdateChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		ChunkID:    "chunk-1",
	})
	assertCodedError(t, err, common.CodeDataError, "chunk not found")
}

// TestPrecheckUpdateChunkAcceptsOwnChunkWithoutContent guards the converse: a
// chunk whose doc_id matches the request must still pass when no content is
// supplied, so the new ownership check does not over-reject valid edits.
func TestPrecheckUpdateChunkAcceptsOwnChunkWithoutContent(t *testing.T) {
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
	if err := svc.PrecheckUpdateChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.UpdateChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		ChunkID:    "chunk-1",
	}); err != nil {
		t.Fatalf("an edit of the document's own chunk must pass precheck, got %v", err)
	}
}

// TestPrecheckUpdateChunkRejectsMissingChunk pins P4: when the engine
// authoritatively has no row for the chunk id, the precheck must reject it
// synchronously — the pre-async UpdateChunk returned "chunk not found" before
// any work was queued. A deferred-only rejection acknowledges with code 0 and
// leaves the caller believing the edit succeeded.
func TestPrecheckUpdateChunkRejectsMissingChunk(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-1", "kb-1")

	svc := newContentGuardTestService(&updateChunkTestEngine{existingChunk: nil})
	edited := "edit a chunk that no longer exists"
	err := svc.PrecheckUpdateChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.UpdateChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		ChunkID:    "chunk-1",
		Content:    &edited,
	})
	assertCodedError(t, err, common.CodeDataError, "chunk not found")
}

// TestPrecheckUpdateChunkDefersOnEngineReadError is the adversarial companion
// for P5: a transient engine read failure is NOT a validation error. The
// background write re-reads authoritatively, so the precheck must not reject a
// potentially valid edit just because the engine was momentarily unavailable.
func TestPrecheckUpdateChunkDefersOnEngineReadError(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-1", "kb-1")

	svc := newContentGuardTestService(&updateChunkTestEngine{getErr: errors.New("engine unavailable")})
	edited := "valid edit during a transient engine failure"
	if err := svc.PrecheckUpdateChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.UpdateChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		ChunkID:    "chunk-1",
		Content:    &edited,
	}); err != nil {
		t.Fatalf("engine read failure must be deferred to the write, got %v", err)
	}
}
