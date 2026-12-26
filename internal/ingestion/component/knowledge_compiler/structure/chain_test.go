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
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

func relRow(id, from, to string) common.Product {
	return common.Product{
		ID:      id,
		Content: payloadJSON(map[string]any{"type": "linked", "source": from, "target": to}),
		Meta:    map[string]any{"kind": "relation", "from": from, "to": to, "source_chunk_ids": []string{"c1"}},
	}
}

func entRow(id, name string) common.Product {
	return common.Product{
		ID:      id,
		Content: payloadJSON(map[string]any{"type": "letter", "name": name}),
		Meta:    map[string]any{"kind": "entity", "name": name, "source_chunk_ids": []string{"c1"}},
	}
}

func TestChainDetectViolations(t *testing.T) {
	// Clean chain: no issues.
	clean := []chainEdge{{"A", "B"}, {"B", "C"}, {"C", "D"}}
	if got := chainDetectViolations(clean); len(got) != 0 {
		t.Fatalf("clean chain flagged: %v", got)
	}

	bad := []chainEdge{
		{"A", "A"}, // self-loop
		{"A", "B"}, // fan-out partner + cycle member
		{"A", "C"}, // fan-out partner
		{"B", "A"}, // cycle A→B→A
		{"X", "C"},
		{"Y", "C"}, // fan-in to C (together with A→C)
	}
	got := chainDetectViolations(bad)
	hasIssue := func(e chainEdge, substr string) bool {
		for _, iss := range got[e] {
			if strings.Contains(iss, substr) {
				return true
			}
		}
		return false
	}
	if !hasIssue(chainEdge{"A", "A"}, "self-loop") {
		t.Errorf("self-loop not detected: %v", got)
	}
	if !hasIssue(chainEdge{"A", "B"}, "fan-out") || !hasIssue(chainEdge{"A", "C"}, "fan-out") {
		t.Errorf("fan-out not detected on both A edges: %v", got)
	}
	if !hasIssue(chainEdge{"X", "C"}, "fan-in") || !hasIssue(chainEdge{"Y", "C"}, "fan-in") {
		t.Errorf("fan-in not detected on both C edges: %v", got)
	}
	if !hasIssue(chainEdge{"A", "B"}, "cycle") || !hasIssue(chainEdge{"B", "A"}, "cycle") {
		t.Errorf("cycle A↔B not detected: %v", got)
	}
	// Edges uninvolved in any issue must be absent.
	if _, ok := got[chainEdge{"A", "C"}]; ok && !hasIssue(chainEdge{"A", "C"}, "fan-out") {
		t.Errorf("unexpected issue content for A→C: %v", got)
	}
}

func TestChainSCCs(t *testing.T) {
	edges := []chainEdge{{"A", "B"}, {"B", "C"}, {"C", "A"}, {"C", "D"}, {"D", "E"}}
	sccs := chainSCCs(edges)
	if len(sccs) != 1 {
		t.Fatalf("expected exactly one SCC of size>=2, got %d: %v", len(sccs), sccs)
	}
	comp := sccs[0]
	if len(comp) != 3 || !comp["A"] || !comp["B"] || !comp["C"] {
		t.Fatalf("SCC = %v, want {A,B,C}", comp)
	}
}

// keepFirstChainChat keeps the Alpha→Beta edge whenever asked to correct.
type keepFirstChainChat struct{ calls int }

func (m *keepFirstChainChat) Chat(_ context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	m.calls++
	return &common.ChatResponse{Content: `{"keep":[{"from":"Alpha","to":"Beta"}]}`}, nil
}

type errChainChat struct{}

func (errChainChat) Chat(_ context.Context, _ common.ChatRequest) (*common.ChatResponse, error) {
	return nil, errors.New("llm down")
}

func TestValidateAndCorrectChainFanOut(t *testing.T) {
	rows := []common.Product{
		entRow("e-a", "Alpha"), entRow("e-b", "Beta"), entRow("e-g", "Gamma"),
		relRow("r-ab", "Alpha", "Beta"),
		relRow("r-ag", "Alpha", "Gamma"), // fan-out partner to be dropped
	}
	chat := &keepFirstChainChat{}
	deps := common.Deps{Chat: chat, Embed: hashEmbedder{dim: 8}}
	out := validateAndCorrectChain(context.Background(), deps, "llm1", rows, map[string]string{"c1": "Alpha links Beta and Gamma"}, TypeList)

	var sawAB, sawAG bool
	for _, row := range out {
		if row.ID == "r-ab" {
			sawAB = true
		}
		if row.ID == "r-ag" {
			sawAG = true
		}
	}
	if !sawAB || sawAG {
		t.Fatalf("correction must keep Alpha→Beta and drop Alpha→Gamma: got %v", rowIDs(out))
	}
	if chat.calls != 1 {
		t.Fatalf("expected exactly 1 correction call (single batch, no combined conflicts), got %d", chat.calls)
	}
}

func TestValidateAndCorrectChainFailOpen(t *testing.T) {
	rows := []common.Product{
		relRow("r-ab", "Alpha", "Beta"),
		relRow("r-ag", "Alpha", "Gamma"),
	}
	deps := common.Deps{Chat: errChainChat{}, Embed: hashEmbedder{dim: 8}}
	out := validateAndCorrectChain(common.WithRetryDelay(context.Background(), time.Millisecond), deps, "llm1", rows, nil, TypeList)
	if len(out) != len(rows) {
		t.Fatalf("fail-open: LLM failure must return the input untouched (%d vs %d)", len(out), len(rows))
	}

	// Non-chain kinds skip validation entirely (no LLM call possible).
	deps2 := common.Deps{Chat: errChainChat{}}
	out2 := validateAndCorrectChain(common.WithRetryDelay(context.Background(), time.Millisecond), deps2, "llm1", rows, nil, TypeHypergraph)
	if len(out2) != len(rows) {
		t.Fatalf("non-chain kind must pass through untouched")
	}
}

func rowIDs(rows []common.Product) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out
}

// The correction prompt carries each source chunk capped at
// chainCorrectionMaxChunkChars. The cap counts characters and must fall on a
// character boundary: a byte cut through a multi-byte character puts invalid
// UTF-8 into the prompt.
func TestChainGatherChunkTextCapsOnCharacterBoundary(t *testing.T) {
	rows := []common.Product{{Meta: map[string]any{"source_chunk_ids": []string{"cjk", "ascii", "short"}}}}
	// "x" plus 3-byte characters puts byte 8196 inside a character.
	long := "x" + strings.Repeat("数", chainCorrectionMaxChunkChars+100)
	short := strings.Repeat("数", 3000) // 9000 bytes, under the character cap
	got := chainGatherChunkText(rows, map[string]string{
		"cjk":   long,
		"ascii": strings.Repeat("a", chainCorrectionMaxChunkChars+100),
		"short": short,
	})
	if len(got) != 3 {
		t.Fatalf("gathered %d chunks, want 3", len(got))
	}
	if !utf8.ValidString(got[0][1]) {
		t.Fatalf("capped chunk is not valid UTF-8: ends in %q", got[0][1][len(got[0][1])-4:])
	}
	if n := utf8.RuneCountInString(got[0][1]); n != chainCorrectionMaxChunkChars {
		t.Fatalf("capped chunk has %d characters, want %d", n, chainCorrectionMaxChunkChars)
	}
	if n := len(got[1][1]); n != chainCorrectionMaxChunkChars {
		t.Fatalf("capped ASCII chunk has %d characters, want %d", n, chainCorrectionMaxChunkChars)
	}
	if got[2][1] != short {
		t.Fatalf("a %d-character chunk was shortened to %d characters", utf8.RuneCountInString(short), utf8.RuneCountInString(got[2][1]))
	}
}
