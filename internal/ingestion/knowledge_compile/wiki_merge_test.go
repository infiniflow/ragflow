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
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/entity"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/testutil"
)

func TestMergeWikiProductsBySlugKeepsSingleDocumentPageContent(t *testing.T) {
	page := kccommon.Product{
		ID:      "doc-page-1",
		DocID:   "doc-1",
		Variant: kccommon.VariantWiki,
		Content: "# Original\n\nDocument-level Wiki content.",
		Meta: map[string]any{
			"kind":      "page",
			"page_type": "entity",
			"slug":      "entity/alpha",
			"title":     "Alpha",
		},
	}

	consumer := &Consumer{}
	merged, err := consumer.mergeWikiProductsBySlug(t.Context(), "tenant-1", "kb-1", []kccommon.Product{page})
	if err != nil {
		t.Fatalf("mergeWikiProductsBySlug failed: %v", err)
	}
	if len(merged) != 1 {
		t.Fatalf("merged pages = %d, want 1", len(merged))
	}
	if merged[0].Content != page.Content {
		t.Fatalf("single-source content changed: got %q, want %q", merged[0].Content, page.Content)
	}
	if merged[0].DocID != "kb-1" || !merged[0].Merged {
		t.Fatalf("dataset page identity not applied: doc_id=%q merged=%t", merged[0].DocID, merged[0].Merged)
	}
}

func TestSelectMergedWikiTopicPathUsesSourceSupport(t *testing.T) {
	products := []kccommon.Product{
		{DocID: "doc-1", Meta: map[string]any{
			"topic": "三国演义/人物/蜀汉人物", "source_doc_ids": []string{"doc-1"}, "source_chunk_ids": []string{"c1"},
		}},
		{DocID: "doc-2", Meta: map[string]any{
			"topic": "三国演义 / 人物 / 蜀汉人物", "source_doc_ids": []string{"doc-2"}, "source_chunk_ids": []string{"c2"},
		}},
		{DocID: "doc-3", Meta: map[string]any{
			"topic": "文学/人物", "source_doc_ids": []string{"doc-3"}, "source_chunk_ids": []string{"c3", "c4", "c5"},
		}},
	}
	if got := selectMergedWikiTopicPath(products); got != "三国演义/人物/蜀汉人物" {
		t.Fatalf("selected topic = %q, want path supported by two documents", got)
	}
}

func TestWikiTemplateModelRefsResolvesRestoredTemplateID(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.CompilationTemplate{}); err != nil {
		t.Fatalf("migrate compilation templates: %v", err)
	}
	tenantID := "tenant-1"
	status := string(entity.StatusValid)
	if err := db.Create([]*entity.CompilationTemplate{
		{ID: "tpl-restored", TenantID: &tenantID, Name: "Restored", Kind: "wiki", Status: &status,
			Config: entity.JSONMap{"llm_id": "restored-llm", "embedding_model": "restored-embedding"}},
		{ID: "tpl-meta", TenantID: &tenantID, Name: "Meta", Kind: "wiki", Status: &status,
			Config: entity.JSONMap{"llm_id": "meta-llm", "embedding_model": "meta-embedding"}},
	}).Error; err != nil {
		t.Fatalf("insert templates: %v", err)
	}
	page := kccommon.Product{
		TemplateID: "tpl-restored",
		Meta:       map[string]any{"compilation_template_ids": []string{"tpl-meta"}},
	}
	llmID, embeddingModel := wikiTemplateModelRefs(t.Context(), db, []kccommon.Product{page}, []int{0})
	if llmID != "restored-llm" || embeddingModel != "restored-embedding" {
		t.Fatalf("resolved models = (%q, %q), want the restored template's models", llmID, embeddingModel)
	}
}

func TestUnionWikiMarkdownReportsTruncation(t *testing.T) {
	left := "# One\n\n" + strings.Repeat("a", maxMergedWikiMarkdownBytes/2)
	right := "# Two\n\n" + strings.Repeat("b", maxMergedWikiMarkdownBytes/2)
	got, truncated := unionWikiMarkdown(left, right)
	if !truncated {
		t.Fatal("union over the markdown cap did not report truncation")
	}
	if strings.Contains(got, strings.Repeat("b", maxMergedWikiMarkdownBytes/2)) {
		t.Fatal("truncated union unexpectedly retained the dropped evidence block")
	}

	full, truncated := unionWikiMarkdown("# One\n\nleft", "# Two\n\nright")
	if truncated {
		t.Fatal("union within the markdown cap reported truncation")
	}
	if !strings.Contains(full, "left") || !strings.Contains(full, "right") {
		t.Fatalf("complete union lost evidence: %q", full)
	}
}

func TestMergeWikiProductsBySlugFailsOnTruncatedFallback(t *testing.T) {
	kccommon.SetDepsResolver(func(context.Context, string, string, string) (kccommon.Deps, error) {
		return kccommon.Deps{}, nil
	})
	t.Cleanup(func() { kccommon.SetDepsResolver(nil) })

	page := func(id, content string) kccommon.Product {
		return kccommon.Product{
			ID: id, DocID: id, Variant: kccommon.VariantWiki, Content: content,
			Meta: map[string]any{"kind": "page", "page_type": "entity", "slug": "entity/alpha", "title": "Alpha"},
		}
	}
	consumer := &Consumer{}
	_, err := consumer.mergeWikiProductsBySlug(t.Context(), "tenant-1", "kb-1", []kccommon.Product{
		page("doc-1", "# One\n\n"+strings.Repeat("a", maxMergedWikiMarkdownBytes/2)),
		page("doc-2", "# Two\n\n"+strings.Repeat("b", maxMergedWikiMarkdownBytes/2)),
	})
	if !errors.Is(err, errWikiMarkdownTruncated) {
		t.Fatalf("truncated fallback error = %v, want %v", err, errWikiMarkdownTruncated)
	}

	merged, err := consumer.mergeWikiProductsBySlug(t.Context(), "tenant-1", "kb-1", []kccommon.Product{
		page("doc-1", "# One\n\nleft"),
		page("doc-2", "# Two\n\nright"),
	})
	if err != nil {
		t.Fatalf("non-truncated fallback failed: %v", err)
	}
	if len(merged) != 1 || !strings.Contains(merged[0].Content, "left") || !strings.Contains(merged[0].Content, "right") {
		t.Fatalf("non-truncated fallback merged = %#v, want complete evidence", merged)
	}
}
