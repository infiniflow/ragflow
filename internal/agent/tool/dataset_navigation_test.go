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

package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/permission"
	"ragflow/internal/service/nav"
)

// navRoutingFake is a nav.NavService that records Search calls (topic) and
// returns a controlled doc list, so a test can assert the router actually
// queries by topic rather than walking arbitrary clusters.
type navRoutingFake struct {
	mu       sync.Mutex
	searched []string   // topics passed to Search
	scopes   [][]string // doc scopes passed to Search
	hits     []nav.NavHit
	clusters []nav.NavNode
	children map[string][]nav.NavNode
}

func (f *navRoutingFake) UpsertDoc(context.Context, nav.UpsertDocInput) error { return nil }
func (f *navRoutingFake) RemoveDoc(context.Context, string, string, string) error {
	return nil
}
func (f *navRoutingFake) Search(_ context.Context, _, _ string, query string, _ []float32, docScope []string, _ int) ([]nav.NavHit, error) {
	f.mu.Lock()
	f.searched = append(f.searched, query)
	f.scopes = append(f.scopes, append([]string(nil), docScope...))
	f.mu.Unlock()
	return f.hits, nil
}
func (f *navRoutingFake) EncodeQueryVector(context.Context, string, string) []float64 {
	return nil
}
func (f *navRoutingFake) ListClusters(context.Context, string, string, string, int, int) ([]nav.NavNode, int64, error) {
	return f.clusters, int64(len(f.clusters)), nil
}
func (f *navRoutingFake) ListChildren(_ context.Context, _, _, name, _ string, _, _ int) ([]nav.NavNode, int64, error) {
	return f.children[name], int64(len(f.children[name])), nil
}
func (f *navRoutingFake) SummariesByDocIDs(context.Context, string, string, []string) map[string]string {
	return map[string]string{}
}
func (f *navRoutingFake) searchedTopics() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.searched...)
}

func (f *navRoutingFake) searchedScopes() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([][]string, len(f.scopes))
	copy(out, f.scopes)
	return out
}

type navigationProbe struct {
	navRoutingFake
	call func(string) error
}

func (p *navigationProbe) Search(_ context.Context, _, datasetID, _ string, _ []float32, _ []string, _ int) ([]nav.NavHit, error) {
	if err := p.call("search " + datasetID); err != nil {
		return nil, err
	}
	return p.hits, nil
}

func (p *navigationProbe) ListClusters(context.Context, string, string, string, int, int) ([]nav.NavNode, int64, error) {
	if err := p.call("clusters"); err != nil {
		return nil, 0, err
	}
	return []nav.NavNode{{Name: "first"}, {Name: "second"}}, 2, nil
}

func (p *navigationProbe) ListChildren(context.Context, string, string, string, string, int, int) ([]nav.NavNode, int64, error) {
	return nil, 0, p.call("children")
}

type navigationRecall func() ([]RetrievalChunk, error)

func (recall navigationRecall) Search(context.Context, *gorm.DB, RetrievalRequest) ([]RetrievalChunk, error) {
	return recall()
}

func TestDatasetNavigation_CallerCancellation(t *testing.T) {
	for _, stage := range []string{"expired deadline", "search kb1", "search kb2", "partial", "recall", "recall with hits", "clusters", "children"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(navTestContext(t))
			defer cancel()
			wantErr := context.Canceled
			if stage == "expired deadline" {
				expired, stop := context.WithTimeout(ctx, 0)
				defer stop()
				ctx = expired
				wantErr = context.DeadlineExceeded
			}

			cancelAt := stage
			probe := &navigationProbe{call: func(name string) error {
				if ctx.Err() != nil {
					t.Errorf("called %s after %v", name, ctx.Err())
					return ctx.Err()
				}
				if name == cancelAt {
					cancel()
				}
				return ctx.Err()
			}}
			if stage == "partial" {
				cancelAt = "search kb2"
				probe.hits = []nav.NavHit{{DocID: "first"}}
			}
			defer nav.SetNavService(nav.GetNavService())
			nav.SetNavService(probe)
			defer SetRetrievalService(GetRetrievalService())
			SetRetrievalService(navigationRecall(func() ([]RetrievalChunk, error) {
				if err := probe.call("recall"); err != nil {
					return nil, err
				}
				if stage == "recall with hits" {
					cancel()
					return []RetrievalChunk{{DocumentID: "late"}}, nil
				}
				return nil, nil
			}))

			out, err := NewDatasetNavigationByTree().InvokableRun(ctx, `{"topic":"travel","dataset_ids":["kb1","kb2"]}`)
			if !errors.Is(err, wantErr) || out != "" {
				t.Fatalf("InvokableRun = (%q, %v), want empty output and %v", out, err, wantErr)
			}
		})
	}
}

func TestDatasetNavigation_BackendErrorAllowsRecall(t *testing.T) {
	for _, backendErr := range []error{errors.New("backend unavailable"), context.DeadlineExceeded} {
		t.Run(backendErr.Error(), func(t *testing.T) {
			defer nav.SetNavService(nav.GetNavService())
			nav.SetNavService(&navigationProbe{call: func(string) error { return backendErr }})
			defer SetRetrievalService(GetRetrievalService())
			SetRetrievalService(staticRetrievalService{chunks: []RetrievalChunk{{DocumentID: "recalled"}}})

			out, err := NewDatasetNavigationByTree().InvokableRun(navTestContext(t), `{"topic":"travel","dataset_ids":["kb1"]}`)
			if err != nil {
				t.Fatal(err)
			}
			if docs := decodeNavDocs(t, out); len(docs) != 1 || docs[0] != "recalled" {
				t.Fatalf("docs = %v, want [recalled]", docs)
			}
		})
	}
}

// TestDatasetNavigation_UsesTopicRouting asserts the router queries the nav tree
// with the topic (semantic search), rather than blindly walking clusters and
// returning arbitrary doc ids.
func TestDatasetNavigation_UsesTopicRouting(t *testing.T) {
	fake := &navRoutingFake{
		hits: []nav.NavHit{
			{Type: "nav_doc", DocID: "d1", Name: "rocket"},
			{Type: "nav_doc", DocID: "d2", Name: "engine"},
		},
	}
	prev := nav.GetNavService()
	nav.SetNavService(fake)
	defer func() { nav.SetNavService(prev) }()

	state := runtime.NewCanvasState("run-1", "task-1")
	state.Sys["tenant_id"] = "tenant-1"
	ctx := runtime.WithState(t.Context(), state)

	tool := NewDatasetNavigationByTree()
	out, err := tool.InvokableRun(ctx, `{"topic":"rocket propulsion","keywords":"engine","dataset_ids":["kb1"]}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	// The topic (plus keywords) must have been used as the Search query.
	topics := fake.searchedTopics()
	if len(topics) == 0 {
		t.Fatal("Search was never called; router must route by topic")
	}
	if topics[0] != "rocket propulsion engine" {
		t.Errorf("search query = %q, want topic+keywords", topics[0])
	}
	// The returned docs come from the relevant hits, not arbitrary walk.
	if !containsStr(out, "d1") || !containsStr(out, "d2") {
		t.Errorf("routed docs missing hits: %s", out)
	}
}

// TestCanvasDatasetIDs_MultiKB asserts all explicit dataset ids are preserved
// (a multi-KB session must not collapse to the first KB).
func TestCanvasDatasetIDs_MultiKB(t *testing.T) {
	ids := canvasDatasetIDs(t.Context(), []string{"kb1", "kb2", "kb3"})
	if len(ids) != 3 || ids[0] != "kb1" || ids[1] != "kb2" || ids[2] != "kb3" {
		t.Errorf("canvasDatasetIDs = %v, want all three KBs", ids)
	}
}

// TestDatasetNavigation_MultiKB asserts the router searches EVERY bound dataset
// (not just the first), so docs in other KBs stay reachable.
func TestDatasetNavigation_MultiKB(t *testing.T) {
	fake := &navRoutingFake{hits: []nav.NavHit{{Type: "nav_doc", DocID: "d1", Name: "topic"}}}
	prev := nav.GetNavService()
	nav.SetNavService(fake)
	defer func() { nav.SetNavService(prev) }()

	state := runtime.NewCanvasState("run-1", "task-1")
	state.Sys["tenant_id"] = "tenant-1"
	ctx := runtime.WithState(t.Context(), state)

	tool := NewDatasetNavigationByTree()
	_, err := tool.InvokableRun(ctx, `{"topic":"X","dataset_ids":["kb1","kb2","kb3"]}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	// Search must have been called once per dataset (3 calls), not collapsed to
	// the first KB.
	if got := len(fake.searchedTopics()); got != 3 {
		t.Errorf("Search called %d times, want 3 (once per dataset)", got)
	}
}

// TestCanvasDatasetIDs_DedupEmpty asserts empty ids are dropped.
func TestCanvasDatasetIDs_DedupEmpty(t *testing.T) {
	ids := canvasDatasetIDs(t.Context(), []string{"kb1", "", "kb2"})
	if len(ids) != 2 || ids[0] != "kb1" || ids[1] != "kb2" {
		t.Errorf("canvasDatasetIDs = %v, want [kb1 kb2]", ids)
	}
}

func navTestContext(t *testing.T) context.Context {
	t.Helper()
	state := runtime.NewCanvasState("run-1", "task-1")
	state.Sys["tenant_id"] = "tenant-1"
	return runtime.WithState(t.Context(), state)
}

func decodeNavDocs(t *testing.T, out string) []string {
	t.Helper()
	var res struct {
		Docs []string `json:"docs"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("unmarshal result %q: %v", out, err)
	}
	return res.Docs
}

// TestDatasetNavigation_HonorsDocScope pins that a supplied doc_scope reaches the
// nav service AND filters the routed result: Python's dataset_navigation_by_tree
// threads tools.scoped_doc_ids(doc_scope), so an out-of-scope document must never
// come back from a scoped request.
func TestDatasetNavigation_HonorsDocScope(t *testing.T) {
	fake := &navRoutingFake{hits: []nav.NavHit{
		{Type: nav.TypeNavDoc, DocID: "d1", Name: "in scope"},
		{Type: nav.TypeNavDoc, DocID: "out", Name: "out of scope"},
	}}
	prev := nav.GetNavService()
	nav.SetNavService(fake)
	defer func() { nav.SetNavService(prev) }()

	tool := NewDatasetNavigationByTree()
	out, err := tool.InvokableRun(navTestContext(t), `{"topic":"X","dataset_ids":["kb1"],"doc_scope":["d1"]}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	scopes := fake.searchedScopes()
	if len(scopes) != 1 || len(scopes[0]) != 1 || scopes[0][0] != "d1" {
		t.Fatalf("doc scope not forwarded to Search: %v", scopes)
	}
	if docs := decodeNavDocs(t, out); len(docs) != 1 || docs[0] != "d1" {
		t.Errorf("docs = %v, want only the in-scope d1", docs)
	}
}

// TestDatasetNavigation_DocScopeFiltersClusterFallback pins the fallback half:
// when semantic routing finds nothing, the cluster walk must still not surface
// out-of-scope documents (ListClusters/ListChildren take no scope, so the tool
// filters the leaves itself — standing in for Python's _content_recall_docs).
func TestDatasetNavigation_DocScopeFiltersClusterFallback(t *testing.T) {
	fake := &navRoutingFake{
		clusters: []nav.NavNode{{Name: "c1"}},
		children: map[string][]nav.NavNode{
			"c1": {{DocID: "d1"}, {DocID: "out"}},
		},
	}
	prev := nav.GetNavService()
	nav.SetNavService(fake)
	defer func() { nav.SetNavService(prev) }()

	tool := NewDatasetNavigationByTree()
	out, err := tool.InvokableRun(navTestContext(t), `{"topic":"X","dataset_ids":["kb1"],"doc_scope":["d1"]}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if docs := decodeNavDocs(t, out); len(docs) != 1 || docs[0] != "d1" {
		t.Errorf("fallback docs = %v, want only the in-scope d1", docs)
	}
}

// TestDatasetNavigation_RecallFallbackDisablesDenseFallback pins the agentic
// half of the split on the content-recall tier: when the nav tree routes
// nothing the tool recalls by chunk content, and the model reads those chunks
// as evidence, so no dense-only rescue there either.
func TestDatasetNavigation_RecallFallbackDisablesDenseFallback(t *testing.T) {
	fake := &navRoutingFake{}
	prevNav := nav.GetNavService()
	nav.SetNavService(fake)
	defer func() { nav.SetNavService(prevNav) }()

	prevSvc := GetRetrievalService()
	svc := &capturingRetrievalService{}
	SetRetrievalService(svc)
	defer func() { SetRetrievalService(prevSvc) }()

	tool := NewDatasetNavigationByTree()
	if _, err := tool.InvokableRun(navTestContext(t), `{"topic":"X","dataset_ids":["kb1"]}`); err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if svc.req.Query == "" {
		t.Fatal("content-recall tier was not exercised: the tool never reached the retrieval service")
	}
	if svc.req.AllowDenseFallback == nil || *svc.req.AllowDenseFallback {
		t.Fatal("dataset navigation is agentic and must disable the dense fallback")
	}
}

// TestDatasetNavigation_BlankRequestScopeFallsBackToDefaults pins that a blank
// request value cannot DISABLE the configured default scope: [" "] has a
// non-zero length, so it suppressed the default and then compacted to an empty
// scope, which inScope()/ns.Search read as "unscoped" — the tool returned
// documents the default scope excludes.
func TestDatasetNavigation_BlankRequestScopeFallsBackToDefaults(t *testing.T) {
	fake := &navRoutingFake{hits: []nav.NavHit{
		{Type: nav.TypeNavDoc, DocID: "d1", Name: "in scope"},
		{Type: nav.TypeNavDoc, DocID: "out", Name: "out of scope"},
	}}
	prev := nav.GetNavService()
	nav.SetNavService(fake)
	defer func() { nav.SetNavService(prev) }()

	tool := NewDatasetNavigationByTreeWithDefaults(datasetNavigationArgs{DocScope: []string{"d1"}})
	out, err := tool.InvokableRun(navTestContext(t), `{"topic":"X","dataset_ids":["kb1"],"doc_scope":[" "]}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	scopes := fake.searchedScopes()
	if len(scopes) != 1 || len(scopes[0]) != 1 || scopes[0][0] != "d1" {
		t.Fatalf("doc scope forwarded to Search = %v, want the configured default [d1]", scopes)
	}
	if docs := decodeNavDocs(t, out); len(docs) != 1 || docs[0] != "d1" {
		t.Errorf("docs = %v, want only the in-scope d1 (a blank request value must not disable the default scope)", docs)
	}
}

// TestDatasetNavigation_MaxDocsCannotExceedCap pins the ceiling on the
// doc-count budget: the model's argument JSON is not schema-validated, so a
// max_docs above the cap must be clamped down to it, while a smaller value still
// narrows the result.
func TestDatasetNavigation_MaxDocsCannotExceedCap(t *testing.T) {
	hits := make([]nav.NavHit, 0, 20)
	for i := 0; i < 20; i++ {
		hits = append(hits, nav.NavHit{Type: nav.TypeNavDoc, DocID: fmt.Sprintf("d%02d", i)})
	}
	cases := []struct {
		name string
		args string
		want int
	}{
		{"above the cap", `{"topic":"X","dataset_ids":["kb1"],"max_docs":5000}`, datasetNavigationDefaultMaxDocs},
		{"below the cap", `{"topic":"X","dataset_ids":["kb1"],"max_docs":2}`, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &navRoutingFake{hits: hits}
			prev := nav.GetNavService()
			nav.SetNavService(fake)
			defer func() { nav.SetNavService(prev) }()

			tool := NewDatasetNavigationByTree()
			out, err := tool.InvokableRun(navTestContext(t), tc.args)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			if docs := decodeNavDocs(t, out); len(docs) != tc.want {
				t.Errorf("docs = %d, want %d", len(docs), tc.want)
			}
		})
	}
}

func TestCanvasTenantID_FromCanvasState(t *testing.T) {
	state := runtime.NewCanvasState("run-1", "task-1")
	state.SeedIdentity("user-1", "canvas-tenant")
	ctx := runtime.WithState(permission.WithIdentity(t.Context(), "user-1", "active-tenant"), state)
	if got := canvasTenantID(ctx); got != "canvas-tenant" {
		t.Errorf("canvasTenantID = %q, want canvas tenant canvas-tenant", got)
	}

	ctx = permission.WithIdentity(t.Context(), "user-1", "active-tenant")
	if got := canvasTenantID(ctx); got != "active-tenant" {
		t.Errorf("canvasTenantID = %q, want permission tenant without canvas state", got)
	}

	if got := canvasTenantID(t.Context()); got != "" {
		t.Errorf("canvasTenantID = %q, want empty without tenant context", got)
	}
}

func TestDatasetNavigationRequiresTenantContext(t *testing.T) {
	service := &navRoutingFake{}
	previous := nav.GetNavService()
	nav.SetNavService(service)
	t.Cleanup(func() { nav.SetNavService(previous) })

	state := runtime.NewCanvasState("run-1", "session-1")
	state.SeedIdentity("user-1", "")
	ctx := runtime.WithState(t.Context(), state)
	out, err := NewDatasetNavigationByTree().InvokableRun(ctx, `{"topic":"hello","dataset_ids":["kb-1"]}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	var result datasetNavigationResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("decode result: %v", err)
	}
	if !result.NotFound || result.Error != "dataset navigation requires a tenant and dataset context" {
		t.Errorf("result = %s, want missing tenant context", out)
	}
	if topics := service.searchedTopics(); len(topics) != 0 {
		t.Errorf("searched topics = %v, want no search without tenant context", topics)
	}
}

func containsStr(s, sub string) bool {
	return len(s) > 0 && len(sub) > 0 && (s == sub || containsSub(s, sub))
}

func containsSub(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
