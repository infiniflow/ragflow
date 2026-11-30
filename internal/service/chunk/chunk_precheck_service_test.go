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
	"strings"
	"testing"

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
