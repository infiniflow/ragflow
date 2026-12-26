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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/ingestion/component/progress"
	"ragflow/internal/utility"
)

func TestRenderPrompt(t *testing.T) {
	got := renderPrompt("THE TEXT", "")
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

func TestBuiltinMindmapTemplate(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "knowledge_compile", "templates", "mind_map.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var template struct {
		Config map[string]any `yaml:"config"`
	}
	if err := yaml.Unmarshal(data, &template); err != nil {
		t.Fatal(err)
	}
	guidance := templateGuidance(template.Config, "English")
	for _, section := range []string{"entity", "relation"} {
		fields := common.TemplateFields(common.GetMap(template.Config, section))
		if len(fields) == 0 {
			t.Fatalf("missing built-in %s fields", section)
		}
		for _, raw := range fields {
			field := raw.(map[string]any)
			for _, key := range []string{"type", "description", "rule"} {
				if want := strings.TrimSpace(field[key].(string)); !strings.Contains(guidance, want) {
					t.Errorf("missing built-in %s %s %q", section, key, want)
				}
			}
		}
	}
}

func TestTemplateGuidanceLocalization(t *testing.T) {
	cfg := map[string]any{
		"global_rules": map[string]any{"Chinese": "Use two levels.", "zh": "Use three levels."},
		"entity": map[string]any{
			"description": map[string]string{"zh": "Extract events."},
			"fields": []any{nil, map[string]any{
				"type": "event", "description": map[string]any{"zh": "A milestone."},
				"rule": map[string]any{"en": "Keep dates."},
			}},
		},
	}
	got := templateGuidance(cfg, "Chinese")
	for _, want := range []string{"Use two levels.", "Extract events.", "event", "A milestone.", "Keep dates."} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q from localized guidance %q", want, got)
		}
	}
	if strings.Contains(got, "Use three levels.") {
		t.Errorf("unexpected fallback language in %q", got)
	}
}

func TestTemplateGuidanceSkipsBlankListItems(t *testing.T) {
	cfg := map[string]any{
		"global_rules": map[string]any{"Chinese": []any{" "}, "zh": "Keep dates.", "en": "Ignore dates."},
		"entity": map[string]any{
			"description": []string{"", "Use names.", "  ", "Keep IDs."},
			"fields": []any{map[string]any{
				"type": "event",
				"rule": map[string]any{"zh": []string{"\t"}, "en": []any{" ", "Keep titles.", "", "Be brief."}},
			}},
		},
	}
	want := "Keep dates.\n\nNode types:\n1. Use names.\n2. Keep IDs.\nevent\n1. Keep titles.\n2. Be brief."
	if got := templateGuidance(cfg, "Chinese"); got != want {
		t.Errorf("guidance = %q, want %q", got, want)
	}
}

func TestEmptyTemplateKeepsDefaultPrompt(t *testing.T) {
	cfg := map[string]any{
		"global_rules": "   ",
		"entity": map[string]any{
			"description": []any{" ", "\n", nil, map[string]any{}, []any{}},
			"fields":      []any{nil, map[string]any{"type": " ", "rule": "ignore"}},
		},
		"relation": map[string]any{
			"description": map[string]any{"en": []string{" "}},
			"fields":      "invalid",
		},
	}
	if got := templateGuidance(cfg, ""); got != "" {
		t.Fatalf("invalid or empty guidance overrides the default prompt: %q", got)
	}
}

func TestPackMindmapBatchesReservesTemplateTokens(t *testing.T) {
	chunks := []common.Chunk{{Text: strings.Repeat("a", 6400)}, {Text: strings.Repeat("b", 6400)}}
	// Two 1600-token chunks fit the default budget until the template takes 500 tokens.
	guidance := strings.Repeat("g", 2000)
	for _, tc := range []struct {
		window   int
		guidance string
		want     int
	}{
		{0, "", 1},
		{0, guidance, 2},
		{4096, guidance, 2},
		{8192, guidance, 1},
	} {
		param := common.Param{TemplateConfig: map[string]any{"global_rules": tc.guidance}}
		got, err := packMindmapBatches(chunks, common.Deps{Tokenizer: fakeTok{}, ModelContextLen: tc.window}, param)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != tc.want {
			t.Errorf("window %d, guidance length %d: got %d batches, want %d", tc.window, len(tc.guidance), len(got), tc.want)
		}
	}
	// A chunk above the grouping target still fits a larger model window.
	big := strings.Repeat("x", 20000)
	got, err := packMindmapBatches([]common.Chunk{{Text: big}}, common.Deps{Tokenizer: fakeTok{}, ModelContextLen: 8192}, common.Param{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !strings.Contains(got[0].prompt, big) {
		t.Fatal("oversized chunk was split or truncated")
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
	requests []common.ChatRequest
}

func (c *retryChat) Chat(_ context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	c.requests = append(c.requests, req)
	if !req.JSONMode || !req.DisableThinking {
		return nil, fmt.Errorf("mindmap request must enable JSON mode and disable thinking")
	}
	if len(c.requests) == 1 {
		return &common.ChatResponse{Content: "not json"}, nil
	}
	return &common.ChatResponse{Content: `{"id":"root","children":[{"id":"child","children":[]}]}`}, nil
}

func TestRunSkipsBudgetCheckWithoutSourceText(t *testing.T) {
	param := common.Param{TemplateConfig: map[string]any{"global_rules": strings.Repeat("x", 3000)}}
	for _, tc := range []struct {
		name   string
		chunks []common.Chunk
	}{
		{"empty", nil},
		{"blank", []common.Chunk{{Text: " \t"}, {Content: "\n"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chat := &retryChat{}
			out, err := Run(t.Context(), common.Deps{Chat: chat, ModelContextLen: 1024}, param, common.Inputs{Chunks: tc.chunks})
			if err != nil || len(chat.requests) != 0 || len(out.Products) != 0 {
				t.Fatalf("expected no work, got %d requests, %d products, error %v", len(chat.requests), len(out.Products), err)
			}
		})
	}
}

func TestRunRejectsOversizedTemplateBeforeChat(t *testing.T) {
	chat := &retryChat{}
	_, err := Run(t.Context(), common.Deps{Chat: chat, ModelContextLen: 4096}, common.Param{
		TemplateConfig: map[string]any{"global_rules": strings.Repeat("x", 17000)},
	}, common.Inputs{Chunks: []common.Chunk{{Text: " "}, {Content: "source"}}})
	if err == nil || !strings.Contains(err.Error(), "context window") || len(chat.requests) != 0 {
		t.Fatalf("expected a template size error before chat, got %v and %d requests", err, len(chat.requests))
	}
}

func TestRunRejectsOversizedSourceBeforeChat(t *testing.T) {
	// The template and the larger chunk each fit separately. Together they
	// exceed the window, even with the larger chunk in its own batch.
	chat := &retryChat{}
	_, err := Run(t.Context(), common.Deps{Chat: chat, ModelContextLen: 4096}, common.Param{
		TemplateConfig: map[string]any{"global_rules": strings.Repeat("g", 11000)},
	}, common.Inputs{Chunks: []common.Chunk{
		{ID: "first", Text: "short"},
		{ID: "large", Text: strings.Repeat("x", 6400)},
	}})
	if err == nil || !strings.Contains(err.Error(), "context window") {
		t.Fatalf("expected a context window error, got %v", err)
	}
	if len(chat.requests) != 0 {
		t.Fatalf("sent %d requests before detecting the oversized batch", len(chat.requests))
	}
}

func TestMindmapReservesConfiguredOutputTokens(t *testing.T) {
	chunks := []common.Chunk{{ID: "c1", Text: "source text"}}
	param := common.Param{TemplateConfig: map[string]any{"global_rules": "Keep dates."}}
	deps := common.Deps{ModelContextLen: 4096}
	batches, err := packMindmapBatches(chunks, deps, param)
	if err != nil || len(batches) != 1 {
		t.Fatalf("expected one batch, got %d and %v", len(batches), err)
	}
	// The full request must fit, including chunk markers and the user turn.
	inputTokens := common.EstimateTokens(batches[0].prompt) + common.EstimateTokens(userMessage)
	limit := deps.ModelContextLen - inputTokens
	param.ChatSettings.MaxTokens = &limit
	if _, err := packMindmapBatches(chunks, deps, param); err != nil {
		t.Fatalf("exact fit rejected: %v", err)
	}
	limit++
	if _, err := packMindmapBatches(chunks, deps, param); err == nil {
		t.Fatal("accepted a request one token over the window")
	}
}

func TestRunUsesMindmapTemplate(t *testing.T) {
	chat := &retryChat{}
	cfg := map[string]any{
		"global_rules": "Use two levels. Keep {input_text} literal in labels.",
		"entity": map[string]any{
			"description": "Extract project milestones.",
			"fields": []any{map[string]any{
				"type": "release_event", "description": "A dated deliverable.", "rule": "Keep the release date.",
			}},
		},
		"relation": map[string]any{
			"description": "Group by release.",
			"fields": []map[string]any{{
				"type": "ships_with", "description": "Part of the release.", "rule": "Attach to the earliest release.",
			}},
		},
		"rechunk_rules": "Return grouping metadata only.",
	}
	_, err := Run(t.Context(), common.Deps{Chat: chat}, common.Param{TemplateConfig: cfg}, common.Inputs{
		Chunks: []common.Chunk{{ID: "c1", Text: "Launch on Friday."}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(chat.requests) != 2 {
		t.Fatalf("got %d requests, want one batch and its retry", len(chat.requests))
	}
	prompt := chat.requests[0].SystemPrompt
	if prompt != chat.requests[1].SystemPrompt {
		t.Fatal("retry changed the extraction prompt")
	}
	for _, want := range []string{
		cfg["global_rules"].(string),
		"Extract project milestones.", "release_event", "A dated deliverable.", "Keep the release date.",
		"Group by release.", "ships_with", "Part of the release.", "Attach to the earliest release.",
		`"children"`, `"source_chunk_ids"`, "[CHUNK_ID: c1]\nLaunch on Friday.\n[END_CHUNK]",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("missing %q from extraction prompt", want)
		}
	}
	if strings.Contains(prompt, "Generate at least 4 levels") {
		t.Error("default depth conflicts with the configured two levels")
	}
	if strings.Contains(prompt, cfg["rechunk_rules"].(string)) {
		t.Error("re-chunking instructions leaked into the extraction prompt")
	}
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
	if len(chat.requests) != 2 {
		t.Fatalf("chat calls = %d, want 2 after one invalid JSON response", len(chat.requests))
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
