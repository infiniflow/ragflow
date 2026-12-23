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

package knowledge_compiler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/ingestion/component/globals"
	"ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/ingestion/task/indexdoc"
	"ragflow/internal/tokenizer"

	"gorm.io/gorm"
)

// variantTokenizer is the tokenizer applyVariantColumns expects: the language
// travels with the call because compiled rows share the dataset's chunk table
// and tokenize like the parsed chunks. English is the dataset default.
func variantTokenizer() tokenizer.Tokenizer { return tokenizer.New("English") }

func TestWikiActiveStateValuesAreCheckpointSafe(t *testing.T) {
	values := wikiActiveStateValues([]common.WikiMapActiveState{{
		Key: "state-1", TenantID: "tenant-1", DatasetID: "kb-1", DocumentID: "doc-1", Payload: []byte(`{"plan":[]}`),
	}})
	if len(values) != 1 || values[0]["payload"] != `{"plan":[]}` {
		t.Fatalf("checkpoint values = %#v", values)
	}
	if _, err := json.Marshal(map[string]any{"wiki_active_map_states": values}); err != nil {
		t.Fatalf("marshal checkpoint-safe active states: %v", err)
	}
}

// mockChat answers the structure variant's three LLM call shapes under the
// Python-aligned items contract: node extraction (entity items), edge
// extraction (relation items constrained to Known Entities), and merge
// judging (Item A / Item B). It scans the prompt for the Greek-letter fixture
// universe (Alpha..Epsilon) so assertions hold regardless of batch packing.
type mockChat struct{}

var greekNames = []string{"Alpha", "Beta", "Gamma", "Delta", "Epsilon"}
var greekPairs = [][2]string{{"Alpha", "Beta"}, {"Beta", "Gamma"}, {"Gamma", "Delta"}, {"Delta", "Epsilon"}, {"Alpha", "Delta"}, {"Gamma", "Epsilon"}}

// graphParserConfig declares the entity/relation template shape so the
// structure variant compiles the hypergraph kind (mirrors a Python
// parser_config whose kind aliases "graph" -> hypergraph).
func graphParserConfig() map[string]any {
	return map[string]any{
		"kind": "graph",
		"entity": map[string]any{"fields": []any{
			map[string]any{"type": "project", "description": "a named project"},
		}},
		"relation": map[string]any{"fields": []any{
			map[string]any{"type": "linked", "description": "a link between projects"},
		}},
	}
}

var chunkIDRe = regexp.MustCompile(`\[CHUNK_ID: ([^\]]+)\]`)

func chunkIDsInPrompt(prompt string) []string {
	var ids []string
	for _, m := range chunkIDRe.FindAllStringSubmatch(prompt, -1) {
		ids = append(ids, m[1])
	}
	if len(ids) == 0 {
		ids = []string{"c1"}
	}
	return ids
}

func itemsJSON(items []map[string]any, chunkIDs []string) string {
	for _, item := range items {
		item["source_chunk_ids"] = chunkIDs
	}
	b, _ := json.Marshal(map[string]any{"items": items})
	return string(b)
}

func parseMergePayloads(prompt string) (map[string]any, map[string]any) {
	body := strings.TrimPrefix(prompt, "Item A (existing):\n")
	parts := strings.SplitN(body, "\n\nItem B (incoming):\n", 2)
	if len(parts) != 2 {
		return nil, nil
	}
	var a, b map[string]any
	if err := json.Unmarshal([]byte(parts[0]), &a); err != nil {
		return nil, nil
	}
	if err := json.Unmarshal([]byte(parts[1]), &b); err != nil {
		return nil, nil
	}
	return a, b
}

func (mockChat) Chat(_ context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	if !req.JSONMode {
		// Non-JSON calls (mindmap outline, wiki prose paths) get plain text.
		return &common.ChatResponse{Content: "Outline of: " + firstWords(req.UserPrompt, 24)}, nil
	}
	switch {
	case strings.HasPrefix(req.UserPrompt, "Item A (existing):"):
		a, b := parseMergePayloads(req.UserPrompt)
		if a != nil && b != nil && a["name"] != nil && a["name"] == b["name"] {
			merged, _ := json.Marshal(a)
			return &common.ChatResponse{Content: fmt.Sprintf(`{"duplicated":true,"merged":%s}`, merged)}, nil
		}
		return &common.ChatResponse{Content: `{"duplicated":false,"merged":null}`}, nil
	case strings.Contains(req.SystemPrompt, "## Known Entities:"):
		var items []map[string]any
		for _, pr := range greekPairs {
			if strings.Contains(req.UserPrompt, pr[0]) && strings.Contains(req.UserPrompt, pr[1]) {
				items = append(items, map[string]any{"type": "linked", "source": pr[0], "target": pr[1], "description": pr[0] + " linked to " + pr[1]})
			}
		}
		return &common.ChatResponse{Content: itemsJSON(items, chunkIDsInPrompt(req.UserPrompt))}, nil
	default:
		var items []map[string]any
		for _, n := range greekNames {
			if strings.Contains(req.UserPrompt, n) {
				items = append(items, map[string]any{"type": "project", "name": n, "description": n + " project"})
			}
		}
		return &common.ChatResponse{Content: itemsJSON(items, chunkIDsInPrompt(req.UserPrompt))}, nil
	}
}

// proseChat returns generic, non-empty prose for the non-structure variants
// (wiki/tree/mindmap), which all just need a summary/outline text.
type proseChat struct{}

func (proseChat) Chat(_ context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	if req.JSONMode {
		if strings.Contains(req.SystemPrompt, "into a mind map") {
			return &common.ChatResponse{Content: `{"id":"mindmap root","source_chunk_ids":["c1"],"children":[]}`}, nil
		}
		return &common.ChatResponse{Content: `{"ok":true}`}, nil
	}
	// Echo a deterministic prose reply derived from the prompt.
	return &common.ChatResponse{Content: "Summary of: " + firstWords(req.UserPrompt, 24)}, nil
}

func firstWords(s string, n int) string {
	fields := strings.Fields(s)
	if len(fields) > n {
		fields = fields[:n]
	}
	return strings.Join(fields, " ")
}

func installProseDeps(t *testing.T) {
	t.Helper()
	common.SetDepsResolver(func(_ context.Context, tenantID, llmID, embeddingModel string) (common.Deps, error) {
		return common.Deps{Chat: proseChat{}, Embed: mockEmbedder{dim: 8}, TenantID: tenantID, ModelContextLen: common.DefaultLLMContextLength}, nil
	})
	t.Cleanup(func() { common.SetDepsResolver(nil) })
}

type mockEmbedder struct{ dim int }

func (m mockEmbedder) Dimensions() int { return m.dim }
func (m mockEmbedder) Encode(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = deterministicVec(t, m.dim)
	}
	return out, nil
}
func deterministicVec(s string, dim int) []float32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	seed := h.Sum32()
	v := make([]float32, dim)
	for j := 0; j < dim; j++ {
		v[j] = float32((seed>>uint(j*5))&0xFF) / 255.0
	}
	return v
}

func installMockDeps(t *testing.T) {
	t.Helper()
	common.SetDepsResolver(func(_ context.Context, tenantID, llmID, embeddingModel string) (common.Deps, error) {
		return common.Deps{Chat: mockChat{}, Embed: mockEmbedder{dim: 8}, TenantID: tenantID}, nil
	})
	t.Cleanup(func() { common.SetDepsResolver(nil) })
}

func TestKnowledgeCompiler_Structure_EndToEnd(t *testing.T) {
	installMockDeps(t)
	installVariantTemplateResolver(t, "structure")

	c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{
		"compilation_template_id": "tpl-structure", "llm_id": "llm1", "embedding_model": "emb1",
	})
	if err != nil {
		t.Fatalf("NewKnowledgeCompilerComponent: %v", err)
	}

	out, err := c.Invoke(context.Background(), nil, map[string]any{
		"chunks": []any{
			map[string]any{"id": "c1", "text": "Alpha is a Beta"},
			map[string]any{"id": "c2", "text": "Beta related to Gamma"},
		},
		"doc_id":        "d1",
		"tenant_id":     "t1",
		"dataset_id":    "ds1",
		"parser_config": graphParserConfig(),
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}

	chunks, ok := out["chunks"].([]any)
	if !ok {
		t.Fatalf("chunks = %T, want []any", out["chunks"])
	}
	// 2 input chunks + 3 entities + 2 relations = 7 total. The structure
	// variant no longer emits a separate compact graph blob (#19474): the
	// per-row entity/relation products are the whole output, mirroring the
	// storage-model change that dropped the type_kwd="graph" row.
	if len(chunks) != 7 {
		t.Fatalf("len(chunks) = %d, want 7 (2 input + 3 entities + 2 relations)", len(chunks))
	}

	// No compact graph-summary chunk is emitted anymore.
	graphChunks := 0
	for _, c := range chunks {
		cm, ok := c.(map[string]any)
		if !ok {
			continue
		}
		// type_kwd discriminates the graph row.
		if kind, _ := cm["type_kwd"].(string); kind == "graph" {
			graphChunks++
		}
	}
	if graphChunks != 0 {
		t.Fatalf("graph chunks = %d, want 0 (graph blob removed by #19474)", graphChunks)
	}
}

func TestKnowledgeCompiler_UnknownVariant(t *testing.T) {
	c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{"compilation_template_id": "nope"})
	if err != nil {
		t.Fatalf("NewKnowledgeCompilerComponent: %v", err)
	}
	_, err = c.Invoke(context.Background(), nil, map[string]any{"chunks": []any{}})
	if !errors.Is(err, common.ErrUnknownVariant) {
		t.Fatalf("err = %v, want ErrUnknownVariant", err)
	}
}

// TestKnowledgeCompiler_Datasetnav_NoVariant locks the removal of the standalone
// datasetnav variant: dataset navigation is NOT an independent compile kind in
// Python (it is a by-product written after tree/page_index compile via
// internal/service datasetnav), so "datasetnav"/"dataset_nav" must now fail as
// an unknown variant rather than silently compile nothing.
func TestKnowledgeCompiler_Datasetnav_NoVariant(t *testing.T) {
	for _, kind := range []string{"datasetnav", "dataset_nav"} {
		_, err := common.KindToVariant(kind)
		if !errors.Is(err, common.ErrUnknownVariant) {
			t.Fatalf("KindToVariant(%q) err = %v, want ErrUnknownVariant", kind, err)
		}
	}
}

func TestKnowledgeCompiler_Alias_Mindmap(t *testing.T) {
	installMockDeps(t)
	// "mind_map" is the deprecated alias for "mindmap"; both resolve to the
	// implemented mindmap variant and must run (not ErrUnknownVariant / stub).
	c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{
		"compilation_template_id": "mind_map", "llm_id": "llm1", "embedding_model": "emb1",
	})
	if err != nil {
		t.Fatalf("NewKnowledgeCompilerComponent: %v", err)
	}
	out, err := c.Invoke(context.Background(), nil, map[string]any{
		"chunks":    []any{map[string]any{"id": "c1", "text": "Alpha is a Beta"}},
		"doc_id":    "d1",
		"tenant_id": "t1",
	})
	if err != nil {
		t.Fatalf("Invoke mind_map: %v", err)
	}
	chunks, ok := out["chunks"].([]any)
	if !ok || len(chunks) == 0 {
		t.Fatalf("mind_map produced no chunks: %v", out["chunks"])
	}
}

// runVariant is a shared harness that builds a KnowledgeCompiler component for
// the given variant and invokes it over a couple of chunks, returning the merged
// chunk list (upstream input chunks + compiled knowledge-unit chunks).
func runVariant(t *testing.T, variant string, extra map[string]any) []map[string]any {
	t.Helper()
	installVariantTemplateResolver(t, variant)
	params := map[string]any{"compilation_template_id": "tpl-" + variant, "llm_id": "llm1", "embedding_model": "emb1"}
	for k, v := range extra {
		params[k] = v
	}
	c, err := NewKnowledgeCompilerComponent("Compiler", params)
	if err != nil {
		t.Fatalf("NewKnowledgeCompilerComponent(%s): %v", variant, err)
	}
	out, err := c.Invoke(context.Background(), nil, map[string]any{
		"chunks": []any{
			map[string]any{"id": "c1", "text": "The quick brown fox jumps over the lazy dog near the river bank."},
			map[string]any{"id": "c2", "text": "A red fox and a lazy dog rest beside a calm river at dawn."},
			map[string]any{"id": "c3", "text": "Rivers flow through valleys carrying water from the mountains."},
		},
		"doc_id":    "d1",
		"tenant_id": "t1",
	})
	if err != nil {
		t.Fatalf("Invoke(%s): %v", variant, err)
	}
	raw, ok := out["chunks"].([]any)
	if !ok {
		t.Fatalf("Invoke(%s): chunks = %T", variant, out["chunks"])
	}
	if len(raw) == 0 {
		t.Fatalf("Invoke(%s): produced no chunks", variant)
	}
	// Every emitted chunk must carry an id; every compiled knowledge unit must
	// carry its embedding (q_<dim>_vec) and a compile_kwd discriminator.
	chunks := make([]map[string]any, 0, len(raw))
	seenCompiled := false
	for _, r := range raw {
		cm, ok := r.(map[string]any)
		if !ok {
			t.Fatalf("Invoke(%s): chunk not a map: %T", variant, r)
		}
		chunks = append(chunks, cm)
		if cm["id"] == nil || cm["id"] == "" {
			t.Fatalf("Invoke(%s): chunk missing id: %v", variant, cm)
		}
		if ck, _ := cm["compile_kwd"].(string); ck != "" {
			seenCompiled = true
			if cm["scope_kwd"] != "doc" {
				t.Fatalf("Invoke(%s): scope_kwd = %v, want doc", variant, cm["scope_kwd"])
			}
			if _, ok := cm["q_8_vec"]; !ok {
				t.Fatalf("Invoke(%s): compiled chunk missing vector: %v", variant, cm)
			}
		}
	}
	if !seenCompiled {
		t.Fatalf("Invoke(%s): no compiled knowledge-unit chunks emitted", variant)
	}
	return chunks
}

func TestKnowledgeCompiler_Wiki_EndToEnd(t *testing.T) {
	installProseDeps(t)
	chunks := runVariant(t, "wiki", nil)
	// wiki produces a "page" chunk (kind carried by compile_kwd=wiki_page).
	foundPage := false
	for _, c := range chunks {
		if kind, _ := c["type_kwd"].(string); kind == "wiki_page" {
			foundPage = true
		}
	}
	if !foundPage {
		t.Fatalf("wiki: no 'page' chunk; got %d chunks", len(chunks))
	}
}

// strictScopeWikiMapVersions mimics the production DocStore-backed Wiki MAP
// version cache (knowledge_compile.wikiMapVersionStore): any access with an
// empty tenant or dataset scope fails loudly instead of degrading. It also
// records which entry points a run exercised, so tests can prove the versioned
// path was taken (or fully skipped) and that every persisted write carries
// both scope ids.
type strictScopeWikiMapVersions struct {
	mu   sync.Mutex
	gets int
	puts []common.WikiMapVersion
}

func (s *strictScopeWikiMapVersions) GetWikiMapVersions(_ context.Context, tenantID, datasetID string, _ []string) (map[string][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets++
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(datasetID) == "" {
		return nil, errors.New("load Wiki MAP versions: tenant_id and dataset_id are required")
	}
	return map[string][]byte{}, nil
}

func (s *strictScopeWikiMapVersions) PutWikiMapVersions(_ context.Context, versions []common.WikiMapVersion) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.puts = append(s.puts, versions...)
	for _, version := range versions {
		if version.TenantID == "" || version.DatasetID == "" {
			return errors.New("save Wiki MAP version: key, tenant_id, and dataset_id are required")
		}
	}
	return nil
}

func (s *strictScopeWikiMapVersions) storeAccess() (gets, puts int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets, len(s.puts)
}

// invokeWikiCompiler runs one Compiler/wiki invocation over the prose fixture
// shared by the scope-guard tests below and returns the emitted chunk maps.
func invokeWikiCompiler(t *testing.T, inputs map[string]any) []map[string]any {
	t.Helper()
	c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{
		"compilation_template_id": "tpl-wiki", "llm_id": "llm1", "embedding_model": "emb1",
	})
	if err != nil {
		t.Fatalf("NewKnowledgeCompilerComponent: %v", err)
	}
	out, err := c.Invoke(context.Background(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	raw, ok := out["chunks"].([]any)
	if !ok {
		t.Fatalf("chunks = %T, want []any", out["chunks"])
	}
	chunks := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		if cm, ok := r.(map[string]any); ok {
			chunks = append(chunks, cm)
		}
	}
	return chunks
}

func hasWikiPageChunk(chunks []map[string]any) bool {
	for _, cm := range chunks {
		if kind, _ := cm["type_kwd"].(string); kind == "wiki_page" {
			return true
		}
	}
	return false
}

func wikiScopeFixtureChunks() []any {
	return []any{
		map[string]any{"id": "c1", "text": "The quick brown fox jumps over the lazy dog near the river bank."},
		map[string]any{"id": "c2", "text": "A red fox and a lazy dog rest beside a calm river at dawn."},
	}
}

func installStrictScopeWikiDeps(t *testing.T, store *strictScopeWikiMapVersions) {
	t.Helper()
	common.SetDepsResolver(func(_ context.Context, tenantID, _, _ string) (common.Deps, error) {
		return common.Deps{
			Chat:            proseChat{},
			Embed:           mockEmbedder{dim: 8},
			WikiMapVersions: store,
			TenantID:        tenantID,
			ModelContextLen: common.DefaultLLMContextLength,
		}, nil
	})
	t.Cleanup(func() { common.SetDepsResolver(nil) })
	installVariantTemplateResolver(t, "wiki")
}

// TestKnowledgeCompiler_Wiki_VersionedMapWritesAreScoped covers the other
// branch of the runMap scope guard: a production-shaped run (tenant_id and
// dataset_id both present) takes the versioned MAP path, and every MAP version
// it persists carries both scope ids — the strict-scope invariant the
// DocStore-backed store enforces on real writes.
func TestKnowledgeCompiler_Wiki_VersionedMapWritesAreScoped(t *testing.T) {
	store := &strictScopeWikiMapVersions{}
	installStrictScopeWikiDeps(t, store)

	chunks := invokeWikiCompiler(t, map[string]any{
		"chunks":     wikiScopeFixtureChunks(),
		"doc_id":     "d1",
		"tenant_id":  "t1",
		"dataset_id": "kb1",
	})
	if !hasWikiPageChunk(chunks) {
		t.Fatalf("versioned wiki run: no 'page' chunk; got %d chunks", len(chunks))
	}
	if gets, _ := store.storeAccess(); gets == 0 {
		t.Fatal("versioned wiki run never read the MAP version cache; the versioned path was not taken")
	}
	if _, puts := store.storeAccess(); puts == 0 {
		t.Fatal("versioned wiki run persisted no MAP versions")
	}
	for _, version := range store.puts {
		if version.TenantID != "t1" || version.DatasetID != "kb1" {
			t.Fatalf("MAP version write missing scope: tenant=%q dataset=%q, want t1/kb1", version.TenantID, version.DatasetID)
		}
	}
}

func TestKnowledgeCompiler_Tree_EndToEnd(t *testing.T) {
	installProseDeps(t)
	// watershed (default tree_order): zero external clustering dependency.
	chunks := runVariant(t, "tree", nil)
	foundRoot := false
	for _, c := range chunks {
		if kind, _ := c["raptor_kwd"].(string); kind == "root" {
			foundRoot = true
		}
	}
	if !foundRoot {
		t.Fatalf("tree(default): no 'root' chunk; got %d chunks", len(chunks))
	}

	// A smaller tree_order (more, smaller clusters) must also run and still
	// produce a well-formed tree (root present, chunks non-empty).
	chunksCoarse := runVariant(t, "tree", map[string]any{"extra": map[string]any{"tree_order": 2}})
	if len(chunksCoarse) == 0 {
		t.Fatalf("tree(tree_order=2): produced no chunks")
	}
	foundRootCoarse := false
	for _, c := range chunksCoarse {
		if kind, _ := c["raptor_kwd"].(string); kind == "root" {
			foundRootCoarse = true
		}
	}
	if !foundRootCoarse {
		t.Fatalf("tree(tree_order=2): no 'root' chunk; got %d chunks", len(chunksCoarse))
	}
}

func TestKnowledgeCompiler_Mindmap_EndToEnd(t *testing.T) {
	installProseDeps(t)
	// The proseChat reply is flat text; ShapeTree yields a bare root (no parsed
	// children). Mindmap now emits entity/relation rows (plan §1.2): every node
	// is an entity, every parent→child edge a relation. With a flat reply there
	// is at least one entity (the root) and it must carry name_kwd +
	// type_kwd="entity" (the structure-graph storage contract).
	chunks := runVariant(t, "mindmap", nil)
	entityCount := 0
	for _, c := range chunks {
		kind, _ := c["type_kwd"].(string)
		if kind == "entity" {
			entityCount++
			if c["entity_type_kwd"] != "mind_map" {
				t.Fatalf("mindmap entity_type_kwd = %v, want mind_map", c["entity_type_kwd"])
			}
			if _, ok := c["name_kwd"]; !ok {
				t.Fatalf("mindmap entity chunk missing name_kwd: %+v", c)
			}
			if kg, _ := c["type_kwd"].(string); kg != "entity" {
				t.Fatalf("mindmap entity chunk type_kwd = %q, want entity", kg)
			}
		}
	}
	if entityCount == 0 {
		t.Fatalf("mindmap: no entity chunks; got %d chunks", len(chunks))
	}
}

// TestKnowledgeCompiler_EmitsChunks verifies that after compiling, the
// component returns the knowledge units merged into the chunk stream (no
// separate products/writer seam). The output shape is the chunker's
// {output_format:"chunks", chunks:[...]}.
func TestKnowledgeCompiler_EmitsChunks(t *testing.T) {
	installMockDeps(t)
	installVariantTemplateResolver(t, "structure")

	c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{
		"compilation_template_id": "tpl-structure", "llm_id": "llm1", "embedding_model": "emb1",
	})
	if err != nil {
		t.Fatalf("NewKnowledgeCompilerComponent: %v", err)
	}
	out, err := c.Invoke(context.Background(), nil, map[string]any{
		"chunks": []any{
			map[string]any{"id": "c1", "text": "Alpha is a Beta"},
			map[string]any{"id": "c2", "text": "Beta related to Gamma"},
		},
		"doc_id":        "d1",
		"tenant_id":     "t1",
		"dataset_id":    "ds1",
		"parser_config": graphParserConfig(),
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	// No legacy products/written keys remain in the output surface.
	if _, ok := out["products"]; ok {
		t.Fatalf("legacy 'products' key still present in output")
	}
	if _, ok := out["written"]; ok {
		t.Fatalf("legacy 'written' key still present in output")
	}
	compiled := 0
	for _, r := range out["chunks"].([]any) {
		cm := r.(map[string]any)
		// Structure rows carry the inferred compile kind (hypergraph here),
		// mirroring Python's per-row autotype stamp.
		if ck, _ := cm["compile_kwd"].(string); ck == "graph" {
			compiled++
			if cm["id"] == nil || cm["id"] == "" {
				t.Fatal("compiled chunk missing id")
			}
			if _, ok := cm["q_8_vec"]; !ok {
				t.Fatal("compiled chunk missing vector")
			}
		}
	}
	if compiled != 5 {
		t.Fatalf("compiled structure chunks = %d, want 5 (3 entities + 2 relations)", compiled)
	}
}

// TestKnowledgeCompiler_TemplateIDsAndProvenance verifies that
// compilation_template_ids passed via the DSL params are stamped onto every
// compiled chunk, and that structure entity rows carry source_chunk_ids
// pointing back at their originating input chunks.
func TestKnowledgeCompiler_TemplateIDsAndProvenance(t *testing.T) {
	installMockDeps(t)
	installVariantTemplateResolver(t, "structure")

	c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{
		"compilation_template_id": "tpl-structure",
		"llm_id":                  "llm1",
		"embedding_model":         "emb1",
	})
	if err != nil {
		t.Fatalf("NewKnowledgeCompilerComponent: %v", err)
	}
	out, err := c.Invoke(context.Background(), nil, map[string]any{
		"chunks": []any{
			map[string]any{"id": "c1", "text": "Alpha is a Beta"},
			map[string]any{"id": "c2", "text": "Beta related to Gamma"},
		},
		"doc_id":        "d1",
		"tenant_id":     "t1",
		"parser_config": graphParserConfig(),
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	for _, r := range out["chunks"].([]any) {
		cm := r.(map[string]any)
		if ck, _ := cm["compile_kwd"].(string); ck != "graph" {
			continue
		}
		// Every compiled chunk must carry the resolved template id (one per
		// template; the component stamps the producing template's id).
		var tidsCount int
		switch tids := cm["compilation_template_ids"].(type) {
		case []any:
			tidsCount = len(tids)
		case []string:
			tidsCount = len(tids)
		}
		if tidsCount != 1 {
			t.Fatalf("compiled chunk %v: compilation_template_ids = %v, want 1 (the resolved template id)", cm["id"], cm["compilation_template_ids"])
		}
		// Entity rows must carry source_chunk_ids.
		if kg, _ := cm["type_kwd"].(string); kg == "entity" {
			var idsCount int
			switch ids := cm["source_chunk_ids"].(type) {
			case []any:
				idsCount = len(ids)
			case []string:
				idsCount = len(ids)
			}
			if idsCount == 0 {
				t.Fatalf("entity chunk %v: missing source_chunk_ids", cm["id"])
			}
		}
	}

}

// TestKnowledgeCompiler_StampsModelVersion pins the compiled row's model
// version: the published version the template was resolved from is stamped so a
// reader can tell an assertion the current model supports from one it no longer
// does. A template that was never published (version 0) writes no column at all
// — "unversioned" must stay one state, not "absent" plus "zero".
func TestKnowledgeCompiler_StampsModelVersion(t *testing.T) {
	installMockDeps(t)
	installVersionedTemplateResolvers(t, map[string]int{"tpl-structure": 7, "tpl-unpublished": 0})

	run := func(templateID string) map[string]any {
		t.Helper()
		c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{
			"compilation_template_id": templateID,
			"llm_id":                  "llm1",
			"embedding_model":         "emb1",
		})
		if err != nil {
			t.Fatalf("NewKnowledgeCompilerComponent: %v", err)
		}
		out, err := c.Invoke(context.Background(), nil, map[string]any{
			"chunks": []any{
				map[string]any{"id": "c1", "text": "Alpha is a Beta"},
			},
			"doc_id":        "d1",
			"tenant_id":     "t1",
			"parser_config": graphParserConfig(),
		})
		if err != nil {
			t.Fatalf("Invoke(%s): %v", templateID, err)
		}
		return out
	}

	checked := 0
	for _, r := range run("tpl-structure")["chunks"].([]any) {
		cm := r.(map[string]any)
		if ck, _ := cm["compile_kwd"].(string); ck != "graph" {
			continue
		}
		checked++
		if v := numberValue(t, cm["compilation_template_version_int"]); v != 7 {
			t.Fatalf("compiled chunk %v: compilation_template_version_int = %v, want 7", cm["id"], cm["compilation_template_version_int"])
		}
	}
	if checked == 0 {
		t.Fatal("no compiled chunks inspected; assertion was vacuous")
	}

	for _, r := range run("tpl-unpublished")["chunks"].([]any) {
		cm := r.(map[string]any)
		if ck, _ := cm["compile_kwd"].(string); ck != "graph" {
			continue
		}
		if v, ok := cm["compilation_template_version_int"]; ok {
			t.Fatalf("unpublished template chunk %v: version = %v, want no column", cm["id"], v)
		}
	}
}

// installVersionedTemplateResolvers registers synthetic template ids whose
// resolver reports a published version, standing in for the DB-backed resolver
// that resolves a published snapshot (knowledge_compiler_wiring.go). All ids go
// in one call: the resolver is a single package-level slot, so a second
// installation would drop the first one's ids back to the package stub.
func installVersionedTemplateResolvers(t *testing.T, versions map[string]int) {
	t.Helper()
	prev := testTemplateResolver
	common.SetTemplateResolver(func(ctx context.Context, db *gorm.DB, tenantID, id string) (common.TemplateInfo, error) {
		if version, ok := versions[id]; ok {
			return common.TemplateInfo{ID: id, Kind: "structure", Config: map[string]any{}, Version: version}, nil
		}
		return prev(ctx, db, tenantID, id)
	})
	t.Cleanup(func() { common.SetTemplateResolver(testTemplateResolver) })
}

// numberValue reads an integer column out of a chunk map. Extra values round
// trip through JSON, so the same write comes back as float64 here.
func numberValue(t *testing.T, v any) int64 {
	t.Helper()
	switch x := v.(type) {
	case int:
		return int64(x)
	case int64:
		return x
	case float64:
		return int64(x)
	case nil:
		t.Fatal("value is absent")
	}
	t.Fatalf("value %v (%T) is not a number", v, v)
	return 0
}

// constEmbedder returns one fixed vector for every input text. It is used to
// make historical-dedup deterministic: every compiled product shares the same
// vector, so a historical candidate carrying that vector is a guaranteed
// near-duplicate.
type constEmbedder struct {
	dim int
	vec []float32
}

func (m constEmbedder) Dimensions() int { return m.dim }
func (m constEmbedder) Encode(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range out {
		out[i] = m.vec
	}
	return out, nil
}

// TestKnowledgeCompiler_Tree_DegenerateNoInfiniteLoop is a regression for the
// High-1 bug: the tree builder could recurse forever when a re-cluster returned a single
// label covering all points. The default mockEmbedder emits non-negative
// vectors, so under the watershed default (tree_order=4, ratio 25) every adjacent pair
// has cosine >= 0 and a pathological input can collapse into one cluster; with
// more than one point the old code re-enqueued the identical
// work item at level+1 and hung. This test uses 6 chunks and asserts the run
// terminates with a well-formed root. (If the guard regresses, go test's timeout
// turns the hang into a failure.)
func TestKnowledgeCompiler_Tree_DegenerateNoInfiniteLoop(t *testing.T) {
	installProseDeps(t)
	installVariantTemplateResolver(t, "tree")
	c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{
		"compilation_template_id": "tpl-tree", "llm_id": "llm1", "embedding_model": "emb1",
		"extra": map[string]any{"tree_order": 4},
	})
	if err != nil {
		t.Fatalf("NewKnowledgeCompilerComponent: %v", err)
	}
	out, err := c.Invoke(context.Background(), nil, map[string]any{
		"chunks": []any{
			map[string]any{"id": "c1", "text": "alpha beta gamma delta epsilon zeta"},
			map[string]any{"id": "c2", "text": "one two three four five six"},
			map[string]any{"id": "c3", "text": "red green blue yellow white black"},
			map[string]any{"id": "c4", "text": "cat dog bird fish frog snake"},
			map[string]any{"id": "c5", "text": "sun moon star planet comet meteor"},
			map[string]any{"id": "c6", "text": "king queen prince duke earl count"},
		},
		"doc_id":    "d1",
		"tenant_id": "t1",
	})
	if err != nil {
		t.Fatalf("Invoke hung or errored (tree infinite recursion?): %v", err)
	}
	raw, ok := out["chunks"].([]any)
	if !ok {
		t.Fatalf("chunks = %T", out["chunks"])
	}
	foundRoot := false
	for _, r := range raw {
		if cm, ok := r.(map[string]any); ok {
			if k, _ := cm["raptor_kwd"].(string); k == "root" {
				foundRoot = true
			}
		}
	}
	if !foundRoot {
		t.Fatalf("tree(degenerate): no root chunk; got %d chunks", len(raw))
	}
}

// TestKnowledgeCompiler_Wiki_HistoricalDedupDropsDuplicates is a regression for
// the High-2 bug: EnableHistoricalDedup / the HistoricalCandidates override used
// to be telemetry-only dead code. Here a constant embedder makes every wiki
// product share one vector, and we supply that vector as a historical candidate;
// the run must drop the near-duplicate products so none survive in the output.
func TestKnowledgeCompiler_Wiki_HistoricalDedupDropsDuplicates(t *testing.T) {
	common.SetDepsResolver(func(_ context.Context, tenantID, llmID, embeddingModel string) (common.Deps, error) {
		return common.Deps{
			ModelContextLen: common.DefaultLLMContextLength,
			Chat:            proseChat{},
			Embed:           constEmbedder{dim: 8, vec: []float32{1, 0, 0, 0, 0, 0, 0, 0}},
			TenantID:        tenantID,
		}, nil
	})
	t.Cleanup(func() { common.SetDepsResolver(nil) })

	installVariantTemplateResolver(t, "wiki")
	c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{
		"compilation_template_id": "tpl-wiki", "llm_id": "llm1", "embedding_model": "emb1", "plan": true,
	})
	if err != nil {
		t.Fatalf("NewKnowledgeCompilerComponent: %v", err)
	}
	out, err := c.Invoke(context.Background(), nil, map[string]any{
		"chunks": []any{
			map[string]any{"id": "c1", "text": "The quick brown fox jumps over the lazy dog."},
			map[string]any{"id": "c2", "text": "A red fox and a lazy dog rest beside a calm river."},
		},
		"doc_id":    "d1",
		"tenant_id": "t1",
		// Offline/test override: a historical candidate with the same vector as
		// every compiled product -> all are near-duplicates and must be dropped.
		"historical_candidates": []common.Candidate{
			{ID: "old-artifact", Vector: []float32{1, 0, 0, 0, 0, 0, 0, 0}},
		},
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	raw, ok := out["chunks"].([]any)
	if !ok {
		t.Fatalf("chunks = %T", out["chunks"])
	}
	for _, r := range raw {
		cm, ok := r.(map[string]any)
		if !ok {
			continue
		}
		if _, has := cm["compile_kwd"].(string); has {
			t.Fatalf("wiki historical dedup failed: a compiled chunk survived despite a matching historical candidate: %v", cm)
		}
	}
}

func TestKnowledgeCompiler_Wiki_UpdateReplacesPageContent(t *testing.T) {
	common.SetDepsResolver(func(_ context.Context, tenantID, llmID, embeddingModel string) (common.Deps, error) {
		return common.Deps{
			ModelContextLen: common.DefaultLLMContextLength,
			Chat:            wikiUpdateChat{},
			Embed:           mockEmbedder{dim: 8},
			TenantID:        tenantID,
			WikiPages: wikiStoreTestStub{page: &common.WikiPageCandidate{
				ID:          "existing-1",
				Slug:        "entity/person/alpha",
				Title:       "Alpha",
				PageType:    "entity",
				Topic:       "Alpha",
				EntityNames: []string{"Alpha"},
				Score:       0.85,
			}},
		}, nil
	})
	t.Cleanup(func() { common.SetDepsResolver(nil) })

	installVariantTemplateResolver(t, "wiki")
	c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{
		"compilation_template_id": "tpl-wiki", "llm_id": "llm1", "embedding_model": "emb1", "plan": true,
	})
	if err != nil {
		t.Fatalf("NewKnowledgeCompilerComponent: %v", err)
	}
	out, err := c.Invoke(context.Background(), nil, map[string]any{
		"chunks": []any{
			map[string]any{"id": "c1", "text": "Alpha launched a new process in 2026."},
		},
		"doc_id":     "d1",
		"dataset_id": "ds1",
		"tenant_id":  "t1",
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	raw, ok := out["chunks"].([]any)
	if !ok {
		t.Fatalf("chunks = %T", out["chunks"])
	}
	var page map[string]any
	for _, r := range raw {
		cm, ok := r.(map[string]any)
		if !ok {
			continue
		}
		if cm["type_kwd"] == "wiki_page" && cm["slug_kwd"] == "entity/person/alpha" {
			page = cm
			break
		}
	}
	if page == nil {
		t.Fatalf("no merged wiki page found in output: %#v", raw)
	}
	text, _ := page["text"].(string)
	if strings.Contains(text, "Existing fact.") || !strings.Contains(text, "Alpha launched a new process in 2026.") {
		t.Fatalf("updated page text = %q, want current source content without stale facts", text)
	}
	if outlinks, ok := page["outlinks_kwd"].([]any); ok && len(outlinks) == 0 {
		t.Fatalf("outlinks_kwd should include rewritten see-also link: %#v", page)
	}
}

// fakeHistoricalKNN records the datasetID it was queried with and optionally
// returns a hit for every lookup, so a test can assert both the scope of the
// KNN query and that near-duplicate products are dropped.
type fakeHistoricalKNN struct {
	mu     sync.Mutex
	lastDS string
	hit    bool
}

func (f *fakeHistoricalKNN) TopKHistory(_ context.Context, _ string, datasetID, _ string, _ []float32, _ int, _ float64) ([]common.HistoricalHit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastDS = datasetID
	if f.hit {
		return []common.HistoricalHit{{ID: "old", Score: 1.0}}, nil
	}
	return nil, nil
}

// TestKnowledgeCompiler_Wiki_HistoricalDedupScopedByDataset is a regression for
// the Medium bug: the historical KNN lookup used to be scoped by doc_id, so
// cross-document dedup within the same dataset did not work. This test supplies
// both a doc_id ("d1") and a dataset_id ("ds1") and asserts the lookup is
// scoped to the dataset, not the document.
func TestKnowledgeCompiler_Wiki_HistoricalDedupScopedByDataset(t *testing.T) {
	knn := &fakeHistoricalKNN{hit: true} // every product is a near-dup -> dropped
	common.SetDepsResolver(func(_ context.Context, tenantID, llmID, embeddingModel string) (common.Deps, error) {
		return common.Deps{
			ModelContextLen: common.DefaultLLMContextLength,
			Chat:            proseChat{},
			Embed:           constEmbedder{dim: 8, vec: []float32{1, 0, 0, 0, 0, 0, 0, 0}},
			TenantID:        tenantID,
			HistoricalKNN:   knn,
		}, nil
	})
	t.Cleanup(func() { common.SetDepsResolver(nil) })

	installVariantTemplateResolver(t, "wiki")
	c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{
		"compilation_template_id": "tpl-wiki", "llm_id": "llm1", "embedding_model": "emb1",
		"enable_historical_dedup": true,
	})
	if err != nil {
		t.Fatalf("NewKnowledgeCompilerComponent: %v", err)
	}
	out, err := c.Invoke(context.Background(), nil, map[string]any{
		"chunks": []any{
			map[string]any{"id": "c1", "text": "The quick brown fox jumps over the lazy dog."},
			map[string]any{"id": "c2", "text": "A red fox and a lazy dog rest beside a calm river."},
		},
		"doc_id":     "d1",
		"dataset_id": "ds1",
		"tenant_id":  "t1",
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	knn.mu.Lock()
	ds := knn.lastDS
	knn.mu.Unlock()
	if ds != "ds1" {
		t.Fatalf("historical KNN queried with datasetID=%q, want %q (lookup must be scoped to the dataset, not the document)", ds, "ds1")
	}
	// With hit=true the near-duplicate products must be dropped, so no compiled
	// chunks survive.
	raw, ok := out["chunks"].([]any)
	if !ok {
		t.Fatalf("chunks = %T", out["chunks"])
	}
	for _, r := range raw {
		if cm, ok := r.(map[string]any); ok {
			if _, has := cm["compile_kwd"]; has {
				t.Fatalf("wiki historical dedup failed: a compiled chunk survived despite a matching historical hit: %v", cm)
			}
		}
	}
}

// fencedChat wraps otherwise-valid extraction JSON in a ```json ... ``` fence,
// the most common way LLMs wrap JSON even when JSONMode is requested.
type fencedChat struct{}

func (fencedChat) Chat(_ context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	return &common.ChatResponse{Content: "```json\n" +
		`{"items":[{"type":"project","name":"Alpha","description":"Alpha project","source_chunk_ids":["c1"]}]}` +
		"\n```"}, nil
}

// proseOnlyChat returns genuine prose with no JSON at all — a model that
// ignored the JSON contract entirely.
type proseOnlyChat struct{}

func (proseOnlyChat) Chat(_ context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	return &common.ChatResponse{Content: "I could not extract structured facts from this passage."}, nil
}

type wikiUpdateChat struct{}

func (wikiUpdateChat) Chat(_ context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	switch {
	case req.JSONMode && strings.Contains(req.UserPrompt, "Extract all knowledge"):
		return &common.ChatResponse{Content: `{
  "entities": [{"name":"Alpha","type":"person","aliases":["A"],"source_chunk_id":"c1"}],
  "concepts": [{"term":"Alpha Protocol","definition_excerpt":"Alpha Protocol is a rollout process","source_chunk_id":"c1"}],
  "claims": [{"statement":"Alpha launched a new process in 2026.","subject":"Alpha","confidence":"explicit","source_chunk_id":"c1"}],
  "relations": [],
  "topics": ["Alpha"]
}`}, nil
	case req.JSONMode && strings.Contains(req.UserPrompt, "Return a JSON compilation plan"):
		return &common.ChatResponse{Content: `{
  "pages":[{"action":"CREATE","slug":"entity/person/alpha","title":"Alpha","page_type":"entity","topic":"Alpha","entity_names":["Alpha"],"related_kb_pages":[],"priority":1,"lead":"Alpha overview","sections":[{"heading":"Overview","points":["Alpha overview"]}]}],
  "estimated_page_count":1,
  "compilation_notes":"ok"
}`}, nil
	case strings.Contains(req.UserPrompt, "## Source document text"):
		return &common.ChatResponse{Content: "# Alpha\n\nAlpha launched a new process in 2026.\n\n## See also\n\n[[concept/alpha-protocol|Alpha Protocol]]"}, nil
	default:
		return &common.ChatResponse{Content: `{"action":"UPDATE","slug":"entity/person/alpha","reason":"same entity"}`}, nil
	}
}

type wikiStoreTestStub struct {
	page *common.WikiPageCandidate
}

func (s wikiStoreTestStub) FindSimilarPages(_ context.Context, _, _ string, _ []float32, _ int) ([]common.WikiPageCandidate, error) {
	if s.page == nil {
		return nil, nil
	}
	return []common.WikiPageCandidate{*s.page}, nil
}

func (s wikiStoreTestStub) GetPageBySlug(_ context.Context, _, _, slug string) (*common.WikiPageCandidate, error) {
	if s.page != nil && s.page.Slug == slug {
		return s.page, nil
	}
	return nil, nil
}

// TestKnowledgeCompiler_Structure_FencedJSONNotDropped is a regression for the
// Medium bug: GenJSON used to return {"_raw":...} on any parse failure, which
// parseExtractResult silently treated as "empty extraction", dropping every
// entity/relation. A fenced ```json ... ``` reply is now unwrapped and parsed,
// so the extraction still yields its entities.
func TestKnowledgeCompiler_Structure_FencedJSONNotDropped(t *testing.T) {
	common.SetDepsResolver(func(_ context.Context, tenantID, llmID, embeddingModel string) (common.Deps, error) {
		return common.Deps{Chat: fencedChat{}, Embed: mockEmbedder{dim: 8}, TenantID: tenantID}, nil
	})
	t.Cleanup(func() { common.SetDepsResolver(nil) })

	installVariantTemplateResolver(t, "structure")
	c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{
		"compilation_template_id": "tpl-structure", "llm_id": "llm1", "embedding_model": "emb1",
	})
	if err != nil {
		t.Fatalf("NewKnowledgeCompilerComponent: %v", err)
	}
	out, err := c.Invoke(context.Background(), nil, map[string]any{
		"chunks":    []any{map[string]any{"id": "c1", "text": "Alpha is a Beta"}},
		"doc_id":    "d1",
		"tenant_id": "t1",
	})
	if err != nil {
		t.Fatalf("Invoke (fenced JSON should parse): %v", err)
	}
	var sawAlphaEntity bool
	for _, r := range out["chunks"].([]any) {
		cm := r.(map[string]any)
		if cm["compile_kwd"] == nil {
			continue
		}
		// name_kwd is lowercased (mirrors Python's _struct_to_doc_storage_doc).
		if cm["name_kwd"] == "alpha" {
			sawAlphaEntity = true
		}
	}
	if !sawAlphaEntity {
		t.Fatalf("fenced-JSON reply was dropped (no Alpha entity extracted); GenJSON must unwrap the fence, not treat it as empty extraction")
	}
}

// TestKnowledgeCompiler_Structure_MalformedJSONFailsLoud is the companion
// regression: when the reply is genuinely unparseable (not just fenced), the
// component must fail loudly instead of silently emitting zero knowledge units.
func TestKnowledgeCompiler_Structure_MalformedJSONFailsLoud(t *testing.T) {
	common.SetDepsResolver(func(_ context.Context, tenantID, llmID, embeddingModel string) (common.Deps, error) {
		return common.Deps{Chat: proseOnlyChat{}, Embed: mockEmbedder{dim: 8}, TenantID: tenantID}, nil
	})
	t.Cleanup(func() { common.SetDepsResolver(nil) })

	installVariantTemplateResolver(t, "structure")
	c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{
		"compilation_template_id": "tpl-structure", "llm_id": "llm1", "embedding_model": "emb1",
	})
	if err != nil {
		t.Fatalf("NewKnowledgeCompilerComponent: %v", err)
	}
	_, err = c.Invoke(common.WithRetryDelay(context.Background(), time.Millisecond), nil, map[string]any{
		"chunks":    []any{map[string]any{"id": "c1", "text": "Alpha is a Beta"}},
		"doc_id":    "d1",
		"tenant_id": "t1",
	})
	if err == nil {
		t.Fatalf("Invoke succeeded on an unparseable LLM reply; it must fail loudly rather than silently drop the extraction")
	}
}

// TestKnowledgeCompiler_PassThroughEnvelope is a regression for the Medium bug:
// the advertised output schema promises name / tenant_id / kb_id are carried
// forward from upstream (pass-through), but mergeChunks only emitted
// output_format + chunks. Headless / manual chaining reads those identity keys
// from the component output (the Tokenizer falls back to globals only in a full
// pipeline), so they must be forwarded when present.
func TestKnowledgeCompiler_PassThroughEnvelope(t *testing.T) {
	installMockDeps(t)
	installVariantTemplateResolver(t, "structure")

	c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{
		"compilation_template_id": "tpl-structure", "llm_id": "llm1", "embedding_model": "emb1",
	})
	if err != nil {
		t.Fatalf("NewKnowledgeCompilerComponent: %v", err)
	}
	out, err := c.Invoke(context.Background(), nil, map[string]any{
		"chunks":    []any{map[string]any{"id": "c1", "text": "Alpha is a Beta"}},
		"doc_id":    "d1",
		"tenant_id": "t1",
		"name":      "doc.pdf",
		"kb_id":     "kb9",
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if out["name"] != "doc.pdf" {
		t.Fatalf("output missing pass-through name: %v", out["name"])
	}
	if out["tenant_id"] != "t1" {
		t.Fatalf("output missing pass-through tenant_id: %v", out["tenant_id"])
	}
	if out["kb_id"] != "kb9" {
		t.Fatalf("output missing pass-through kb_id: %v", out["kb_id"])
	}
	// Absent keys must NOT be invented.
	if _, ok := out["dataset_id"]; ok {
		t.Fatalf("output must not invent absent pass-through keys")
	}
}

// groupResolverStub maps every requested group id to a fixed pair of template
// ids, standing in for the production DB-backed group service.
func groupResolverStub(_ context.Context, _ *gorm.DB, _ string, groupIDs []string) ([]string, error) {
	var out []string
	for _, g := range groupIDs {
		out = append(out, "tpl-"+g+"-a", "tpl-"+g+"-b")
	}
	return out, nil
}

// TestKnowledgeCompiler_GroupIDsResolvedToTemplateIDs is a regression: a
// compilation_template_group_id is resolved via the installed GroupResolver to
// its concrete template ids, and each template is compiled as its own spec and
// stamped with its producing template id. Group-only configs must not silently
// miss compilation_template_ids.
func TestKnowledgeCompiler_GroupIDsResolvedToTemplateIDs(t *testing.T) {
	installMockDeps(t)
	// The group resolves to two concrete template ids; each is compiled as its
	// own spec, so the TemplateResolver must return a valid kind for them.
	// Override the package stub and restore it afterward.
	common.SetTemplateResolver(func(ctx context.Context, db *gorm.DB, tenantID, templateID string) (common.TemplateInfo, error) {
		kind := templateID
		if strings.HasPrefix(templateID, "tpl-grp1") {
			kind = "structure"
		}
		return common.TemplateInfo{ID: templateID, Kind: kind, Config: map[string]any{}}, nil
	})
	t.Cleanup(func() { common.SetTemplateResolver(testTemplateResolver) })

	common.SetGroupResolver(groupResolverStub)
	t.Cleanup(func() { common.SetGroupResolver(testGroupResolver) })

	// compilation_template_group_id (not the obsolete plural list) selects the
	// group; compilation_template_id is absent so the group path is taken.
	c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{
		"compilation_template_group_id": "grp1",
		"llm_id":                        "llm1",
		"embedding_model":               "emb1",
	})
	if err != nil {
		t.Fatalf("NewKnowledgeCompilerComponent: %v", err)
	}
	out, err := c.Invoke(context.Background(), nil, map[string]any{
		"chunks":    []any{map[string]any{"id": "c1", "text": "Alpha is a Beta"}},
		"doc_id":    "d1",
		"tenant_id": "t1",
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	want := map[string]bool{"tpl-grp1-a": true, "tpl-grp1-b": true}
	seen := map[string]bool{}
	checked := 0
	for _, r := range out["chunks"].([]any) {
		cm := r.(map[string]any)
		// No parser_config is supplied, so InferType returns "list" and the
		// structure variant stamps compile_kwd="list" (not "structure").
		if cm["compile_kwd"] != "graph" {
			continue
		}
		checked++
		var got []string
		switch v := cm["compilation_template_ids"].(type) {
		case []any:
			for _, e := range v {
				got = append(got, e.(string))
			}
		case []string:
			got = v
		}
		// Each product is stamped with the single template id that produced it.
		if len(got) != 1 || !want[got[0]] {
			t.Fatalf("compiled chunk %v: compilation_template_ids = %v, want exactly one of %v", cm["id"], got, want)
		}
		seen[got[0]] = true
	}
	if checked == 0 {
		t.Fatalf("no compiled chunks inspected (compile_kwd=list expected); assertion was vacuous")
	}
	// Both resolved template ids must appear across the products.
	for id := range want {
		if !seen[id] {
			t.Fatalf("resolved template id %q was never stamped on any product", id)
		}
	}
}

// TestKnowledgeCompiler_GroupIDsWithoutResolverFailsLoud is the companion
// regression: a group-only config with no GroupResolver installed must fail
// loudly (surfacing the misconfiguration) rather than silently emitting rows
// that miss compilation_template_ids.
func TestKnowledgeCompiler_GroupIDsWithoutResolverFailsLoud(t *testing.T) {
	installMockDeps(t)
	common.SetGroupResolver(nil) // ensure no resolver is installed

	c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{
		"compilation_template_group_id": "grp1",
		"llm_id":                        "llm1",
		"embedding_model":               "emb1",
	})
	if err != nil {
		t.Fatalf("NewKnowledgeCompilerComponent: %v", err)
	}
	_, err = c.Invoke(context.Background(), nil, map[string]any{
		"chunks":    []any{map[string]any{"id": "c1", "text": "Alpha is a Beta"}},
		"doc_id":    "d1",
		"tenant_id": "t1",
	})
	if err == nil {
		t.Fatalf("Invoke succeeded with group ids but no GroupResolver; it must fail loudly instead of dropping compilation_template_ids")
	}
	if !strings.Contains(err.Error(), "GroupResolver") {
		t.Fatalf("error %q does not mention GroupResolver", err.Error())
	}
}

// testTemplateResolver / testGroupResolver are the package-wide stub resolvers
// installed by TestMain. The stub maps the template id 1:1 onto the template
// kind, which lets tests resolve arbitrary synthetic ids (e.g. "tpl-structure")
// to a kind. Tests must pass a TEMPLATE ID, never a variant name, as
// compilation_template_id; use installVariantTemplateResolver(t, variant) to
// register a synthetic "tpl-<variant>" id that maps to the desired kind.
// Production wiring installs the real DB-backed resolvers (see
// internal/ingestion/task/knowledge_compiler_wiring.go).
var testTemplateResolver common.TemplateResolver = func(ctx context.Context, db *gorm.DB, tenantID, templateID string) (common.TemplateInfo, error) {
	return common.TemplateInfo{ID: templateID, Kind: templateID, Config: map[string]any{}}, nil
}

// installVariantTemplateResolver wires a template resolver so the synthetic
// template id "tpl-<variant>" resolves to Kind <variant>. This lets a test
// select a compiler variant through the production id -> kind -> variant path
// (resolveTemplateSpecs -> KindToVariant) instead of misusing the variant name
// as the compilation_template_id. Any other template id is delegated to the
// package default; the default is restored on cleanup.
func installVariantTemplateResolver(t *testing.T, variant string) {
	t.Helper()
	prev := testTemplateResolver
	common.SetTemplateResolver(func(ctx context.Context, db *gorm.DB, tenantID, templateID string) (common.TemplateInfo, error) {
		if templateID == "tpl-"+variant {
			return common.TemplateInfo{ID: templateID, Kind: variant, Config: map[string]any{}}, nil
		}
		return prev(ctx, db, tenantID, templateID)
	})
	t.Cleanup(func() { common.SetTemplateResolver(testTemplateResolver) })
}

var testGroupResolver common.GroupResolver = func(ctx context.Context, db *gorm.DB, tenantID string, groupIDs []string) ([]string, error) {
	return groupIDs, nil
}

// TestKnowledgeCompiler_RegistryResolvesUnifiedName locks the unified-name
// contract: the knowledge-compilation node is registered under "Compiler"
// (matching the Python side rag/flow/compiler/compiler.py component_name), so
// both a Python-saved canvas and Go's built-in ingestion templates resolve to
// the same KnowledgeCompilerComponent through runtime.DefaultRegistry.
func TestKnowledgeCompiler_RegistryResolvesUnifiedName(t *testing.T) {
	factory, category, _, ok := runtime.DefaultRegistry.Lookup("Compiler")
	if !ok {
		t.Fatal("runtime registry has no component \"Compiler\"; the Python canvas and Go templates both use this name")
	}
	if category != runtime.CategoryIngestion {
		t.Fatalf("component \"Compiler\" category = %q, want %q", category, runtime.CategoryIngestion)
	}
	c, err := factory("Compiler", map[string]any{"compilation_template_id": "tree", "llm_id": "llm1", "embedding_model": "emb1"})
	if err != nil {
		t.Fatalf("factory(\"Compiler\"): %v", err)
	}
	if _, ok := c.(*KnowledgeCompilerComponent); !ok {
		t.Fatalf("factory(\"Compiler\") produced %T, want *KnowledgeCompilerComponent", c)
	}
}

// TestKnowledgeCompiler_TenantFromGlobals locks the tenant-resolution contract:
// in the production canvas run the run-level tenant_id lives in the shared
// CanvasState.Globals bag (seeded by the pipeline at run start), not necessarily
// in the KnowledgeCompiler's own input map. The component must resolve it through
// globals.GlobalOrInput; otherwise the template/group lookup gets an empty tenant
// and fails with "compilation_template_group ... not found for tenant".
func TestKnowledgeCompiler_TenantFromGlobals(t *testing.T) {
	// Attach a CanvasState to the context and seed the run-level tenant id into
	// the global bag, as the pipeline does at run start.
	ctx := runtime.WithState(context.Background(), runtime.NewCanvasState("run-id", "sess-id"))
	globals.SeedIngestionGlobals(ctx, map[string]any{"tenant_id": "tenant-from-globals"})

	// Install a template resolver that records the tenant id it is called with.
	var gotTenant string
	prev := testTemplateResolver
	common.SetTemplateResolver(func(ctx context.Context, db *gorm.DB, tenantID, templateID string) (common.TemplateInfo, error) {
		gotTenant = tenantID
		return common.TemplateInfo{ID: templateID, Kind: "structure", Config: map[string]any{}}, nil
	})
	t.Cleanup(func() { common.SetTemplateResolver(prev) })

	c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{"compilation_template_id": "tpl-x"})
	if err != nil {
		t.Fatalf("construct: %v", err)
	}

	// Invoke without tenant_id in the input map; the tenant must come from the
	// global bag. The template resolution (and thus gotTenant) happens early in
	// Invoke, before the variant's LLM/embedding deps are exercised — which is
	// all this test needs to assert.
	_, _ = c.Invoke(ctx, nil, map[string]any{
		"llm_id":          "llm1",
		"chunks":          []any{map[string]any{"id": "c1", "text": "alpha beta"}},
		"embedding_model": "emb1",
	})
	if gotTenant != "tenant-from-globals" {
		t.Fatalf("template resolver saw tenant %q, want %q (tenant_id must be read from CanvasState.Globals)", gotTenant, "tenant-from-globals")
	}
}

func TestKnowledgeCompilerUsesDatasetEmbeddingModelFromContext(t *testing.T) {
	installVariantTemplateResolver(t, "structure")
	wantModel := "dataset-embedding-model"
	var gotModel string
	stop := errors.New("stop after dependency resolution")
	common.SetDepsResolver(func(_ context.Context, _, _, embeddingModel string) (common.Deps, error) {
		gotModel = embeddingModel
		return common.Deps{}, stop
	})
	t.Cleanup(func() { common.SetDepsResolver(nil) })

	c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{"compilation_template_id": "tpl-structure"})
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	_, err = c.Invoke(WithDatasetEmbeddingModel(context.Background(), wantModel), nil, map[string]any{
		"tenant_id": "tenant-1",
		"chunks":    []any{map[string]any{"id": "chunk-1", "text": "source text"}},
	})
	if !errors.Is(err, stop) {
		t.Fatalf("Invoke error = %v, want dependency resolver stop", err)
	}
	if gotModel != wantModel {
		t.Fatalf("embedding model = %q, want %q", gotModel, wantModel)
	}
}

func TestOverlayTemplateConfigWikiPlanFromMode(t *testing.T) {
	boolPtr := func(value bool) *bool { return &value }

	cases := []struct {
		name    string
		initial *bool
		cfg     map[string]any
		want    *bool
		wantErr bool
	}{
		{
			name: "template_mode_topic_maps_to_plan",
			cfg:  map[string]any{"mode": "topic"},
			want: boolPtr(true),
		},
		{
			name: "template_mode_entity_maps_to_no_plan",
			cfg:  map[string]any{"mode": "entity"},
			want: boolPtr(false),
		},
		{
			name:    "template_mode_overrides_old_baked_plan_false",
			initial: boolPtr(false),
			cfg:     map[string]any{"mode": "topic", "plan": false},
			want:    boolPtr(true),
		},
		{
			name:    "template_mode_overrides_legacy_plan_true",
			initial: boolPtr(true),
			cfg:     map[string]any{"mode": "entity"},
			want:    boolPtr(false),
		},
		{
			name: "legacy_template_plan",
			cfg:  map[string]any{"plan": true},
			want: boolPtr(true),
		},
		{
			name: "legacy_template_no_plan",
			cfg:  map[string]any{"no_plan": true, "plan": true},
			want: boolPtr(false),
		},
		{
			name:    "explicit_dsl_false_overrides_legacy_template_plan",
			initial: boolPtr(false),
			cfg:     map[string]any{"plan": true},
			want:    boolPtr(false),
		},
		{
			name:    "explicit_dsl_true_overrides_legacy_no_plan",
			initial: boolPtr(true),
			cfg:     map[string]any{"no_plan": true},
			want:    boolPtr(true),
		},
		{
			name: "default_no_plan",
			cfg:  map[string]any{},
			want: nil,
		},
		{
			name:    "invalid_template_mode_errors",
			cfg:     map[string]any{"mode": "graph"},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			param := common.Param{Plan: tc.initial}
			err := overlayTemplateConfig(&param, tc.cfg)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("overlayTemplateConfig: %v", err)
			}
			if tc.want == nil {
				if param.Plan != nil {
					t.Fatalf("Plan = %v, want nil", *param.Plan)
				}
				return
			}
			if param.Plan == nil || *param.Plan != *tc.want {
				t.Fatalf("Plan = %v, want %v", param.Plan, *tc.want)
			}
		})
	}
}

// TestKnowledgeCompiler_BuildInputsAcceptsMapSliceChunks locks the chunk-carrier
// contract: the upstream chunker hands chunks over as []map[string]any (see the
// chunk map shape {"id","text","doc_type_kwd","tk_nums"} observed from
// the running pipeline), not as []any of map. buildInputs must accept both
// shapes; a strict []any assertion alone would silently drop every chunk and
// leave the knowledge compiler with empty input (compiling nothing yet still
// reporting success).
func TestKnowledgeCompiler_BuildInputsAcceptsMapSliceChunks(t *testing.T) {
	in, err := buildInputs(map[string]any{
		"chunks": []map[string]any{
			{"id": "c1", "text": "《三国演义》"},
			{"id": "c2", "text": "滚滚长江东逝水"},
		},
	}, common.Param{})
	if err != nil {
		t.Fatalf("buildInputs: %v", err)
	}
	if len(in.Chunks) != 2 {
		t.Fatalf("buildInputs produced %d chunks, want 2 (upstream sends []map[string]any)", len(in.Chunks))
	}
	if in.Chunks[0].ID != "c1" || in.Chunks[0].Text != "《三国演义》" {
		t.Fatalf("chunk[0] = %+v, want id=c1 text=《三国演义》", in.Chunks[0])
	}

	// The legacy []any-of-map shape must still work.
	in2, err := buildInputs(map[string]any{
		"chunks": []any{map[string]any{"id": "x", "text": "t"}},
	}, common.Param{})
	if err != nil {
		t.Fatalf("buildInputs ([]any): %v", err)
	}
	if len(in2.Chunks) != 1 || in2.Chunks[0].ID != "x" {
		t.Fatalf("buildInputs ([]any) produced %+v, want 1 chunk id=x", in2.Chunks)
	}
}

// TestProductsToChunkDocs_WikiPageAndSectionRoles locks the page/section
// discriminator (type_kwd) and the schema-column contract: Markdown stays in
// content_with_weight without a duplicate body column or non-schema fields.
func TestProductsToChunkDocs_WikiPageAndSectionRoles(t *testing.T) {
	page := common.Product{
		ID: "page-id", DocID: "d1", TenantID: "t1", Variant: common.VariantWiki,
		Content: "# Alpha\n\n**Body** links to [Beta](artifact/kb1/entity/beta).", ParentID: "",
		Meta: map[string]any{"kind": "page", "slug": "entity/alpha", "title": "Alpha", "page_type": "entity", "summary": "Body", "source_chunk_ids": []string{"c1"}},
	}
	section := common.Product{
		ID: "section-id", DocID: "d1", TenantID: "t1", Variant: common.VariantWiki,
		Content: "Section body", ParentID: "page-id",
		Meta: map[string]any{"kind": "section", "slug": "overview", "page_slug": "entity/alpha", "section_level": 1, "source_chunk_ids": []string{"c1"}},
	}
	docs, err := productsToChunkDocs([]common.Product{page, section}, "")
	if err != nil {
		t.Fatalf("productsToChunkDocs: %v", err)
	}
	var pageKWD, sectionKWD string
	var sectionParent, pageBody, sectionBody string
	for _, d := range docs {
		row := d.ToMap()
		indexdoc.RenameTextToContentWithWeight(row)
		if compiled, _ := d.GetExtraString("compile_kwd"); compiled != "wiki" {
			t.Fatalf("compile_kwd = %q, want wiki", compiled)
		}
		for _, field := range []string{"compilation_template_kind_kwd", "page_type_kwd"} {
			if _, exists := d.Extra[field]; exists {
				t.Fatalf("retired field %s was written", field)
			}
		}
		// type_kwd distinguishes pages from sections within compile_kwd=wiki.
		kind, _ := d.GetExtraString("type_kwd")
		if kind == "wiki_page" {
			pageKWD = kind
			pageBody, _ = row["content_with_weight"].(string)
			if summary, _ := d.GetExtraString("summary_with_weight"); summary != "Body" {
				t.Errorf("page summary_with_weight = %q, want Body", summary)
			}
			// Python's page row has only title_tks; the Infinity writer folds
			// title_sm_tks into docnm.
			if _, ok := d.ToMap()["title_sm_tks"]; ok {
				t.Errorf("page row must not carry title_sm_tks (docnm would become map-order dependent)")
			}
		}
		if kind == "wiki_section" {
			sectionKWD = kind
			sectionParent, _ = d.GetExtraString("parent_kwd")
			sectionBody, _ = row["content_with_weight"].(string)
		}
		if _, ok := row["md_with_weight"]; ok {
			t.Error("Wiki rows must not duplicate the body in md_with_weight")
		}
		// No Go-only field: Infinity rejects an unknown column.
		for k := range d.Extra {
			if strings.HasPrefix(k, "kc_") {
				t.Errorf("compiled row carries the non-schema field %q", k)
			}
		}
		if _, ok := d.GetExtraString("tenant_id"); ok {
			t.Errorf("compiled row must not carry tenant_id (not a chunk column)")
		}
	}
	if pageKWD != "wiki_page" {
		t.Errorf("page type_kwd = %q, want wiki_page", pageKWD)
	}
	if sectionKWD != "wiki_section" {
		t.Errorf("section type_kwd = %q, want wiki_section (schema-backed page/section discriminator)", sectionKWD)
	}
	if sectionParent != "page-id" {
		t.Errorf("section parent_kwd = %q, want page-id", sectionParent)
	}
	if pageBody != page.Content {
		t.Errorf("page content_with_weight = %q, want %q", pageBody, page.Content)
	}
	if sectionBody != section.Content {
		t.Errorf("section content_with_weight = %q, want %q", sectionBody, section.Content)
	}
}

// The hypernode / hyperedge rows go through the same column applier as the
// entity / relation rows, so their two branches are pinned here: a mistyped key
// would not fail anything else — it would just leave the layer unqueryable.
func TestApplyStructureGraphColumnsWritesHypergraphRows(t *testing.T) {
	cases := []struct {
		name   string
		meta   map[string]any
		want   map[string]any
		absent []string
	}{
		{
			name: "hyperedge identifies its root",
			meta: map[string]any{
				"kind": "hyperedge", "name": "Ada Lovelace",
				"entity_type": "person", "depth": 1,
			},
			want: map[string]any{
				"type_kwd": "hyperedge",
				// Lowercased, so it joins the entity rows' name_kwd.
				"name_kwd":        "ada lovelace",
				"entity_type_kwd": "person",
				"depth_int":       1,
			},
		},
		{
			name: "hypernode carries its role, path and membership",
			meta: map[string]any{
				"kind": "hypernode", "node_role": "key",
				"path": "person:born_in.place:name", "prop": "name",
				"hyperedge_ids": []string{"e1", "e2"}, "depth": 1,
			},
			want: map[string]any{
				"type_kwd":      "hypernode",
				"node_role_kwd": "key",
				"path_kwd":      "person:born_in.place:name",
				"prop_kwd":      "name",
				"depth_int":     1,
			},
			// A hypernode is keyed on (path, value) alone and can be shared by
			// several roots, so one root's name would be wrong, not merely
			// redundant.
			absent: []string{"name_kwd", "entity_type_kwd"},
		},
	}
	for _, tc := range cases {
		doc := &schema.ChunkDoc{}
		if err := applyVariantColumns(doc, common.Product{
			Variant: common.VariantStructure,
			Meta:    tc.meta,
		}, variantTokenizer()); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		out := doc.ToMap()
		for key, want := range tc.want {
			if got := out[key]; fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("%s: %s = %v, want %v", tc.name, key, got, want)
			}
		}
		for _, key := range tc.absent {
			if _, ok := out[key]; ok {
				t.Errorf("%s: %s must not be written", tc.name, key)
			}
		}
	}
}

// hyperedge_ids is the membership relation (E(n) in the paper). It has to survive
// as a list: a single value would make a shared hypernode look like it belongs to
// exactly one block. A string list arrives as []string (decodeExtraValue tries the
// string-slice shape before the generic one), which is the shape the engines'
// filter layer takes for a list-valued column.
func TestHyperedgeIDsAreWrittenAsAList(t *testing.T) {
	doc := &schema.ChunkDoc{}
	if err := applyVariantColumns(doc, common.Product{
		Variant: common.VariantStructure,
		Meta: map[string]any{
			"kind": "hypernode", "node_role": "value",
			"hyperedge_ids": []string{"e1", "e2", "e3"},
		},
	}, variantTokenizer()); err != nil {
		t.Fatal(err)
	}
	ids, ok := doc.ToMap()["hyperedge_ids"].([]string)
	if !ok {
		t.Fatalf("hyperedge_ids = %#v, want a string list", doc.ToMap()["hyperedge_ids"])
	}
	if len(ids) != 3 {
		t.Fatalf("hyperedge_ids = %v, want 3 members", ids)
	}
}

// An entity row must not grow the hypergraph columns: the two layers are
// separate, and a leaked key would make an entity filter match a hypernode.
func TestEntityRowsDoNotCarryHypergraphColumns(t *testing.T) {
	doc := &schema.ChunkDoc{}
	if err := applyVariantColumns(doc, common.Product{
		Variant: common.VariantStructure,
		Meta: map[string]any{
			"kind": "entity", "name": "Ada Lovelace", "entity_type": "person",
			"node_role": "key", "hyperedge_ids": []string{"e1"},
		},
	}, variantTokenizer()); err != nil {
		t.Fatal(err)
	}
	out := doc.ToMap()
	for _, key := range []string{"node_role_kwd", "hyperedge_ids", "path_kwd"} {
		if _, ok := out[key]; ok {
			t.Errorf("entity row carries %s", key)
		}
	}
	if out["name_kwd"] != "ada lovelace" || out["entity_type_kwd"] != "person" {
		t.Errorf("entity row = %v", out)
	}
}

// TestMain installs the stub resolvers for the variant unit tests.
func TestMain(m *testing.M) {
	common.SetTemplateResolver(testTemplateResolver)
	common.SetGroupResolver(testGroupResolver)
	os.Exit(m.Run())
}

// installBuiltinCompilerResolver installs a stub builtin resolver whose ids map
// onto the graph fixture config, and restores the package default on cleanup.
func installBuiltinCompilerResolver(t *testing.T, configs map[string]map[string]any) {
	t.Helper()
	common.SetBuiltinCompilerResolver(func(_ context.Context, id string) (common.TemplateInfo, error) {
		cfg, ok := configs[id]
		if !ok {
			return common.TemplateInfo{}, fmt.Errorf("unknown builtin compiler %q", id)
		}
		return common.TemplateInfo{ID: id, Kind: "knowledge_graph", Config: cfg}, nil
	})
	t.Cleanup(func() { common.SetBuiltinCompilerResolver(nil) })
}

// TestResolveTemplateSpecsPrefersBuiltinCompiler locks the selector priority:
// builtin_compiler_id wins over compilation_template_id (and over a group), and
// the tenant template table is never consulted for it.
func TestResolveTemplateSpecsPrefersBuiltinCompiler(t *testing.T) {
	common.SetTemplateResolver(func(context.Context, *gorm.DB, string, string) (common.TemplateInfo, error) {
		t.Fatal("template resolver must not be consulted when builtin_compiler_id is set")
		return common.TemplateInfo{}, nil
	})
	t.Cleanup(func() { common.SetTemplateResolver(testTemplateResolver) })
	installBuiltinCompilerResolver(t, map[string]map[string]any{"builtin-graph": graphParserConfig()})

	param, err := common.ParseParam(map[string]any{
		"builtin_compiler_id":     "builtin-graph",
		"compilation_template_id": "tpl-structure",
	})
	if err != nil {
		t.Fatalf("ParseParam: %v", err)
	}
	specs, err := resolveTemplateSpecs(context.Background(), nil, "t1", param)
	if err != nil {
		t.Fatalf("resolveTemplateSpecs: %v", err)
	}
	if len(specs) != 1 || specs[0].ID != "builtin-graph" || specs[0].Kind != "knowledge_graph" {
		t.Fatalf("specs = %+v, want the builtin definition", specs)
	}
	if _, ok := specs[0].Config["entity"]; !ok {
		t.Fatalf("builtin config lost its entity section: %v", specs[0].Config)
	}
}

// TestResolveTemplateSpecsNarrowsFields covers the per-run narrowing on the
// builtin path: the resolved config is narrowed before any variant sees it, an
// unknown type fails loudly, and a missing resolver is reported.
func TestResolveTemplateSpecsNarrowsFields(t *testing.T) {
	installBuiltinCompilerResolver(t, map[string]map[string]any{"builtin-graph": graphParserConfig()})

	param, err := common.ParseParam(map[string]any{
		"builtin_compiler_id": "builtin-graph",
		"fields":              []any{"project"},
		"relation_fields":     []any{},
	})
	if err != nil {
		t.Fatalf("ParseParam: %v", err)
	}
	specs, err := resolveTemplateSpecs(context.Background(), nil, "t1", param)
	if err != nil {
		t.Fatalf("resolveTemplateSpecs: %v", err)
	}
	if _, ok := specs[0].Config["relation"]; ok {
		t.Fatalf("relation section = %v, want removed by an empty relation_fields list", specs[0].Config["relation"])
	}
	entity, ok := specs[0].Config["entity"].(map[string]any)
	if !ok {
		t.Fatalf("entity section = %T, want map", specs[0].Config["entity"])
	}
	fields, _ := entity["fields"].([]any)
	if len(fields) != 1 {
		t.Fatalf("entity fields = %v, want only the project type", fields)
	}

	bad, err := common.ParseParam(map[string]any{
		"builtin_compiler_id": "builtin-graph",
		"fields":              []any{"nope"},
	})
	if err != nil {
		t.Fatalf("ParseParam: %v", err)
	}
	if _, err := resolveTemplateSpecs(context.Background(), nil, "t1", bad); err == nil {
		t.Fatal("narrowing to an undefined field type must fail instead of compiling nothing")
	}

	common.SetBuiltinCompilerResolver(nil)
	if _, err := resolveTemplateSpecs(context.Background(), nil, "t1", param); err == nil || !strings.Contains(err.Error(), "BuiltinCompilerResolver") {
		t.Fatalf("error = %v, want a missing BuiltinCompilerResolver", err)
	}
}

// TestKnowledgeCompiler_BuiltinCompilerEndToEnd runs a builtin compiler through
// Invoke without any tenant template: the compile must produce entities and,
// with relation_fields emptied, skip the relation stage entirely.
func TestKnowledgeCompiler_BuiltinCompilerEndToEnd(t *testing.T) {
	installMockDeps(t)
	common.SetTemplateResolver(func(context.Context, *gorm.DB, string, string) (common.TemplateInfo, error) {
		t.Fatal("template resolver must not be consulted for a builtin compiler")
		return common.TemplateInfo{}, nil
	})
	t.Cleanup(func() { common.SetTemplateResolver(testTemplateResolver) })
	installBuiltinCompilerResolver(t, map[string]map[string]any{"builtin-graph": graphParserConfig()})

	c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{
		"builtin_compiler_id": "builtin-graph",
		"relation_fields":     []any{},
		"llm_id":              "llm1",
		"embedding_model":     "emb1",
	})
	if err != nil {
		t.Fatalf("NewKnowledgeCompilerComponent: %v", err)
	}
	out, err := c.Invoke(context.Background(), nil, map[string]any{
		"chunks": []any{
			map[string]any{"id": "c1", "text": "Alpha is a Beta"},
			map[string]any{"id": "c2", "text": "Beta related to Gamma"},
		},
		"doc_id":     "d1",
		"tenant_id":  "t1",
		"dataset_id": "ds1",
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks := out["chunks"].([]any)
	// 2 input chunks + 3 entities; the relation stage is skipped because the
	// narrowed template declares no relation section.
	entities, relations := 0, 0
	for _, raw := range chunks {
		cm, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		switch cm["type_kwd"] {
		case "entity":
			entities++
		case "relation":
			relations++
		}
	}
	if entities != 3 || relations != 0 {
		t.Fatalf("entities = %d, relations = %d, want 3 / 0 (relation_fields emptied)", entities, relations)
	}
	for _, raw := range chunks {
		cm, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		var ids []string
		switch v := cm["compilation_template_ids"].(type) {
		case []string:
			ids = v
		case []any:
			for _, e := range v {
				if s, ok := e.(string); ok {
					ids = append(ids, s)
				}
			}
		}
		if len(ids) == 1 && ids[0] == "builtin-graph" {
			return
		}
	}
	t.Fatalf("no compiled row was stamped with the builtin compiler id: %v", chunks)
}
