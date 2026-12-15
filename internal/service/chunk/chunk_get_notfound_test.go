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
	"ragflow/internal/dao"
	"ragflow/internal/service"
)

// TestGetNotFoundIsCodedNotFound pins every not-found branch of Get to a coded
// 404 error. A chunk that is not visible to this route is a missing resource,
// not a server fault: the handler must be able to map it to HTTP 404 instead of
// the blanket 500 that surfaced as a "chunk not found" toast to the user.
//
// Adversarial coverage: each of the three branches that positively resolve to
// "no such row" is exercised separately, so an implementation that fixes only
// one of them still fails this test. A genuine engine read failure is NOT a
// missing resource — it is covered by TestGetEngineReadErrorStaysUncoded.
func TestGetNotFoundIsCodedNotFound(t *testing.T) {
	cases := []struct {
		name   string
		engine *getChunkTestEngine
	}{
		{
			name:   "engine returned nil row",
			engine: &getChunkTestEngine{chunk: nil},
		},
		{
			name: "row belongs to another document",
			engine: &getChunkTestEngine{chunk: map[string]interface{}{
				"doc_id": "doc-2",
			}},
		},
		{
			name: "row is a compiled parent chunk",
			engine: &getChunkTestEngine{chunk: map[string]interface{}{
				"doc_id":      "doc-1",
				"compile_kwd": "parent keywords",
			}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := setupChunkTestDB(t)
			pushChunkTestDB(t, db)
			insertChunkTestUserTenant(t, "user-1", "tenant-1")
			insertChunkTestKB(t, "kb-1", "tenant-1")
			insertChunkTestDoc(t, "doc-1", "kb-1")

			svc := &ChunkService{
				docEngine: tc.engine,
				kbDAO:     dao.NewKnowledgebaseDAO(),
			}
			_, err := svc.Get(chunkTestContext(t, "user-1", "tenant-1"), &service.GetChunkRequest{
				DatasetID:  "kb-1",
				DocumentID: "doc-1",
				ChunkID:    "chunk-1",
			})
			if err == nil {
				t.Fatal("Get() error = nil, want a coded not-found error")
			}
			var coded service.ErrorCoder
			if !errors.As(err, &coded) {
				t.Fatalf("Get() error %q does not carry an application code", err)
			}
			if coded.Code() != common.CodeNotFound {
				t.Fatalf("Get() code = %d, want %d", coded.Code(), common.CodeNotFound)
			}
			if !strings.Contains(err.Error(), "chunk not found") {
				t.Fatalf("Get() message = %q, want it to contain %q", err, "chunk not found")
			}
		})
	}
}

// TestGetEngineReadErrorStaysUncoded pins the boundary between "not found" and
// "engine failed": a transient read error (e.g. ES no_shard_available) is a
// server fault, not a missing resource. It must stay uncoded so the handler
// keeps mapping it to 500 — classifying it as 404 would hide real outages from
// monitoring and retry logic upstream.
func TestGetEngineReadErrorStaysUncoded(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-1", "kb-1")

	svc := &ChunkService{
		docEngine: &getChunkTestEngine{err: errors.New("index unavailable")},
		kbDAO:     dao.NewKnowledgebaseDAO(),
	}
	_, err := svc.Get(chunkTestContext(t, "user-1", "tenant-1"), &service.GetChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		ChunkID:    "chunk-1",
	})
	if err == nil {
		t.Fatal("Get() error = nil, want the engine read error")
	}
	var coded service.ErrorCoder
	if errors.As(err, &coded) {
		t.Fatalf("Get() engine error carries application code %d; want it uncoded so it maps to 500", coded.Code())
	}
}
