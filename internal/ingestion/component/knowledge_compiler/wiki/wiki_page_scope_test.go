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

package wiki

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

func brandWikiConfig(scope string, types ...string) map[string]any {
	fields := make([]any, 0, len(types))
	for _, entityType := range types {
		fields = append(fields, map[string]any{"type": entityType, "description": entityType})
	}
	cfg := map[string]any{"mode": "entity", "entity": map[string]any{"fields": fields}}
	if scope != "" {
		cfg["page_scope"] = scope
	}
	return cfg
}

// pageScopeChat extracts two brands, one entity of another type and a concept.
type pageScopeChat struct{ mapCalls atomic.Int32 }

func (c *pageScopeChat) Chat(_ context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	if strings.Contains(req.SystemPrompt, "knowledge compilation writer") {
		return &common.ChatResponse{Content: "# Page\n\nBody.\n"}, nil
	}
	c.mapCalls.Add(1)
	return &common.ChatResponse{Content: `{
  "entities": [
    {"name":"Acme","type":"Brand","source_chunk_ids":["c1"]},
    {"name":"Globex","type":"brand","source_chunk_ids":["c1"]},
    {"name":"Depot 7","type":"other","source_chunk_ids":["c1"]}
  ],
  "concepts": [{"term":"Return period","definition_excerpt":"Days to return","source_chunk_ids":["c1"]}],
  "claims": [{"statement":"Acme accepts returns","subject":"Acme","confidence":"explicit","source_chunk_ids":["c1"]}],
  "relations": [
    {"from":"Acme","to":"Globex","type":"partner","source_chunk_ids":["c1"]},
    {"from":"Acme","to":"Depot 7","type":"ships_from","source_chunk_ids":["c1"]}
  ],
  "topics": []
}`}, nil
}

func runPageScope(t *testing.T, chat common.ChatInvoker, store common.WikiMapVersionStore, plan bool, cfg map[string]any) (common.Outputs, error) {
	t.Helper()
	param := common.Param{}.Defaults()
	param.TemplateID, param.LLMID, param.Language = "tpl-1", "llm-1", "English"
	param.Plan = plan
	param.TemplateConfig = cfg
	return Run(t.Context(), common.Deps{
		ModelContextLen: common.DefaultLLMContextLength,
		TenantID:        "tenant-1", DatasetID: "kb-1",
		Chat: chat, Embed: staticWikiEmbedder{}, WikiMapVersions: store,
	}, param, common.Inputs{DocID: "doc-1", Chunks: []common.Chunk{{ID: "c1", Text: "Acme accepts returns."}}})
}

func plannedSlugs(t *testing.T, out common.Outputs) []string {
	t.Helper()
	if len(out.WikiActiveStates) != 1 {
		t.Fatalf("active states = %d, want 1", len(out.WikiActiveStates))
	}
	var snapshot wikiMapActiveSnapshot
	if err := json.Unmarshal(out.WikiActiveStates[0].Payload, &snapshot); err != nil {
		t.Fatal(err)
	}
	slugs := make([]string, 0, len(snapshot.Plan))
	for _, page := range snapshot.Plan {
		slugs = append(slugs, page.Slug)
	}
	slices.Sort(slugs)
	return slugs
}

func TestRunWikiPageScopeSelectsPages(t *testing.T) {
	brands := []string{"entity/brand/acme", "entity/brand/globex"}
	for _, tc := range []struct {
		name string
		cfg  map[string]any
		want []string
	}{
		{"absent", brandWikiConfig("", "brand"), []string{"concept/return-period", "entity/brand/acme", "entity/brand/globex", "entity/other/depot-7"}},
		{"all", brandWikiConfig("all", "brand"), []string{"concept/return-period", "entity/brand/acme", "entity/brand/globex", "entity/other/depot-7"}},
		{"entities", brandWikiConfig("entities", "brand"), []string{"entity/brand/acme", "entity/brand/globex", "entity/other/depot-7"}},
		{"configured types", brandWikiConfig("configured_entities", " BRAND "), brands},
		{"no entity in scope", brandWikiConfig("configured_entities", "supplier"), []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := runPageScope(t, &pageScopeChat{}, &memoryWikiMapVersionStore{}, false, tc.cfg)
			if err != nil {
				t.Fatal(err)
			}
			if got := plannedSlugs(t, out); !slices.Equal(got, tc.want) {
				t.Fatalf("planned pages = %v, want %v", got, tc.want)
			}
			if len(tc.want) > 0 {
				return
			}
			if len(out.Products) != 0 {
				t.Fatalf("products = %d, want none", len(out.Products))
			}
			// The dirty-document compile rejects a snapshot without a plan.
			if payload := string(out.WikiActiveStates[0].Payload); !strings.Contains(payload, `"plan":[]`) {
				t.Fatalf("snapshot has no complete empty plan: %s", payload)
			}
		})
	}
}

func TestRunWikiPageScopeRejectsInvalidConfig(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  map[string]any
		want string
	}{
		{"unknown scope", brandWikiConfig("brands", "brand"), "unsupported wiki page_scope"},
		{"no configured type", brandWikiConfig("configured_entities"), "at least one entity type"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chat := &pageScopeChat{}
			_, err := runPageScope(t, chat, &memoryWikiMapVersionStore{}, false, tc.cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if calls := chat.mapCalls.Load(); calls != 0 {
				t.Fatalf("MAP calls before the error = %d, want 0", calls)
			}
		})
	}
}

func TestWikiPageScopeChangeReusesMapExtracts(t *testing.T) {
	chat := &pageScopeChat{}
	store := &memoryWikiMapVersionStore{}
	stateKeys := map[string]bool{}
	for _, scope := range []string{"", "entities", "configured_entities"} {
		out, err := runPageScope(t, chat, store, false, brandWikiConfig(scope, "brand"))
		if err != nil {
			t.Fatal(err)
		}
		stateKeys[out.WikiActiveStates[0].Key] = true
	}
	if calls := chat.mapCalls.Load(); calls != 1 {
		t.Fatalf("MAP calls = %d, want 1", calls)
	}
	if len(stateKeys) != 3 {
		t.Fatalf("active state keys = %d, want one per scope", len(stateKeys))
	}
}

func TestReconcilePlanPageSkipsCandidatesOutsideScope(t *testing.T) {
	page := wikiPlanPage{Slug: "entity/brand/acme", Title: "Acme", PageType: "entity", EntityNames: []string{"Acme"}}
	concept := common.WikiPageCandidate{Slug: "concept/acme", Title: "Acme", PageType: "concept", Score: 0.99}
	other := common.WikiPageCandidate{Slug: "entity/other/acme-depot", Title: "Acme depot", PageType: "entity", Score: 0.98}
	untyped := common.WikiPageCandidate{Slug: "entity/acme-inc", Title: "Acme Inc", PageType: "entity", Score: 0.97}
	brand := common.WikiPageCandidate{Slug: "entity/brand/acme-corp", Title: "Acme Corp", PageType: "entity", Score: 0.96}
	for _, tc := range []struct {
		scope string
		cands []common.WikiPageCandidate
		want  string
	}{
		{"all", []common.WikiPageCandidate{concept, other, untyped, brand}, concept.Slug},
		{"entities", []common.WikiPageCandidate{concept, other, untyped, brand}, other.Slug},
		{"configured_entities", []common.WikiPageCandidate{concept, other, untyped, brand}, brand.Slug},
		{"configured_entities", []common.WikiPageCandidate{concept, other, untyped}, ""},
	} {
		selection, err := newWikiPageSelection(brandWikiConfig(tc.scope, "brand"))
		if err != nil {
			t.Fatal(err)
		}
		p := &wikiPipeline{
			ctx: t.Context(), tenantID: "t1", datasetID: "kb1", pageSelection: selection,
			deps: common.Deps{WikiPages: wikiStoreStub{similar: tc.cands}},
		}
		got, err := p.reconcilePlanPage(page, []float32{1, 0})
		if err != nil {
			t.Fatal(err)
		}
		slug := ""
		if got != nil {
			slug = got.Slug
		}
		if slug != tc.want {
			t.Errorf("%s: matched %q, want %q", tc.scope, slug, tc.want)
		}
	}
}

func TestWikiPageScopeIgnoredInTopicMode(t *testing.T) {
	p := &wikiPipeline{param: common.Param{Plan: true}}
	if p.wikiMode() != "topic" || p.pageSelection.restricted() {
		t.Fatal("topic mode must not restrict pages")
	}
	// An entity-only setting left in a topic template must not fail the compile.
	_, err := runPageScope(t, &pageScopeChat{}, &memoryWikiMapVersionStore{}, true, brandWikiConfig("configured_entities"))
	if err != nil && strings.Contains(err.Error(), "page_scope") {
		t.Fatalf("topic mode read the page scope: %v", err)
	}
}
