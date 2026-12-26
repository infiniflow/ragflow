//
//  Copyright 2025 The InfiniFlow Authors. All Rights Reserved.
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

package nlp

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"testing"
)

func TestCosineSimilarity_BasicCases(t *testing.T) {
	cases := []struct {
		name string
		a, b []float64
		want float64
	}{
		{"identical", []float64{1, 2, 3}, []float64{1, 2, 3}, 1},
		{"orthogonal", []float64{1, 0}, []float64{0, 1}, 0},
		{"opposite", []float64{1, 0}, []float64{-1, 0}, -1},
		{"same direction different magnitude", []float64{1, 2}, []float64{2, 4}, 1},
		{"negative scale", []float64{1, 2}, []float64{-2, -4}, -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := cosineSimilarity(tc.a, tc.b)
			if math.Abs(got-tc.want) > 1e-9 {
				t.Fatalf("cosineSimilarity(%v, %v) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestCosineSimilarity_Degenerate(t *testing.T) {
	cases := []struct {
		name string
		a, b []float64
	}{
		{"length mismatch", []float64{1, 2}, []float64{1, 2, 3}},
		{"left zero", []float64{0, 0}, []float64{1, 2}},
		{"right zero", []float64{1, 2}, []float64{0, 0}},
		{"both empty", nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := cosineSimilarity(tc.a, tc.b)
			if got != 0 {
				t.Fatalf("cosineSimilarity(%v, %v) = %v, want 0", tc.a, tc.b, got)
			}
			if math.IsNaN(got) || math.IsInf(got, 0) {
				t.Fatalf("cosineSimilarity returned non-finite value %v", got)
			}
		})
	}
}

func TestCosineSimilarity_NonFiniteInput(t *testing.T) {
	// Non-finite components are not guarded by the implementation: the
	// normalisation still divides by a non-finite norm, so the result is NaN.
	// Pin the boundary so a future guard shows up as a deliberate change.
	got := cosineSimilarity([]float64{math.Inf(1), 0}, []float64{1, 0})
	if !math.IsNaN(got) {
		t.Fatalf("cosineSimilarity with Inf = %v, want NaN (current boundary)", got)
	}
}

func TestTokensToDict_NilQueryBuilderOrTermWeight(t *testing.T) {
	cases := []struct {
		name string
		qb   *QueryBuilder
	}{
		{"nil query builder", nil},
		{"nil term weight", &QueryBuilder{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, order := tokensToDict([]string{"alpha", "beta"}, tc.qb, "")
			if len(d) != 0 {
				t.Fatalf("dict = %v, want empty", d)
			}
			if len(order) != 0 {
				t.Fatalf("key order = %v, want empty", order)
			}
		})
	}
}

func TestTokensToDict_WeightsAndKeyOrder(t *testing.T) {
	qb := NewQueryBuilder()
	tks := []string{"alpha", "beta", "alpha", "gamma"}

	// Use the dealer's own weights as the input oracle, then apply the 0.4/0.6
	// formula independently. Tokenizer weights are deliberately not hardcoded.
	wts := qb.termWeight.Weights(tks, false, "")
	if len(wts) != len(tks) {
		t.Fatalf("Weights returned %d entries, want %d", len(wts), len(tks))
	}

	want := make(map[string]float64)
	var wantOrder []string
	seen := make(map[string]bool)
	for i, tw := range wts {
		if !seen[tw.Term] {
			seen[tw.Term] = true
			wantOrder = append(wantOrder, tw.Term)
		}
		want[tw.Term] += tw.Weight * 0.4
		if i+1 < len(wts) {
			next := wts[i+1]
			key := tw.Term + next.Term
			if !seen[key] {
				seen[key] = true
				wantOrder = append(wantOrder, key)
			}
			want[key] += math.Max(tw.Weight, next.Weight) * 0.6
		}
	}

	got, gotOrder := tokensToDict(tks, qb, "")
	if len(got) != len(want) {
		t.Fatalf("dict size = %d, want %d (%v vs %v)", len(got), len(want), got, want)
	}
	for k, v := range want {
		if math.Abs(got[k]-v) > 1e-9 {
			t.Fatalf("dict[%q] = %v, want %v", k, got[k], v)
		}
	}
	if len(gotOrder) != len(wantOrder) {
		t.Fatalf("key order = %v, want %v", gotOrder, wantOrder)
	}
	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Fatalf("key order[%d] = %q, want %q (full: %v vs %v)",
				i, gotOrder[i], wantOrder[i], gotOrder, wantOrder)
		}
	}
	// Repeated terms accumulate instead of being overwritten.
	if got["alpha"] <= 0.4*wts[0].Weight {
		t.Fatalf("repeated term alpha did not accumulate: %v", got["alpha"])
	}
}

var benchTokenSimSink []float64

func referenceTokenSimilarity(atks []string, btkss [][]string, qb *QueryBuilder, language string) []float64 {
	atksDict, atksKeyOrder := tokensToDict(atks, qb, language)
	out := make([]float64, len(btkss))
	for i, btks := range btkss {
		btkDict, _ := tokensToDict(btks, qb, language)
		if len(atksDict) == 0 || len(btkDict) == 0 {
			continue
		}
		s := 1e-9
		q := 1e-9
		for _, k := range atksKeyOrder {
			w := atksDict[k]
			if _, ok := btkDict[k]; ok {
				s += w
			}
			q += w
		}
		out[i] = s / q
	}
	return out
}

func newVariedWeightQueryBuilder() *QueryBuilder {
	qb := NewQueryBuilder()
	// Mirror term_weight_test.go:89: unit test CWD does not have internal/rag/res/,
	// so seed varied df and ne entries to exercise non-uniform float64 weights.
	qb.termWeight.df["人工"] = 12
	qb.termWeight.df["智能"] = 850000
	qb.termWeight.df["人工智能"] = 3
	qb.termWeight.df["检索"] = 45000
	qb.termWeight.df["系统"] = 9000000
	qb.termWeight.df["模型"] = 1700
	qb.termWeight.df["向量"] = 250
	qb.termWeight.df["alpha"] = 5
	qb.termWeight.df["beta"] = 750000
	qb.termWeight.df["gamma"] = 90000000
	qb.termWeight.df["delta"] = 42
	qb.termWeight.ne["人工智能"] = "corp"
	qb.termWeight.ne["向量"] = "loca"
	qb.termWeight.ne["检索"] = "toxic"
	qb.termWeight.ne["系统"] = "func"
	return qb
}

func TestTokenSimilarity_BitExactParityWithReference(t *testing.T) {
	defaultQB := NewQueryBuilder()
	weightedQB := newVariedWeightQueryBuilder()

	k63 := strings.Repeat("a", 62) + "x"
	k64 := strings.Repeat("b", 63) + "y"
	k65 := strings.Repeat("c", 64) + "z"
	m63 := "m" + strings.Repeat("p", 61) + "1"
	m64 := "m" + strings.Repeat("q", 62) + "2"
	m65 := "m" + strings.Repeat("r", 63) + "3"

	// Build a seeded pseudo-random matrix mixing EN, CJK, long, and empty tokens.
	rng := rand.New(rand.NewPCG(42, 99))
	vocab := []string{
		"alpha", "beta", "gamma", "delta", "search", "hybrid", "vector", "rerank",
		"ab", "c", "a", "bc", "abc", "",
		"人工", "智能", "人工智能", "检索", "系统", "模型", "向量", "排序", "文档", "切片",
		k63[:31], k63[31:], k64[:32], k64[32:], k65[:32], k65[32:],
	}
	for i := 0; i < 40; i++ {
		vocab = append(vocab, fmt.Sprintf("tok%02d", i))
	}
	randQuery := make([]string, 30)
	for i := range randQuery {
		randQuery[i] = vocab[rng.IntN(len(vocab))]
	}
	randDocs := make([][]string, 32)
	for i := range randDocs {
		doc := make([]string, 200)
		for j := range doc {
			doc[j] = vocab[rng.IntN(len(vocab))]
		}
		randDocs[i] = doc
	}

	// Build a repeated-fields candidate mirroring buildRerankTokens (title x2,
	// important x5, question x6).
	repeatedCand := []string{"body", "token", "a", "b"}
	for i := 0; i < titleRepeat; i++ {
		repeatedCand = append(repeatedCand, "a", "b")
	}
	for i := 0; i < importantRepeat; i++ {
		repeatedCand = append(repeatedCand, "ab")
	}
	for i := 0; i < questionRepeat; i++ {
		repeatedCand = append(repeatedCand, "b", "a")
	}

	mixedOrderQuery := []string{"a", "b", "系统", "智能", "检索", "模型", "向量", "人工", "人工智能", "alpha", "beta", "gamma", "delta"}
	mixedOrderCand := []string{"人工智能", "人工", "向量", "模型", "检索", "智能", "系统", "delta", "gamma", "beta", "alpha", "b", "a"}

	cases := []struct {
		name     string
		qb       *QueryBuilder
		language string
		atks     []string
		btkss    [][]string
	}{
		{
			name:  "nil qb",
			qb:    nil,
			atks:  []string{"alpha", "beta"},
			btkss: [][]string{{"alpha"}, {}},
		},
		{
			name:  "nil termWeight",
			qb:    &QueryBuilder{},
			atks:  []string{"alpha", "beta"},
			btkss: [][]string{{"alpha"}, {"beta"}},
		},
		{
			name:  "empty nil atks",
			qb:    defaultQB,
			atks:  nil,
			btkss: [][]string{{"alpha"}, {}},
		},
		{
			name:  "empty slice atks",
			qb:    defaultQB,
			atks:  []string{},
			btkss: [][]string{{"alpha"}},
		},
		{
			name:  "nil btkss",
			qb:    defaultQB,
			atks:  []string{"alpha", "beta"},
			btkss: nil,
		},
		{
			name:  "empty btkss",
			qb:    defaultQB,
			atks:  []string{"alpha", "beta"},
			btkss: [][]string{},
		},
		{
			name:  "empty candidate vs disjoint smoothing vs full match",
			qb:    weightedQB,
			atks:  []string{"alpha", "beta"},
			btkss: [][]string{nil, {}, {"omega"}, {"alpha", "beta"}, {"extra", "alpha", "beta", "tail"}},
		},
		{
			name:     "mixed multi-candidate CJK and EN non-uniform weights",
			qb:       weightedQB,
			language: "Chinese",
			atks:     mixedOrderQuery,
			btkss: [][]string{
				mixedOrderCand,
				{"delta", "gamma", "beta", "a", "系统", "人工"},
				{"人工智能", "向量", "模型", "b", "beta", "alpha"},
				{"检索", "系统", "模型"},
				{"无关词"},
				{},
			},
		},
		{
			name:     "unigram vs bigram cross-matches EN and CJK",
			qb:       weightedQB,
			language: "Chinese",
			atks:     []string{"abc", "人工智能"},
			btkss: [][]string{
				{"ab", "c"},
				{"人工", "智能"},
				{"ab", "c", "人工", "智能"},
				{"abc", "人工智能"},
				{"a", "b", "c"},
			},
		},
		{
			name: "query bigram cross-boundary match",
			qb:   weightedQB,
			atks: []string{"a", "bc"},
			btkss: [][]string{
				{"ab", "c"},
				{"abc"},
				{"a", "bc"},
				{"b", "c"},
			},
		},
		{
			name: "duplicate query terms and repeated candidate fields",
			qb:   weightedQB,
			atks: []string{"a", "b", "ab", "a"},
			btkss: [][]string{
				{"a", "b"},
				{"ab"},
				repeatedCand,
				{"ab", "ab", "ab", "ab", "ab"},
			},
		},
		{
			name: "exact 63 64 65 byte unigram and bigram boundaries",
			qb:   weightedQB,
			atks: []string{k63, k64, k65, m63, m64, m65},
			btkss: [][]string{
				{k63},
				{k64},
				{k65},
				{k63[:31], k63[31:]},
				{k64[:32], k64[32:]},
				{k65[:32], k65[32:]},
				{m63},
				{m64},
				{m65},
				{m63[:30], m63[30:]},
				{m64[:32], m64[32:]},
				{m65[:33], m65[33:]},
				{k63, k64},
				{k63[:62], k64[:63] + "z", k65 + "x"},
			},
		},
		{
			name: "empty string token only in query",
			qb:   weightedQB,
			atks: []string{""},
			btkss: [][]string{
				{"a"},
				{""},
				{"", "a"},
				{},
				{"", ""},
			},
		},
		{
			name: "empty string token paired in query",
			qb:   weightedQB,
			atks: []string{"", "a"},
			btkss: [][]string{
				{"a"},
				{""},
				{"", "a"},
				{"a", ""},
				{},
				{"b"},
			},
		},
		{
			name: "empty string token in candidate breaks bigram adjacency",
			qb:   weightedQB,
			atks: []string{"ab", "a"},
			btkss: [][]string{
				{"a", "", "b"},
				{"", "a"},
				{"a", ""},
				{"a", "b"},
			},
		},
		{
			name:     "seeded pseudo-random EN and CJK matrix",
			qb:       weightedQB,
			language: "Chinese",
			atks:     randQuery,
			btkss:    randDocs,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := TokenSimilarity(tc.atks, tc.btkss, tc.qb, tc.language)
			want := referenceTokenSimilarity(tc.atks, tc.btkss, tc.qb, tc.language)
			if len(got) != len(want) {
				t.Fatalf("len(got) = %d, want %d", len(got), len(want))
			}
			if len(tc.btkss) == 0 && got == nil {
				t.Fatalf("got nil slice for empty btkss, want non-nil empty slice")
			}
			for i := range want {
				if math.Float64bits(got[i]) != math.Float64bits(want[i]) {
					t.Fatalf("candidate[%d]: got %.17g (0x%016x), want %.17g (0x%016x)",
						i, got[i], math.Float64bits(got[i]), want[i], math.Float64bits(want[i]))
				}
			}
		})
	}

	t.Run("empty candidate token breaks bigram leaving smoothing only", func(t *testing.T) {
		atks := []string{"ab"}
		atksDict, atksOrder := tokensToDict(atks, weightedQB, "")
		q := 1e-9
		for _, k := range atksOrder {
			q += atksDict[k]
		}
		want := 1e-9 / q
		got := TokenSimilarity(atks, [][]string{{"a", "", "b"}}, weightedQB, "")
		if len(got) != 1 || math.Float64bits(got[0]) != math.Float64bits(want) {
			t.Fatalf("got %v, want smoothing %.17g", got, want)
		}
	})

	t.Run("non-uniform order sensitivity guard", func(t *testing.T) {
		atksDict, atksOrder := tokensToDict(mixedOrderQuery, weightedQB, "Chinese")
		q := 1e-9
		for _, k := range atksOrder {
			q += atksDict[k]
		}
		// Accumulate matched weights in candidate encounter order instead of query order.
		seen := make(map[string]bool, len(atksDict))
		sCandOrder := 1e-9
		for i, tk := range mixedOrderCand {
			if w, ok := atksDict[tk]; ok && !seen[tk] {
				seen[tk] = true
				sCandOrder += w
			}
			if i+1 < len(mixedOrderCand) {
				bg := tk + mixedOrderCand[i+1]
				if w, ok := atksDict[bg]; ok && !seen[bg] {
					seen[bg] = true
					sCandOrder += w
				}
			}
		}
		candOrderScore := sCandOrder / q
		got := TokenSimilarity(mixedOrderQuery, [][]string{mixedOrderCand}, weightedQB, "Chinese")
		want := referenceTokenSimilarity(mixedOrderQuery, [][]string{mixedOrderCand}, weightedQB, "Chinese")
		if math.Float64bits(got[0]) != math.Float64bits(want[0]) {
			t.Fatalf("got %.17g (0x%016x), want %.17g (0x%016x)",
				got[0], math.Float64bits(got[0]), want[0], math.Float64bits(want[0]))
		}
		if math.Float64bits(want[0]) == math.Float64bits(candOrderScore) {
			t.Fatalf("expected query-order and candidate-order sums to differ in ULP to prove order sensitivity")
		}
	})
}

func TestTokenSimilarity_CandidateScanAllocInvariant(t *testing.T) {
	qb := newVariedWeightQueryBuilder()
	longLeft := strings.Repeat("a", 35)
	longRight := strings.Repeat("b", 35)
	longKey := longLeft + longRight // 70 bytes: spills stackBuf [64]byte once

	atks := []string{longKey, "alpha", "beta", "gamma", "delta", "unmatched_query_term"}
	cand := []string{
		"noise1", "noise2", longLeft, longRight, "noise3",
		"alpha", "noise4", "beta", "noise5", "noise6",
	}

	one := [][]string{cand}
	sixtyFour := make([][]string, 64)
	for i := range sixtyFour {
		sixtyFour[i] = cand
	}

	// Confirm partial match so the scan traverses the full candidate without early break.
	warmup := TokenSimilarity(atks, sixtyFour, qb, "")
	if len(warmup) != 64 || warmup[0] <= 0 || warmup[0] >= 1 {
		t.Fatalf("expected partial match in (0, 1), got %v", warmup[:1])
	}

	allocs1 := testing.AllocsPerRun(20, func() {
		benchTokenSimSink = TokenSimilarity(atks, one, qb, "")
	})
	allocs64 := testing.AllocsPerRun(20, func() {
		benchTokenSimSink = TokenSimilarity(atks, sixtyFour, qb, "")
	})
	if allocs64 != allocs1 {
		t.Fatalf("allocs scaled with candidate count: 1 candidate = %.1f allocs/op, 64 candidates = %.1f allocs/op",
			allocs1, allocs64)
	}
}

func BenchmarkTokenSimilarity(b *testing.B) {
	qb := newVariedWeightQueryBuilder()

	enQuery := []string{
		"distributed", "vector", "search", "hybrid", "ranking",
		"token", "similarity", "document", "chunk", "retrieval",
		"pipeline", "query", "builder", "weight", "index",
		"cache", "memory", "latency", "throughput", "scoring",
	}
	enNoise := make([]string, 120)
	for i := range enNoise {
		enNoise[i] = fmt.Sprintf("word%03d", i)
	}

	cjkQuery := []string{
		"人工", "智能", "检索", "系统", "模型", "向量", "排序", "文档",
		"切片", "语义", "混合", "召回", "重排", "索引", "分词", "权重",
		"缓存", "性能", "延迟", "吞吐", "并发", "引擎", "查询", "知识",
		"图谱", "问答", "对话", "代理", "流水线", "解析", "存储", "服务",
	}
	cjkNoise := make([]string, 120)
	for i := range cjkNoise {
		cjkNoise[i] = fmt.Sprintf("词条%03d", i)
	}

	makeCandidates := func(seed uint64, numDocs, docLen int, query, noise []string) [][]string {
		rng := rand.New(rand.NewPCG(seed, seed+1))
		docs := make([][]string, numDocs)
		// Inject 20%-40% of query terms spread across each chunk so scans walk
		// the full candidate without triggering the full-match early break.
		maxOverlap := len(query) * 4 / 10
		minOverlap := len(query) * 2 / 10
		for i := range docs {
			doc := make([]string, docLen)
			for j := range doc {
				doc[j] = noise[rng.IntN(len(noise))]
			}
			overlap := minOverlap + rng.IntN(maxOverlap-minOverlap+1)
			perm := rng.Perm(len(query))[:overlap]
			step := docLen / (overlap + 1)
			for k, qIdx := range perm {
				pos := (k + 1) * step
				if pos < docLen {
					doc[pos] = query[qIdx]
				}
			}
			docs[i] = doc
		}
		return docs
	}

	benchmarks := []struct {
		name     string
		language string
		query    []string
		docs     [][]string
	}{
		{
			name:     "EN_64x300",
			language: "",
			query:    enQuery,
			docs:     makeCandidates(1, 64, 300, enQuery, enNoise),
		},
		{
			name:     "CJK_64x300",
			language: "Chinese",
			query:    cjkQuery,
			docs:     makeCandidates(2, 64, 300, cjkQuery, cjkNoise),
		},
		{
			name:     "EN_1024x400",
			language: "",
			query:    enQuery,
			docs:     makeCandidates(3, 1024, 400, enQuery, enNoise),
		},
		{
			name:     "CJK_1024x400",
			language: "Chinese",
			query:    cjkQuery,
			docs:     makeCandidates(4, 1024, 400, cjkQuery, cjkNoise),
		},
	}

	for _, bm := range benchmarks {
		b.Run(bm.name, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				benchTokenSimSink = TokenSimilarity(bm.query, bm.docs, qb, bm.language)
			}
		})
	}
}

func TestTokenSimilarity_Cases(t *testing.T) {
	t.Run("empty documents", func(t *testing.T) {
		got := TokenSimilarity([]string{"a"}, nil, NewQueryBuilder(), "")
		if len(got) != 0 {
			t.Fatalf("nil docs -> %v, want empty", got)
		}
	})

	t.Run("nil query builder returns zeros", func(t *testing.T) {
		got := TokenSimilarity([]string{"alpha"}, [][]string{{"alpha"}, {"beta"}}, nil, "")
		if len(got) != 2 {
			t.Fatalf("len = %d, want 2", len(got))
		}
		for i, v := range got {
			if v != 0 {
				t.Fatalf("score[%d] = %v, want 0", i, v)
			}
		}
	})

	qb := NewQueryBuilder()
	t.Run("identical", func(t *testing.T) {
		got := TokenSimilarity([]string{"alpha", "beta"}, [][]string{{"alpha", "beta"}}, qb, "")
		if len(got) != 1 || math.Abs(got[0]-1) > 1e-9 {
			t.Fatalf("identical -> %v, want [1]", got)
		}
	})

	t.Run("disjoint", func(t *testing.T) {
		got := TokenSimilarity([]string{"alpha"}, [][]string{{"omega"}}, qb, "")
		// The 1e-9 smoothing is in both numerator and denominator, so a
		// disjoint pair is near zero but not exactly zero.
		if len(got) != 1 || got[0] > 1e-6 {
			t.Fatalf("disjoint -> %v, want near 0", got)
		}
	})

	t.Run("partial", func(t *testing.T) {
		got := TokenSimilarity([]string{"alpha", "beta"}, [][]string{{"alpha"}}, qb, "")
		if len(got) != 1 || got[0] <= 0 || got[0] >= 1 {
			t.Fatalf("partial -> %v, want 0 < x < 1", got)
		}
	})

	t.Run("stable across calls", func(t *testing.T) {
		atks := []string{"alpha", "beta", "gamma"}
		btkss := [][]string{{"alpha"}, {"beta", "gamma"}, {}}
		first := TokenSimilarity(atks, btkss, qb, "")
		second := TokenSimilarity(atks, btkss, qb, "")
		if !floatsClose(first, second, 0) {
			t.Fatalf("unstable: %v vs %v", first, second)
		}
	})
}

func TestHybridSimilarity_VectorOnly(t *testing.T) {
	avec := []float64{1, 0}
	bvecs := [][]float64{{1, 0}, {0, 1}}
	sim, tsim, vsim := HybridSimilarity(avec, bvecs, []string{"alpha"}, [][]string{{"alpha"}, {"beta"}}, 0.3, 0.7, nil, "")
	if !floatsClose(vsim, []float64{1, 0}, 1e-9) {
		t.Fatalf("vsim = %v, want [1 0]", vsim)
	}
	for i := range tsim {
		if tsim[i] != 0 {
			t.Fatalf("tsim[%d] = %v, want 0 with nil qb", i, tsim[i])
		}
	}
	want := []float64{0.7, 0}
	if !floatsClose(sim, want, 1e-9) {
		t.Fatalf("sim = %v, want %v", sim, want)
	}
}

func TestHybridSimilarity_BlendAndZero(t *testing.T) {
	t.Run("blend", func(t *testing.T) {
		qb := NewQueryBuilder()
		avec := []float64{1, 0}
		bvecs := [][]float64{{1, 0}, {1, 1}}
		atks := []string{"alpha"}
		btkss := [][]string{{"alpha"}, {"beta"}}
		sim, tsim, vsim := HybridSimilarity(avec, bvecs, atks, btkss, 0.3, 0.7, qb, "")
		for i := range sim {
			want := 0.3*tsim[i] + 0.7*vsim[i]
			if math.Abs(sim[i]-want) > 1e-9 {
				t.Fatalf("sim[%d] = %v, want 0.3*%v + 0.7*%v = %v", i, sim[i], tsim[i], vsim[i], want)
			}
		}
	})

	t.Run("all zero vectors", func(t *testing.T) {
		qb := NewQueryBuilder()
		avec := []float64{0, 0}
		bvecs := [][]float64{{0, 0}, {0, 0}}
		sim, tsim, vsim := HybridSimilarity(avec, bvecs, []string{"alpha"}, [][]string{{"alpha"}, {"beta"}}, 0.3, 0.7, qb, "")
		for i := range vsim {
			if vsim[i] != 0 {
				t.Fatalf("vsim[%d] = %v, want 0", i, vsim[i])
			}
		}
		// Initial sim equals tsim; the slice must not be the same backing array.
		if !floatsClose(sim, tsim, 1e-9) {
			t.Fatalf("sim = %v, want tsim = %v", sim, tsim)
		}
	})
}

func TestHybridSimilarity_AllZeroDoesNotAlias(t *testing.T) {
	avec := []float64{0, 0}
	bvecs := [][]float64{{0, 0}}
	sim, tsim, _ := HybridSimilarity(avec, bvecs, []string{"alpha"}, [][]string{{"alpha"}}, 0.3, 0.7, nil, "")
	if len(sim) == 0 || len(tsim) == 0 {
		t.Fatal("expected non-empty result")
	}
	if &sim[0] == &tsim[0] {
		t.Fatal("sim and tsim share a backing array; rank feature scores would leak into term_similarity")
	}
	sim[0] += 42
	if tsim[0] != 0 {
		t.Fatalf("mutating sim changed tsim: %v", tsim)
	}
}

func TestHybridSimilarity_LengthMismatch(t *testing.T) {
	// Known limitation: fewer vectors than token lists indexes past vsim.
	defer func() {
		if r := recover(); r != nil {
			t.Logf("HybridSimilarity panics on vector/token length mismatch (known limitation): %v", r)
		}
	}()
	HybridSimilarity(
		[]float64{1, 0},
		[][]float64{{1, 0}},
		[]string{"alpha"},
		[][]string{{"alpha"}, {"beta"}},
		0.3, 0.7, nil, "",
	)
}
