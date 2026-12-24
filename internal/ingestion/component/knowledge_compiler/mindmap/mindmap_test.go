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

package mindmap

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/ingestion/component/progress"
	"ragflow/internal/utility"
)

func TestRenderPrompt(t *testing.T) {
	got := renderPrompt("THE TEXT")
	if !strings.Contains(got, "-TEXT-\nTHE TEXT") {
		t.Fatalf("input_text not substituted: %q", got)
	}
	if strings.Contains(got, "{input_text}") {
		t.Fatalf("placeholder survived: %q", got)
	}
	if !strings.Contains(got, `"source_chunk_ids"`) {
		t.Fatalf("source chunk provenance requirement missing: %q", got)
	}
	// The verbatim prompt body must be present.
	if !strings.Contains(got, "Generate a title for user's 'TEXT'。") {
		t.Fatalf("prompt body drifted")
	}
}

func TestPackSections_Budget(t *testing.T) {
	// budget = max(4096*0.8, 4096-512) = 3584; with the len-based fake
	// tokenizer each section of 2000 tokens packs one per batch.
	tok := fakeTok{}
	sections := []string{strings.Repeat("a", 8000), strings.Repeat("b", 8000), "short"}
	got := packSections(sections, tok)
	if len(got) != 2 {
		t.Fatalf("batches = %d, want 2 (2000+2000 > 3584 splits)", len(got))
	}
	// An oversized section is never split: it forms its own batch.
	big := packSections([]string{strings.Repeat("x", 20000)}, tok)
	if len(big) != 1 {
		t.Fatalf("oversized section must stay whole: %d batches", len(big))
	}
}

type fakeTok struct{}

func (fakeTok) NumTokens(s string) int { return len(s) / 4 }

func TestTreeToProducts_ParentLinks(t *testing.T) {
	root := &utility.Node{ID: "root", Children: []*utility.Node{
		{ID: "A", Children: []*utility.Node{{ID: "A1"}, {ID: "A2"}}},
		{ID: "B"},
	}}
	products := treeToProducts("t1", "d1", root, []string{"c1", "c2"})
	// 5 entities (root, A, A1, A2, B) + 4 relations (root→A, A→A1, A→A2, root→B).
	if len(products) != 9 {
		t.Fatalf("products = %d, want 9 (5 entities + 4 relations)", len(products))
	}
	entCount, relCount := 0, 0
	fromTo := map[string]bool{}
	for _, p := range products {
		if p.Meta["compile_kwd"] != "mind_map" {
			t.Errorf("product %s compile_kwd = %v, want mind_map", p.ID, p.Meta["compile_kwd"])
		}
		kind, _ := p.Meta["kind"].(string)
		switch kind {
		case "entity":
			entCount++
			var payload map[string]any
			if err := json.Unmarshal([]byte(p.Content), &payload); err != nil {
				t.Fatalf("entity %q content is not JSON: %v", p.Meta["name"], err)
			}
			if payload["name"] != p.Meta["name"] || payload["type"] != "mind_map" {
				t.Errorf("entity payload = %v, want name=%v and type=mind_map", payload, p.Meta["name"])
			}
			if p.Meta["entity_type"] != "mind_map" {
				t.Errorf("entity %v type = %v, want mind_map", p.Meta["name"], p.Meta["entity_type"])
			}
		case "relation":
			relCount++
			from, _ := p.Meta["from"].(string)
			to, _ := p.Meta["to"].(string)
			var payload map[string]any
			if err := json.Unmarshal([]byte(p.Content), &payload); err != nil {
				t.Fatalf("relation %q content is not JSON: %v", p.Meta["name"], err)
			}
			if payload["source"] != from || payload["target"] != to || payload["type"] != "related" {
				t.Errorf("relation payload = %v, want source=%v target=%v type=related", payload, from, to)
			}
			fromTo[from+"->"+to] = true
			if p.Meta["relation_type"] != "related" {
				t.Errorf("relation %v->%v type = %v, want related", from, to, p.Meta["relation_type"])
			}
		default:
			t.Errorf("unexpected kind %q", kind)
		}
	}
	if entCount != 5 || relCount != 4 {
		t.Errorf("entities=%d relations=%d, want 5/4", entCount, relCount)
	}
	for _, edge := range []string{"root->A", "A->A1", "A->A2", "root->B"} {
		if !fromTo[edge] {
			t.Errorf("missing relation %s", edge)
		}
	}
}

func TestTreeToProducts_EmptyAndNil(t *testing.T) {
	if got := treeToProducts("t1", "d1", nil, nil); len(got) != 0 {
		t.Errorf("nil root produced %d products", len(got))
	}
	if got := treeToProducts("t1", "d1", &utility.Node{ID: ""}, nil); len(got) != 0 {
		t.Errorf("empty root id produced %d products", len(got))
	}
}

func TestTreeToProducts_SkipsSelfLoop(t *testing.T) {
	root := &utility.Node{ID: "root", Children: []*utility.Node{
		{ID: "root"},
		{ID: "child"},
	}}
	products := treeToProducts("t1", "d1", root, nil)

	if len(products) != 3 {
		t.Fatalf("products = %d, want root entity, child entity, and one relation", len(products))
	}
	for _, product := range products {
		if product.Meta["kind"] == "relation" && product.Meta["from"] == product.Meta["to"] {
			t.Fatalf("self-loop relation was emitted: %+v", product.Meta)
		}
	}
}

func TestParseJSONTree_SourceChunkIDs(t *testing.T) {
	content := `{"id":"root","source_chunk_ids":["c1","outside"],"children":[{"id":"child","source_chunk_ids":["c2"],"children":[]}]}`
	root, ok := parseJSONTree(content, []string{"c1", "c2"})
	if !ok || root == nil {
		t.Fatal("JSON mindmap response was not parsed")
	}
	if len(root.SourceChunkIDs) != 1 || root.SourceChunkIDs[0] != "c1" {
		t.Fatalf("root source chunk ids = %v, want [c1]", root.SourceChunkIDs)
	}
	if len(root.Children) != 1 || len(root.Children[0].SourceChunkIDs) != 1 || root.Children[0].SourceChunkIDs[0] != "c2" {
		t.Fatalf("child source chunk ids = %+v, want [c2]", root.Children)
	}

	products := treeToProducts("t1", "d1", root, nil)
	if ids, ok := products[0].Meta["source_chunk_ids"].([]string); !ok || len(ids) != 1 || ids[0] != "c1" {
		t.Fatalf("entity meta source chunk ids = %#v, want [c1]", products[0].Meta["source_chunk_ids"])
	}
}

func TestMergeMindmapBatchResultsKeepsSuccessfulTrees(t *testing.T) {
	root := mergeMindmapBatchResults([]mindmapBatchResult{
		{tree: &utility.Node{ID: "root", Children: []*utility.Node{{ID: "child"}}}},
		{},
	})
	if root == nil || len(root.Children) != 1 || root.Children[0].ID != "child" {
		t.Fatalf("merged tree = %+v, want successful tree with child", root)
	}
}

func TestMergeMindmapTreesDoesNotDuplicateChildren(t *testing.T) {
	root := mergeMindmapTrees(
		&utility.Node{ID: "root", Children: []*utility.Node{{ID: "first"}}},
		&utility.Node{ID: "root", Children: []*utility.Node{{ID: "second"}}},
	)
	if root == nil || len(root.Children) != 2 {
		t.Fatalf("merged children = %+v, want 2 unique children", root.Children)
	}
}

type retryChat struct {
	calls int
}

func (c *retryChat) Chat(_ context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	c.calls++
	if !req.JSONMode || !req.DisableThinking {
		return nil, fmt.Errorf("mindmap request must enable JSON mode and disable thinking")
	}
	if c.calls == 1 {
		return &common.ChatResponse{Content: "not json"}, nil
	}
	return &common.ChatResponse{Content: `{"id":"root","children":[{"id":"child","children":[]}]}`}, nil
}

func TestRunRetriesInvalidJSON(t *testing.T) {
	chat := &retryChat{}
	outputs, err := Run(context.Background(), common.Deps{
		Chat:     chat,
		TenantID: "t1",
	}, common.Param{}, common.Inputs{
		Chunks: []common.Chunk{{ID: "c1", Text: "source text"}},
		DocID:  "d1",
	})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if chat.calls != 2 {
		t.Fatalf("chat calls = %d, want 2 after one invalid JSON response", chat.calls)
	}
	if len(outputs.Products) != 3 {
		t.Fatalf("products = %d, want root, child, and relation", len(outputs.Products))
	}
}

func TestRunReportsBatchGenerateUnit(t *testing.T) {
	// The generation counter advances once per batch (including a batch whose
	// JSON retries were exhausted), so it must be reported as a batch unit,
	// not as a number of generated entities.
	var details []runtime.ProgressDetail
	base := runtime.WithProgressDetailCallback(t.Context(), func(_ string, d runtime.ProgressDetail) {
		details = append(details, d)
	})
	ctx := runtime.BindComponentDetail(base, "mindmap")
	_, err := Run(ctx, common.Deps{
		Chat:     &retryChat{},
		TenantID: "t1",
		Progress: progress.Window{Span: 1},
	}, common.Param{}, common.Inputs{
		Chunks: []common.Chunk{{ID: "c1", Text: "source text"}},
		DocID:  "d1",
	})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if len(details) == 0 {
		t.Fatal("no progress detail reported")
	}
	for _, d := range details {
		if d.Unit != "batch:generate" {
			t.Fatalf("unit = %q, want batch:generate (counter tracks batches, not entities)", d.Unit)
		}
		if d.Total != 1 || d.Current == 0 {
			t.Fatalf("position = %d/%d, want a batch position", d.Current, d.Total)
		}
	}
}

func TestRunReportsJSONParseFailure(t *testing.T) {
	var messages []string
	ctx := runtime.WithProgressMessageCallback(t.Context(), func(_, message string) {
		messages = append(messages, message)
	})
	outputs, err := Run(ctx, common.Deps{
		Chat: invalidJSONChat{},
	}, common.Param{}, common.Inputs{
		Chunks: []common.Chunk{{ID: "c1", Text: "source text"}},
	})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if len(outputs.Products) != 0 {
		t.Fatalf("products = %d, want no products after parse failure", len(outputs.Products))
	}
	if len(messages) != 1 || !strings.Contains(messages[0], "[ERROR] Mindmap batch 1/1 JSON parsing failed") {
		t.Fatalf("progress messages = %v, want one user-facing parse error", messages)
	}
}

type invalidJSONChat struct{}

func (invalidJSONChat) Chat(context.Context, common.ChatRequest) (*common.ChatResponse, error) {
	return &common.ChatResponse{Content: "The request was rejected because it was considered high risk"}, nil
}
