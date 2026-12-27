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
	"math"
	"testing"
)

func TestNormalizeRerankScores_OutOfRange_Rescaled(t *testing.T) {
	cases := []struct {
		name string
		in   []float64
		want []float64
	}{
		{"mixed signs", []float64{10, -3, 0}, []float64{0.999954602131, 0.047425873178, 0.5}},
		{"saturated", []float64{100, 50, 75}, []float64{1.0, 1.0, 1.0}},
		{"negative only", []float64{-1, -5, -3}, []float64{0.26894142137, 0.006692850924, 0.047425873178}},
		{"weak", []float64{-9, -8.5, -8}, []float64{0.000123394576, 0.000203426978, 0.00033535013}},
		{"negative pair", []float64{-2, -1}, []float64{0.119202922022, 0.26894142137}},
		{"strong", []float64{3, 4, 5}, []float64{0.952574126822, 0.982013790038, 0.993307149076}},
		{"high", []float64{4, 4.5, 5}, []float64{0.982013790038, 0.989013057369, 0.993307149076}},
		{"symmetric", []float64{-5, 0, 5}, []float64{0.006692850924, 0.5, 0.993307149076}},
		{"crossing endpoints", []float64{-0.1, 0, 0.5, 1, 2}, []float64{0.475020812521, 0.5, 0.622459331202, 0.73105857863, 0.880797077978}},
		{"single high", []float64{5}, []float64{0.993307149076}},
		{"single low", []float64{-3}, []float64{0.047425873178}},
		{"flat high", []float64{5, 5, 5}, []float64{0.993307149076, 0.993307149076, 0.993307149076}},
		{"flat low", []float64{-2, -2, -2}, []float64{0.119202922022, 0.119202922022, 0.119202922022}},
		{"narrow", []float64{-8, -7.9999}, []float64{0.00033535013, 0.000335383656}},
		{"extreme", []float64{-1000, 1000}, []float64{0, 1.0}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := NormalizeRerankScores(tc.in)
			if !floatsClose(got, tc.want, 1e-9) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
			if minOf(got) < 0.0 || maxOf(got) > 1.0 {
				t.Errorf("scores escaped [0, 1]: %v", got)
			}
		})
	}
}

// TestNormalizeRerankScores_InRange_Preserved pins the calibrated-provider
// guarantee: Cohere/Jina/Voyage-style scores in [0, 1] are returned verbatim,
// so similarity_threshold semantics and the reported vector_similarity keep
// their absolute magnitudes.
func TestNormalizeRerankScores_InRange_Preserved(t *testing.T) {
	cases := []struct {
		name string
		in   []float64
	}{
		{"low relevance", []float64{0.3, 0.2, 0.1}},
		{"spread relevance", []float64{0.9, 0.1, 0.5}},
		{"all-equal but valid", []float64{0.8, 0.8, 0.8}},
		{"single candidate", []float64{1.0}},
		{"already spanning the full range", []float64{0.0, 1.0, 0.42}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := append([]float64(nil), tc.in...)
			got := NormalizeRerankScores(tc.in)
			if !floatsClose(got, want, 0) || &got[0] != &tc.in[0] {
				t.Errorf("got %v, want %v (must be preserved)", got, want)
			}
		})
	}
}

// TestNormalizeRerankScores_PreservesOrdering ensures rescaling does not
// scramble the relative ranking; this is the property downstream code relies
// on when sorting by rerank score.
func TestNormalizeRerankScores_PreservesOrdering(t *testing.T) {
	in := []float64{-5.0, 12.0, 3.0, -1.0}
	wantOrder := argsortDesc(in)
	got := NormalizeRerankScores(in)
	gotOrder := argsortDesc(got)
	if !intsEqual(wantOrder, gotOrder) {
		t.Errorf("ordering changed: want %v, got %v", wantOrder, gotOrder)
	}
}

// TestNormalizeRerankScores_Empty covers the empty-input contract: returned
// verbatim, no allocation, no panic.
func TestNormalizeRerankScores_Empty(t *testing.T) {
	got := NormalizeRerankScores(nil)
	if got != nil {
		t.Errorf("nil in -> expected empty out, got %v", got)
	}
	got = NormalizeRerankScores([]float64{})
	if got == nil || len(got) != 0 {
		t.Errorf("[] in -> expected empty out, got %v", got)
	}
}

// TestNormalizeRerankScores_InPlace pins the in-place guarantee: the input
// slice's backing array is what gets returned, so the RerankByModel call
// site stays allocation-free.
func TestNormalizeRerankScores_InPlace(t *testing.T) {
	in := []float64{10.0, -3.0, 0.0}
	got := NormalizeRerankScores(in)
	if &got[0] != &in[0] {
		t.Errorf("NormalizeRerankScores must mutate in place; got a new backing array")
	}
}

func floatsClose(a, b []float64, tol float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if math.IsNaN(a[i]) || math.IsInf(a[i], 0) || math.Abs(a[i]-b[i]) > tol {
			return false
		}
	}
	return true
}

func intsEqual(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func minOf(s []float64) float64 {
	if len(s) == 0 {
		return 0
	}
	m := s[0]
	for _, v := range s[1:] {
		if v < m {
			m = v
		}
	}
	return m
}

func maxOf(s []float64) float64 {
	if len(s) == 0 {
		return 0
	}
	m := s[0]
	for _, v := range s[1:] {
		if v > m {
			m = v
		}
	}
	return m
}

// argsortDesc returns the indices of s sorted by value in descending order,
// matching how a downstream consumer would compare rerank scores.
func argsortDesc(s []float64) []int {
	idx := make([]int, len(s))
	for i := range idx {
		idx[i] = i
	}
	// Insertion sort keeps it dependency-free; len is small (batch size).
	for i := 1; i < len(idx); i++ {
		for j := i; j > 0 && s[idx[j]] > s[idx[j-1]]; j-- {
			idx[j], idx[j-1] = idx[j-1], idx[j]
		}
	}
	return idx
}
