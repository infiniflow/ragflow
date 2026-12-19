//go:build manual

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

package connector

import (
	"context"
	"testing"
)

// TestTensorustPublicSyncLive is opt-in. The samples may be unavailable or change size.
func TestTensorustPublicSyncLive(t *testing.T) {
	registry := NewRegistry()
	RegisterBuiltIns(registry)
	for _, config := range []map[string]any{
		{"product": "linkedin-jobs", "query": "data analyst", "location": "Berlin"},
		{"product": "instagram-posts", "query": "nasa"},
	} {
		source, err := registry.OpenFromConfig("tensorust", config)
		if err != nil {
			t.Fatal(err)
		}
		session, err := source.OpenSync(context.Background(), SyncRequest{})
		if err != nil {
			t.Fatal(err)
		}
		batch, err := session.NextBatch(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, doc := range batch.Documents {
			if doc.SourceID == "" || doc.Fingerprint == "" || len(doc.Blob) == 0 || doc.Metadata["comparison_url"] != nil {
				t.Fatal("invalid public record")
			}
		}
		t.Logf("%s: %d documents", config["product"], len(batch.Documents))
		if err := session.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
