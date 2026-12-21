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

package datasetartifact

import (
	"context"
	"reflect"
	"testing"

	"ragflow/internal/engine/types"
	"ragflow/internal/service/nav"
)

// presenceGroupEngine answers every readable-source-group probe with one
// document, gated by the filters the presence service is expected to send.
type presenceGroupEngine struct {
	fakeChatDocEngine
	requests       []types.ChunkGroupRequest
	wiki           bool
	structureKinds map[string]bool
}

func (e *presenceGroupEngine) GroupChunks(_ context.Context, req types.ChunkGroupRequest, visit types.ChunkGroupVisitor) error {
	e.requests = append(e.requests, req)
	switch {
	case presenceFilterValue(req.Filter, "type_kwd") == CompileKwdWikiPage:
		if !e.wiki {
			return nil
		}
	default:
		kind := presenceFilterValue(req.Filter, "compile_kwd")
		if !e.structureKinds[kind] {
			return nil
		}
	}
	return visit(types.ChunkGroup{
		Fields: map[string]any{"source_doc_ids": []string{"doc-1"}},
		Count:  1,
	})
}

func presenceFilterValue(filter map[string]any, key string) string {
	raw, ok := filter[key]
	if !ok {
		return ""
	}
	switch value := raw.(type) {
	case string:
		return value
	case []string:
		if len(value) > 0 {
			return value[0]
		}
	}
	return ""
}

// presenceNavService answers the navigation probe without an engine.
type presenceNavService struct {
	total int64
}

func (presenceNavService) UpsertDoc(context.Context, nav.UpsertDocInput) error { return nil }
func (presenceNavService) RemoveDoc(context.Context, string, string, string) error {
	return nil
}
func (presenceNavService) Search(context.Context, string, string, string, []float32, []string, int) ([]nav.NavHit, error) {
	return nil, nil
}
func (presenceNavService) EncodeQueryVector(context.Context, string, string) []float64 {
	return nil
}
func (n presenceNavService) ListClusters(context.Context, string, string, string, int, int) ([]nav.NavNode, int64, error) {
	return nil, n.total, nil
}
func (presenceNavService) ListChildren(context.Context, string, string, string, string, int, int) ([]nav.NavNode, int64, error) {
	return nil, 0, nil
}
func (presenceNavService) SummariesByDocIDs(context.Context, string, string, []string) map[string]string {
	return nil
}

func usePresenceNav(t *testing.T, total int64) {
	t.Helper()
	previous := nav.GetNavService()
	nav.SetNavService(presenceNavService{total: total})
	t.Cleanup(func() {
		nav.SetNavService(previous)
	})
}

func presenceAll(groups [][]string, visible bool) ([]bool, error) {
	out := make([]bool, len(groups))
	for i := range out {
		out[i] = visible
	}
	return out, nil
}

func TestCompilationPresenceReportsVisibleArtifacts(t *testing.T) {
	eng := &presenceGroupEngine{
		wiki:           true,
		structureKinds: map[string]bool{"graph": true},
	}
	svc := NewWithEngine(eng)
	usePresenceNav(t, 3)

	presence, err := svc.CompilationPresence(t.Context(), "tenant", "kb", func(groups [][]string) ([]bool, error) {
		return presenceAll(groups, true)
	})
	if err != nil {
		t.Fatalf("CompilationPresence() error = %v", err)
	}
	for kind, want := range map[string]bool{
		"wiki":     true,
		"tree":     true,
		"graph":    true,
		"mindmap":  false,
		"ontology": false,
	} {
		if presence[kind] != want {
			t.Errorf("presence[%q] = %t, want %t", kind, presence[kind], want)
		}
	}
	// Enterprise builds add structure kinds (currently timeline) to the map;
	// none of them has a row here.
	for kind := range additionalDatasetStructureKinds {
		if presence[kind] {
			t.Errorf("presence[%q] = true, want false", kind)
		}
	}
}

func TestCompilationPresenceHonorsSourceAccess(t *testing.T) {
	eng := &presenceGroupEngine{
		wiki:           true,
		structureKinds: map[string]bool{"graph": true},
	}
	svc := NewWithEngine(eng)
	usePresenceNav(t, 1)

	presence, err := svc.CompilationPresence(t.Context(), "tenant", "kb", func(groups [][]string) ([]bool, error) {
		return presenceAll(groups, false)
	})
	if err != nil {
		t.Fatalf("CompilationPresence() error = %v", err)
	}
	if presence["wiki"] || presence["graph"] {
		t.Errorf("unreadable rows surfaced: %#v", presence)
	}
	// Navigation has no document-level filter in its list, so the tree stays.
	if !presence["tree"] {
		t.Errorf("presence[tree] = false, want true")
	}
}

func TestCompilationPresenceProbesMatchViewFilters(t *testing.T) {
	eng := &presenceGroupEngine{
		wiki:           true,
		structureKinds: map[string]bool{"graph": true, "mind_map": true, "ontology": true},
	}
	svc := NewWithEngine(eng)
	usePresenceNav(t, 1)

	if _, err := svc.CompilationPresence(t.Context(), "tenant", "kb", func(groups [][]string) ([]bool, error) {
		return presenceAll(groups, true)
	}); err != nil {
		t.Fatalf("CompilationPresence() error = %v", err)
	}

	var wikiReq, graphReq, mindmapReq, ontologyReq *types.ChunkGroupRequest
	for i := range eng.requests {
		req := &eng.requests[i]
		switch presenceFilterValue(req.Filter, "type_kwd") {
		case CompileKwdWikiPage:
			wikiReq = req
		default:
			switch presenceFilterValue(req.Filter, "compile_kwd") {
			case "graph":
				graphReq = req
			case "mind_map":
				mindmapReq = req
			case "ontology":
				ontologyReq = req
			}
		}
	}

	if wikiReq == nil {
		t.Fatal("no wiki presence probe")
	}
	if !reflect.DeepEqual(wikiReq.Fields, []string{"source_doc_ids"}) ||
		!reflect.DeepEqual(wikiReq.Filter, map[string]any{"type_kwd": []string{CompileKwdWikiPage}, "available_int": 1}) {
		t.Errorf("wiki probe = %#v", wikiReq)
	}
	wantStructureFilter := func(kind string) map[string]any {
		return map[string]any{
			"knowledge_graph_kwd": []string{"entity"},
			"scope_kwd":           []string{"dataset"},
			"compile_kwd":         []string{kind},
		}
	}
	if graphReq == nil || !reflect.DeepEqual(graphReq.Filter, wantStructureFilter("graph")) {
		t.Errorf("graph probe = %#v", graphReq)
	}
	if mindmapReq == nil || !reflect.DeepEqual(mindmapReq.Filter, wantStructureFilter("mind_map")) {
		t.Errorf("mind map probe = %#v", mindmapReq)
	}
	if ontologyReq == nil || !reflect.DeepEqual(ontologyReq.Filter, wantStructureFilter("ontology")) {
		t.Errorf("ontology probe = %#v", ontologyReq)
	}
}
