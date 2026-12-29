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

//go:build !ee

package chunk

import (
	"context"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/service"
)

// TestPrecheckUpdateChunkRejectsExpectedVersionOnCommunity pins review finding
// 1A: on the community edition, an edit carrying expected_version is a
// deterministic rejection (beginChunkEditEE in stub.go). The precheck must
// surface it synchronously as a coded error; otherwise the async dispatch
// acknowledges the edit with code 0 and the write is silently dropped.
func TestPrecheckUpdateChunkRejectsExpectedVersionOnCommunity(t *testing.T) {
	pushChunkTestDB(t, setupChunkTestDB(t))
	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-1", "kb-1")

	engine := &updateChunkTestEngine{existingChunk: map[string]interface{}{
		"doc_id":              "doc-1",
		"content_with_weight": "body",
	}}
	svc := newContentGuardTestService(engine)
	svc.loadPipelineDSLFunc = func(_ context.Context, _ bool, _ string, _ *string, _ *string) ([]byte, error) {
		return []byte(chainDSLWithExtractor), nil
	}

	version := 0
	err := svc.PrecheckUpdateChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.UpdateChunkRequest{
		DatasetID:       "kb-1",
		DocumentID:      "doc-1",
		ChunkID:         "chunk-1",
		ExpectedVersion: &version,
	})
	assertCodedError(t, err, common.CodeArgumentError, "expected_version")
}
