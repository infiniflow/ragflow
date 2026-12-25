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

package knowledge_compile

import (
	"strings"
	"testing"

	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

func TestMergeTopicProductsPreservesEvidenceAndStableTopicIdentity(t *testing.T) {
	products := []kccommon.Product{
		{
			ID: "doc-page-1", DocID: "doc-1", Variant: kccommon.VariantWiki, Content: "# History\n\nfirst",
			Meta: map[string]any{
				"kind": "page", "page_type": "topic", "topic": "History", "title": "History",
				"slug": "topic/history-a", "entity_names": []string{"Alice"},
				"source_doc_ids": []string{"doc-1"}, "source_chunk_ids": []string{"chunk-1"},
			},
		},
		{
			ID: "doc-page-2", DocID: "doc-2", Variant: kccommon.VariantWiki, Content: "# History\n\nsecond",
			Meta: map[string]any{
				"kind": "page", "page_type": "topic", "topic": " history ", "title": "History (updated)",
				"slug": "topic/history-a", "entity_names": []string{"Bob"},
				"source_doc_ids": []string{"doc-2"}, "source_chunk_ids": []string{"chunk-2"},
			},
		},
	}
	merged, stale, err := mergeTopicProducts("tenant", "kb", products)
	if err != nil {
		t.Fatalf("mergeTopicProducts: %v", err)
	}
	if len(merged) != 1 {
		t.Fatalf("merged pages = %d, want 1", len(merged))
	}
	if len(stale) != 0 {
		t.Fatalf("stale dataset pages = %v, want none for document products", stale)
	}
	if !strings.Contains(merged[0].Content, "first") || !strings.Contains(merged[0].Content, "second") {
		t.Fatalf("merged content lost evidence: %q", merged[0].Content)
	}
	if got := kccommon.MetaString(merged[0].Meta, "slug"); got != "topic/history-a" {
		t.Fatalf("topic slug = %q, want existing slug", got)
	}
	if got := kccommon.MetaString(merged[0].Meta, "title"); got != "History" {
		t.Fatalf("topic title = %q, want existing title", got)
	}
	if got := kccommon.MetaStringSlice(merged[0].Meta, "entity_names"); len(got) != 2 {
		t.Fatalf("entity names = %v, want both entities", got)
	}
}

func TestMergeTopicProductsKeepsDifferentTopicsSeparate(t *testing.T) {
	products := []kccommon.Product{
		{ID: "a", Variant: kccommon.VariantWiki, Content: "a", Meta: map[string]any{"kind": "page", "page_type": "topic", "topic": "History"}},
		{ID: "b", Variant: kccommon.VariantWiki, Content: "b", Meta: map[string]any{"kind": "page", "page_type": "topic", "topic": "Science"}},
	}
	merged, _, err := mergeTopicProducts("tenant", "kb", products)
	if err != nil {
		t.Fatalf("mergeTopicProducts: %v", err)
	}
	if len(merged) != 2 {
		t.Fatalf("merged pages = %d, want 2", len(merged))
	}
}

func TestTopicKeyNormalizesMaterializedPath(t *testing.T) {
	want := topicKey("三国演义/人物/蜀汉人物")
	if got := topicKey(" 三国演义 / 人物 / 蜀汉人物 "); got != want {
		t.Fatalf("topicKey() = %q, want %q", got, want)
	}
}

func TestMergeTopicProductsRemovesSupersededDatasetPage(t *testing.T) {
	products := []kccommon.Product{
		{ID: "old-page", DocID: "kb", Merged: true, Variant: kccommon.VariantWiki, Content: "old", Meta: map[string]any{
			"kind": "page", "page_type": "topic", "topic": "History", "slug": "topic/old",
		}},
		{ID: "new-page", DocID: "kb", Merged: true, Variant: kccommon.VariantWiki, Content: "new", Meta: map[string]any{
			"kind": "page", "page_type": "topic", "topic": "History", "slug": "topic/new",
		}},
	}
	merged, stale, err := mergeTopicProducts("tenant", "kb", products)
	if err != nil {
		t.Fatalf("mergeTopicProducts: %v", err)
	}
	if len(merged) != 2 || len(stale) != 0 {
		t.Fatalf("merged=%#v stale=%#v, want two separate pages", merged, stale)
	}
}
