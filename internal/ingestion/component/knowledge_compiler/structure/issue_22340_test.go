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

package structure

import (
	"context"
	"strings"
	"testing"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// TestIssue22340_UnwrapItems verifies that unwrapItems supports LLM responses
// that place entities/relations under "relationships", "relations", "edges",
// or raw string arrays instead of strictly requiring "items".
func TestIssue22340_UnwrapItems(t *testing.T) {
	// 1. "relationships" key
	rawRel := map[string]any{
		"relationships": []any{
			map[string]any{
				"from_entity": "WO-001",
				"relation":    "repairs",
				"to_entity":   "Pump-001",
			},
			map[string]any{
				"from_entity": "Pump-001",
				"relation":    "uses",
				"to_entity":   "Bearing-001",
			},
		},
	}
	rels := unwrapItems(rawRel, relationItemFallbackKeys...)
	if len(rels) != 2 {
		t.Fatalf("unwrapItems(relationships): got %d items, want 2", len(rels))
	}
	if rels[0]["from_entity"] != "WO-001" || rels[0]["to_entity"] != "Pump-001" {
		t.Errorf("unwrapItems(relationships) item 0: got %#v", rels[0])
	}

	// 2. "entities" key as string list
	rawEnt := map[string]any{
		"entities": []any{"WO-001", "Pump-001", "Bearing-001"},
	}
	ents := unwrapItems(rawEnt, entityItemFallbackKeys...)
	if len(ents) != 3 {
		t.Fatalf("unwrapItems(entities string slice): got %d items, want 3", len(ents))
	}
	if ents[0]["name"] != "WO-001" || ents[1]["name"] != "Pump-001" || ents[2]["name"] != "Bearing-001" {
		t.Errorf("unwrapItems(entities string slice): got %#v", ents)
	}

	// 3. "edges" key
	rawEdges := map[string]any{
		"edges": []any{
			map[string]any{"source": "A", "target": "B", "type": "connects"},
		},
	}
	edges := unwrapItems(rawEdges, relationItemFallbackKeys...)
	if len(edges) != 1 || edges[0]["source"] != "A" {
		t.Fatalf("unwrapItems(edges): got %#v", edges)
	}

	// 4. Diagnostic arrays (e.g. warnings, errors) must NOT be converted to entities
	rawDiag := map[string]any{
		"items":    []any{},
		"warnings": []any{"No entities found in batch"},
	}
	if diag := unwrapItems(rawDiag, entityItemFallbackKeys...); len(diag) != 0 {
		t.Fatalf("unwrapItems(diagnostic array): expected nil/empty, got %#v", diag)
	}

	// 5. Combined {"entities": [...], "relations": [...]} payload must stay stage-isolated
	combined := map[string]any{
		"entities": []any{
			map[string]any{"name": "Alpha", "type": "System"},
		},
		"relations": []any{
			map[string]any{"id": "rel-1", "source": "Alpha", "target": "Beta", "type": "uses"},
		},
	}
	gotEnts := unwrapItems(combined, entityItemFallbackKeys...)
	if len(gotEnts) != 1 || gotEnts[0]["name"] != "Alpha" {
		t.Fatalf("entity stage consumed wrong key from combined payload: got %#v", gotEnts)
	}
	gotRels := unwrapItems(combined, relationItemFallbackKeys...)
	if len(gotRels) != 1 || gotRels[0]["id"] != "rel-1" {
		t.Fatalf("relation stage consumed wrong key from combined payload: got %#v", gotRels)
	}
}

// TestIssue22340_EndpointAndTypeAliases verifies that relationEndpoint and relationType
// resolve common NLP and LLM field names like from_entity, to_entity, relation, etc.
func TestIssue22340_EndpointAndTypeAliases(t *testing.T) {
	payload := map[string]any{
		"from_entity": "WO-001",
		"to_entity":   "Pump-001",
		"relation":    "repairs",
	}

	from := relationEndpoint(payload, "", "source", "src", "from", "from_entity", "source_entity", "head", "start", "subject", "origin")
	if from != "WO-001" {
		t.Errorf("relationEndpoint from_entity: got %q, want \"WO-001\"", from)
	}

	to := relationEndpoint(payload, "", "target", "tgt", "to", "to_entity", "target_entity", "tail", "end", "object", "destination")
	if to != "Pump-001" {
		t.Errorf("relationEndpoint to_entity: got %q, want \"Pump-001\"", to)
	}

	typ := relationType(payload)
	if typ != "repairs" {
		t.Errorf("relationType relation: got %q, want \"repairs\"", typ)
	}
}

// issue22340MockChat simulates an LLM that returns custom relationships JSON
// as reported in issue #22340.
type issue22340MockChat struct{}

func (m *issue22340MockChat) Chat(_ context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	if strings.Contains(req.SystemPrompt, "## Known Entities:") {
		// Relation extraction returns "relationships" array with from_entity / to_entity
		return &common.ChatResponse{
			Content: `{
				"relationships": [
					{
						"from_entity": "WO-001",
						"relation": "repairs",
						"to_entity": "Pump-001"
					},
					{
						"from_entity": "Pump-001",
						"relation": "uses",
						"to_entity": "Bearing-001"
					}
				]
			}`,
		}, nil
	}
	// Entity extraction returns entities
	return &common.ChatResponse{
		Content: `{
			"items": [
				{"name": "WO-001", "type": "work_order"},
				{"name": "Pump-001", "type": "equipment"},
				{"name": "Bearing-001", "type": "spare_part"}
			]
		}`,
	}, nil
}

// TestIssue22340_EndToEndRelationExtraction verifies that extracted relations
// reference the entities emitted by the same compiler.
func TestIssue22340_EndToEndRelationExtraction(t *testing.T) {
	ctx := context.Background()
	deps := common.Deps{
		Chat:     &issue22340MockChat{},
		Embed:    constEmbedder{dim: 4},
		TenantID: "tenant-1",
	}
	cfg := CompileConfig{
		LLMID:    "test-llm",
		Type:     TypeHypergraph,
		TenantID: "tenant-1",
		DocID:    "doc-1",
		Variant:  common.VariantStructure,
		ParserConfig: map[string]any{
			"kind": "knowledge_graph",
			"entity": map[string]any{
				"fields": []any{
					map[string]any{"type": "equipment"},
					map[string]any{"type": "work_order"},
					map[string]any{"type": "spare_part"},
				},
			},
			"relation": map[string]any{
				"fields": []any{
					map[string]any{"type": "repairs"},
					map[string]any{"type": "uses"},
				},
			},
		},
	}

	nodePrompt, edgePromptTmpl := HypergraphPrompts(cfg.ParserConfig, "en")
	nodes, edges, err := extractHypergraph(ctx, deps, cfg, nodePrompt, edgePromptTmpl, "WO-001 repairs Pump-001 using Bearing-001")
	if err != nil {
		t.Fatalf("extractHypergraph: %v", err)
	}

	if len(nodes) != 3 {
		t.Fatalf("extractHypergraph nodes: got %d, want 3", len(nodes))
	}
	if len(edges) != 2 {
		t.Fatalf("extractHypergraph edges: got %d, want 2 (bug was returning 0)", len(edges))
	}

	rows, err := buildRows(ctx, deps, cfg, nodes, edges, []string{"c1"})
	if err != nil {
		t.Fatalf("buildRows: %v", err)
	}

	var relationRows []common.Product
	var entityRows []common.Product
	for _, r := range rows {
		switch r.Meta["kind"] {
		case "relation":
			relationRows = append(relationRows, r)
		case "entity":
			entityRows = append(entityRows, r)
		}
	}

	if len(entityRows) != 3 {
		t.Fatalf("entity rows: got %d, want 3", len(entityRows))
	}
	if len(relationRows) != 2 {
		t.Fatalf("relation rows: got %d, want 2", len(relationRows))
	}

	// Verify relation metadata endpoints are populated
	if relationRows[0].Meta["from"] != "WO-001" || relationRows[0].Meta["to"] != "Pump-001" {
		t.Errorf("relation 0 meta endpoints: got from=%v to=%v", relationRows[0].Meta["from"], relationRows[0].Meta["to"])
	}
	if relationRows[0].Meta["relation_type"] != "repairs" {
		t.Errorf("relation 0 relation_type: got %v, want repairs", relationRows[0].Meta["relation_type"])
	}

	assertRelationEndpoints(t, entityRows, relationRows)
}

func assertRelationEndpoints(t *testing.T, entityRows, relationRows []common.Product) {
	t.Helper()
	names := make(map[string]bool)
	for _, row := range entityRows {
		names[common.MetaString(row.Meta, "name")] = true
	}
	for _, row := range relationRows {
		for _, side := range []string{"from", "to"} {
			if name := common.MetaString(row.Meta, side); name == "" || !names[name] {
				t.Errorf("unresolved %s endpoint %q in %v", side, name, row.Meta)
			}
		}
	}
}

// TestIssue22340_EntityAliasPopulatesKnown verifies that when entities are returned
// with alias fields like entity_name or entity, extractHypergraph still populates
// known nodes and does not skip relation extraction.
func TestIssue22340_EntityAliasPopulatesKnown(t *testing.T) {
	ctx := context.Background()
	chat := &issue22340EntityAliasChat{}
	deps := common.Deps{
		Chat:     chat,
		Embed:    constEmbedder{dim: 4},
		TenantID: "t1",
	}
	cfg := CompileConfig{
		LLMID:    "test-llm",
		Type:     TypeHypergraph,
		TenantID: "t1",
		DocID:    "d1",
		Variant:  common.VariantStructure,
		ParserConfig: map[string]any{
			"kind": "knowledge_graph",
			"entity": map[string]any{
				"fields": []any{map[string]any{"type": "equipment"}},
			},
			"relation": map[string]any{
				"fields": []any{map[string]any{"type": "repairs"}},
			},
		},
	}
	nodePrompt, edgePromptTmpl := HypergraphPrompts(cfg.ParserConfig, "en")
	nodes, edges, err := extractHypergraph(ctx, deps, cfg, nodePrompt, edgePromptTmpl, "test text")
	if err != nil {
		t.Fatalf("extractHypergraph: %v", err)
	}
	if len(nodes) != 2 {
		t.Fatalf("nodes: got %d, want 2", len(nodes))
	}
	if len(edges) != 1 {
		t.Fatalf("edges: got %d, want 1 (known entities resolution failed)", len(edges))
	}
}

type issue22340EntityAliasChat struct{}

func (m *issue22340EntityAliasChat) Chat(_ context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	if strings.Contains(req.SystemPrompt, "## Known Entities:") {
		return &common.ChatResponse{
			Content: `{"items": [{"from_entity": "Pump-001", "to_entity": "Bearing-001", "relation": "uses"}]}`,
		}, nil
	}
	// Return entity with entity_name alias
	return &common.ChatResponse{
		Content: `{"items": [{"entity_name": "Pump-001", "type": "equipment"}, {"entity_name": "Bearing-001", "type": "spare_part"}]}`,
	}, nil
}

// TestIssue22340_MergeInvariantsAndRefreshMeta verifies that applyMergeInvariants and
// refreshMetaFromPayload correctly protect and resolve endpoint aliases across merges.
func TestIssue22340_MergeInvariantsAndRefreshMeta(t *testing.T) {
	existing := common.Product{
		Meta: map[string]any{
			"kind": "relation",
			"from": "Pump-001",
			"to":   "Bearing-001",
		},
		Content: `{"from_entity": "Pump-001", "to_entity": "Bearing-001", "relation": "uses"}`,
	}
	mergedPayload := map[string]any{
		"source":      "Pump-002",
		"from_entity": "Pump-002",
		"to_entity":   "Bearing-002",
		"relation":    "uses_new",
	}
	protected := applyMergeInvariants(existing, mergedPayload)
	if protected["from_entity"] != "Pump-001" || protected["source"] != "Pump-001" || protected["to_entity"] != "Bearing-001" {
		t.Errorf("applyMergeInvariants failed to protect endpoints: %#v", protected)
	}

	meta := map[string]any{"kind": "relation"}
	refreshMetaFromPayload(meta, "relation", protected)
	if meta["from"] != "Pump-001" || meta["to"] != "Bearing-001" {
		t.Errorf("refreshMetaFromPayload failed to refresh endpoints: %#v", meta)
	}
	if meta["relation_type"] != "uses_new" {
		t.Errorf("refreshMetaFromPayload relation_type: got %v, want uses_new", meta["relation_type"])
	}

	// 2. Merged payload omits both endpoints entirely (only relation and description).
	// Invariants must restore canonical "source" and "target".
	omittedPayload := map[string]any{
		"relation":    "uses_omitted",
		"description": "merged description",
	}
	restored := applyMergeInvariants(existing, omittedPayload)
	if restored["source"] != "Pump-001" || restored["target"] != "Bearing-001" {
		t.Errorf("applyMergeInvariants failed to restore omitted endpoints: %#v", restored)
	}

	metaOmitted := map[string]any{"kind": "relation"}
	refreshMetaFromPayload(metaOmitted, "relation", restored)
	if metaOmitted["from"] != "Pump-001" || metaOmitted["to"] != "Bearing-001" {
		t.Errorf("refreshMetaFromPayload failed for restored omitted endpoints: %#v", metaOmitted)
	}
	if metaOmitted["relation_type"] != "uses_omitted" {
		t.Errorf("refreshMetaFromPayload relation_type: got %v, want uses_omitted", metaOmitted["relation_type"])
	}
}

// TestIssue22340_RewriteToSelfLoopFilter verifies that when relation endpoints
// are rewritten via aliases to form a self-loop (e.g. from_entity=Al -> Alpha,
// to_entity=Alpha), RewriteRelations updates row.Meta["from"] and row.Meta["to"]
// correctly across all endpoint alias variations, and filterSelfLoopRelations
// filters out the resulting self-loop while preserving non-self-loop controls.
func TestIssue22340_RewriteToSelfLoopFilter(t *testing.T) {
	cases := []struct {
		name   string
		srcKey string
		tgtKey string
		relKey string
	}{
		{
			name:   "from_entity_to_entity",
			srcKey: "from_entity",
			tgtKey: "to_entity",
			relKey: "relation",
		},
		{
			name:   "head_tail",
			srcKey: "head",
			tgtKey: "tail",
			relKey: "type",
		},
		{
			name:   "subject_object",
			srcKey: "subject",
			tgtKey: "object",
			relKey: "predicate",
		},
		{
			name:   "canonical_source_target",
			srcKey: "source",
			tgtKey: "target",
			relKey: "type",
		},
	}

	aliases := map[string]string{"Al": "Alpha"}
	ctx := context.Background()

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deduper := NewGroupedDeduper(similarityMergeDecider{})

			// 1. Candidate relation: Al -> Alpha (rewrites to Alpha -> Alpha: self-loop)
			loopPayload := map[string]any{
				tc.srcKey: "Al",
				tc.tgtKey: "Alpha",
				tc.relKey: "connects",
			}
			loopMeta := map[string]any{
				"kind": "relation",
				"from": "Al",
				"to":   "Alpha",
			}
			loopRow := common.Product{
				ID:      tc.name + "-loop",
				Content: payloadJSON(loopPayload),
				Vector:  []float32{1, 0, 0, 0},
				Meta:    loopMeta,
			}

			// 2. Control relation: Al -> Beta (rewrites to Alpha -> Beta: valid edge)
			ctrlPayload := map[string]any{
				tc.srcKey: "Al",
				tc.tgtKey: "Beta",
				tc.relKey: "connects",
			}
			ctrlMeta := map[string]any{
				"kind": "relation",
				"from": "Al",
				"to":   "Beta",
			}
			ctrlRow := common.Product{
				ID:      tc.name + "-ctrl",
				Content: payloadJSON(ctrlPayload),
				Vector:  []float32{0, 1, 0, 0},
				Meta:    ctrlMeta,
			}

			if err := deduper.Add(ctx, loopRow); err != nil {
				t.Fatalf("deduper.Add loopRow: %v", err)
			}
			if err := deduper.Add(ctx, ctrlRow); err != nil {
				t.Fatalf("deduper.Add ctrlRow: %v", err)
			}

			// Perform relation endpoint rewrite
			if err := deduper.RewriteRelations(ctx, aliases, constEmbedder{dim: 4}); err != nil {
				t.Fatalf("RewriteRelations: %v", err)
			}

			rewrittenRows := deduper.Rows()
			if len(rewrittenRows) != 2 {
				t.Fatalf("expected 2 relation rows after rewrite, got %d", len(rewrittenRows))
			}

			// Verify that loopRow metadata endpoints were updated to Alpha -> Alpha
			var rewrittenLoop common.Product
			var rewrittenCtrl common.Product
			for _, r := range rewrittenRows {
				if r.ID == loopRow.ID {
					rewrittenLoop = r
				} else if r.ID == ctrlRow.ID {
					rewrittenCtrl = r
				}
			}

			if rewrittenLoop.Meta["from"] != "Alpha" || rewrittenLoop.Meta["to"] != "Alpha" {
				t.Errorf("[%s] loop row meta after rewrite: got from=%v to=%v, want Alpha/Alpha",
					tc.name, rewrittenLoop.Meta["from"], rewrittenLoop.Meta["to"])
			}
			loopP := parsePayload(rewrittenLoop.Content)
			if loopP[tc.srcKey] != "Alpha" || loopP[tc.tgtKey] != "Alpha" {
				t.Errorf("[%s] loop row payload after rewrite: got %v -> %v, want Alpha -> Alpha",
					tc.name, loopP[tc.srcKey], loopP[tc.tgtKey])
			}

			if rewrittenCtrl.Meta["from"] != "Alpha" || rewrittenCtrl.Meta["to"] != "Beta" {
				t.Errorf("[%s] ctrl row meta after rewrite: got from=%v to=%v, want Alpha/Beta",
					tc.name, rewrittenCtrl.Meta["from"], rewrittenCtrl.Meta["to"])
			}

			// Apply filterSelfLoopRelations: the self-loop MUST be dropped, ctrl MUST survive
			filtered := filterSelfLoopRelations(rewrittenRows)
			if len(filtered) != 1 {
				t.Fatalf("[%s] filterSelfLoopRelations: got %d rows, want 1 (self-loop not filtered)",
					tc.name, len(filtered))
			}
			if filtered[0].ID != ctrlRow.ID {
				t.Errorf("[%s] surviving row: got ID %q, want %q", tc.name, filtered[0].ID, ctrlRow.ID)
			}
		})
	}
}

// TestIssue22340_ConfiguredEndpointsSurviveReplacement verifies that relations built with
// custom configured endpoint fields (e.g. left/right) retain both their resolved metadata endpoints
// AND their payload member fields across LLMMergeDecider.BuildReplacement even when conflicting
// alias keys (e.g. from_entity/to_entity) or conflicting member values are present in the merged payload.
func TestIssue22340_ConfiguredEndpointsSurviveReplacement(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		name := "without_aliases"
		if conflict {
			name = "conflicting_aliases"
		}
		t.Run(name, func(t *testing.T) {
			payload := map[string]any{"left": "A", "right": "B", "type": "linked"}
			if conflict {
				payload["from_entity"] = "X"
				payload["to_entity"] = "Y"
			}
			cfg := CompileConfig{ParserConfig: map[string]any{"identifiers": map[string]any{"relation_members": map[string]any{"source": "left", "target": "right"}}}}
			rows, err := buildRows(context.Background(), common.Deps{Embed: constEmbedder{dim: 4}}, cfg, nil, []map[string]any{payload}, nil)
			if err != nil || len(rows) != 1 {
				t.Fatalf("buildRows: %v rows=%d", err, len(rows))
			}
			if rows[0].Meta["from"] != "A" || rows[0].Meta["to"] != "B" {
				t.Fatalf("initial endpoints=%v", rows[0].Meta)
			}
			srcField, tgtField := RelationMemberFields(cfg.ParserConfig)
			d := LLMMergeDecider{Embed: constEmbedder{dim: 4}}
			d.SetRelationMembers(srcField, tgtField)

			// Simulate LLM returning changed values for both configured members and aliases
			mergedInput := map[string]any{"left": "WRONG_A", "right": "WRONG_B", "type": "linked", "description": "richer"}
			if conflict {
				mergedInput["from_entity"] = "WRONG_X"
				mergedInput["to_entity"] = "WRONG_Y"
			}
			out, err := d.BuildReplacement(context.Background(), rows[0], rows[0], mergedInput)
			if err != nil {
				t.Fatal(err)
			}
			if out.Meta["from"] != "A" || out.Meta["to"] != "B" {
				t.Errorf("replacement changed metadata endpoints: %v", out.Meta)
			}
			outPayload := parsePayload(out.Content)
			if outPayload["left"] != "A" || outPayload["right"] != "B" {
				t.Errorf("replacement failed to restore configured member fields in payload: %v", outPayload)
			}
			if conflict {
				if outPayload["from_entity"] != "A" || outPayload["to_entity"] != "B" {
					t.Errorf("replacement failed to synchronize aliases in payload: %v", outPayload)
				}
			}
			if outPayload["description"] != "richer" {
				t.Errorf("non-endpoint fields must survive: %v", outPayload)
			}
		})
	}
}

// TestIssue22340_DescriptionMatchingEndpointValueNotOverwritten verifies that unrelated fields
// (like description) whose existing value happens to match an endpoint name (e.g. description="A")
// are not treated as endpoint aliases and are not overwritten by applyMergeInvariants.
func TestIssue22340_DescriptionMatchingEndpointValueNotOverwritten(t *testing.T) {
	existingPayload := map[string]any{"left": "A", "right": "B", "description": "A", "type": "linked"}
	cfg := CompileConfig{ParserConfig: map[string]any{"identifiers": map[string]any{"relation_members": map[string]any{"source": "left", "target": "right"}}}}
	rows, err := buildRows(context.Background(), common.Deps{Embed: constEmbedder{dim: 4}}, cfg, nil, []map[string]any{existingPayload}, nil)
	if err != nil || len(rows) != 1 {
		t.Fatalf("buildRows: %v rows=%d", err, len(rows))
	}
	srcField, tgtField := RelationMemberFields(cfg.ParserConfig)
	d := LLMMergeDecider{Embed: constEmbedder{dim: 4}}
	d.SetRelationMembers(srcField, tgtField)

	mergedInput := map[string]any{"left": "A", "right": "B", "type": "linked", "description": "richer merged description"}
	out, err := d.BuildReplacement(context.Background(), rows[0], rows[0], mergedInput)
	if err != nil {
		t.Fatal(err)
	}
	outPayload := parsePayload(out.Content)
	if outPayload["description"] != "richer merged description" {
		t.Errorf("unrelated field overwritten by matching endpoint value: got %q, want %q", outPayload["description"], "richer merged description")
	}
}

// TestIssue22340_PascalCaseSpecifications verifies that HypergraphPrompts,
// InferType, EntityIDField, RelationMemberFields, and RelationExpectsEvidence
// support templates configured with PascalCase / TitleCase specification keys
// ("EntitySpecification", "RelationSpecification") as saved by the UI editor.
func TestIssue22340_PascalCaseSpecifications(t *testing.T) {
	parserConfig := map[string]any{
		"kind":         "graph",
		"global_rules": "Extract domain knowledge only.",
		"EntitySpecification": map[string]any{
			"description": "Extractor for domain entities",
			"fields": []any{
				map[string]any{
					"type":        "person",
					"description": "A natural person",
					"rule":        "Use official full name",
				},
				map[string]any{
					"type":        "org",
					"description": "An organization or team",
					"rule":        "Use standard acronym if known",
				},
			},
		},
		"RelationSpecification": map[string]any{
			"description":   "Extractor for semantic relations",
			"output_fields": []any{"source", "target", "type", "evidence"},
			"fields": []any{
				map[string]any{
					"type":        "works_for",
					"description": "Employment relation",
					"rule":        "Person to Org",
				},
				map[string]any{
					"type":        "collaborates_with",
					"description": "Collaboration between entities",
				},
			},
		},
	}

	// 1. InferType recognizes kind / specifications as hypergraph
	if got := InferType(parserConfig); got != TypeHypergraph {
		t.Errorf("InferType: got %q, want %q", got, TypeHypergraph)
	}

	// Also verify InferType when kind is omitted
	noKindConfig := map[string]any{
		"EntitySpecification":   parserConfig["EntitySpecification"],
		"RelationSpecification": parserConfig["RelationSpecification"],
	}
	if got := InferType(noKindConfig); got != TypeHypergraph {
		t.Errorf("InferType without kind: got %q, want %q", got, TypeHypergraph)
	}

	// 2. HypergraphPrompts generates both node and edge prompts
	nodePrompt, edgePrompt := HypergraphPrompts(parserConfig, "en")
	if strings.TrimSpace(nodePrompt) == "" {
		t.Fatal("HypergraphPrompts: nodePrompt must not be empty")
	}
	if !strings.Contains(nodePrompt, "person") || !strings.Contains(nodePrompt, "org") {
		t.Errorf("HypergraphPrompts: nodePrompt missing configured entity types: %s", nodePrompt)
	}

	if strings.TrimSpace(edgePrompt) == "" {
		t.Fatal("HypergraphPrompts: edgePrompt must not be empty for RelationSpecification (was skipped in root cause #5)")
	}
	if !strings.Contains(edgePrompt, "works_for") || !strings.Contains(edgePrompt, "collaborates_with") {
		t.Errorf("HypergraphPrompts: edgePrompt missing configured relation types: %s", edgePrompt)
	}
	if !strings.Contains(edgePrompt, "{known_nodes}") {
		t.Errorf("HypergraphPrompts: edgePrompt missing {known_nodes} placeholder: %s", edgePrompt)
	}

	// 3. EntityIDField resolves to "name"
	if idField := EntityIDField(parserConfig); idField != "name" {
		t.Errorf("EntityIDField: got %q, want %q", idField, "name")
	}

	// 4. RelationMemberFields resolves endpoints to "source", "target"
	srcField, tgtField := RelationMemberFields(parserConfig)
	if srcField != "source" || tgtField != "target" {
		t.Errorf("RelationMemberFields: got (%q, %q), want (%q, %q)", srcField, tgtField, "source", "target")
	}

	// 5. RelationExpectsEvidence detects evidence in output_fields
	if !RelationExpectsEvidence(parserConfig) {
		t.Errorf("RelationExpectsEvidence: got false, want true")
	}
}
