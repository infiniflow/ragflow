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

package service

import (
	"errors"
	"math"
	"testing"
)

func TestEmbeddingVectorPairSimilarity(t *testing.T) {
	tests := []struct {
		name         string
		pair         EmbeddingVectorPair
		wantSim      float64
		wantMixed    bool
		wantMismatch bool
	}{
		{
			name:    "content only identical",
			pair:    EmbeddingVectorPair{CandidateContent: []float64{1, 0}, Reference: []float64{1, 0}},
			wantSim: 1,
		},
		{
			name:    "content only orthogonal",
			pair:    EmbeddingVectorPair{CandidateContent: []float64{1, 0}, Reference: []float64{0, 1}},
			wantSim: 0,
		},
		{
			name: "title does not replace content",
			pair: EmbeddingVectorPair{
				CandidateTitle:   []float64{1, 0},
				CandidateContent: []float64{-1, 0},
				Reference:        []float64{1, 0},
			},
			wantSim: -1,
		},
		{
			name: "content dimension mismatch is not hidden by title",
			pair: EmbeddingVectorPair{
				CandidateTitle:   []float64{1, 0},
				CandidateContent: []float64{1, 0, 0},
				Reference:        []float64{1, 0},
			},
			wantMismatch: true,
		},
		{
			name: "title and content mix wins",
			pair: EmbeddingVectorPair{
				CandidateTitle:   []float64{1, 0},
				CandidateContent: []float64{0, 1},
				Reference:        []float64{0.1, 0.9},
			},
			wantSim:   1,
			wantMixed: true,
		},
		{
			name: "dimension mismatch",
			pair: EmbeddingVectorPair{
				CandidateContent: []float64{1, 0, 0},
				Reference:        []float64{1, 0},
			},
			wantMismatch: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sim, mixed, err := tt.pair.Similarity()
			if tt.wantMismatch {
				var mismatch *EmbeddingDimensionMismatchError
				if !errors.As(err, &mismatch) {
					t.Fatalf("Similarity() error = %v, want dimension mismatch", err)
				}
				if mismatch.Current != 2 || mismatch.Candidate != 3 {
					t.Fatalf("mismatch = %+v, want current 2 candidate 3", mismatch)
				}
				return
			}
			if err != nil {
				t.Fatalf("Similarity() error = %v", err)
			}
			if math.Abs(sim-tt.wantSim) > 1e-6 {
				t.Fatalf("Similarity() sim = %v, want %v", sim, tt.wantSim)
			}
			if mixed != tt.wantMixed {
				t.Fatalf("Similarity() mixed = %v, want %v", mixed, tt.wantMixed)
			}
		})
	}
}

func TestCompareEmbeddingVectorPairs(t *testing.T) {
	pairs := []EmbeddingVectorPair{
		{CandidateContent: []float64{3, 4}, Reference: []float64{1, 0}},
		{CandidateContent: []float64{1, 0}, Reference: []float64{1, 0}},
		{CandidateTitle: []float64{0, 1}, CandidateContent: []float64{0, 1}, Reference: []float64{1, 0}},
	}
	got, err := CompareEmbeddingVectorPairs(pairs)
	if err != nil {
		t.Fatalf("CompareEmbeddingVectorPairs() error = %v", err)
	}
	if got.Sampled != 3 || got.Valid != 3 {
		t.Fatalf("sampled/valid = %d/%d, want 3/3", got.Sampled, got.Valid)
	}
	if math.Abs(got.AvgCosSim-0.5333) > 1e-9 {
		t.Fatalf("AvgCosSim = %v, want 0.5333", got.AvgCosSim)
	}
	if got.MinCosSim != 0 || got.MaxCosSim != 1 {
		t.Fatalf("min/max = %v/%v, want 0/1", got.MinCosSim, got.MaxCosSim)
	}
	if got.MatchMode != "title_and_content" {
		t.Fatalf("MatchMode = %q, want title_and_content", got.MatchMode)
	}
	if got.AvgCosSim >= EmbeddingModelSimilarityThreshold {
		t.Fatalf("threshold should reject avg %v", got.AvgCosSim)
	}

	empty, err := CompareEmbeddingVectorPairs(nil)
	if err != nil || empty.Valid != 0 {
		t.Fatalf("empty pairs = %+v, %v", empty, err)
	}
}

func TestEmbeddingCheckSummaryFromSimilarity(t *testing.T) {
	summary := EmbeddingCheckSummaryFromSimilarity("kb-1", "model-1", EmbeddingSimilarity{
		Sampled: 5, Valid: 4, AvgCosSim: 0.91, MinCosSim: 0.8, MaxCosSim: 1, MatchMode: "content_only",
	})
	if summary.KbID != "kb-1" || summary.Model != "model-1" || summary.Sampled != 5 || summary.Valid != 4 ||
		summary.AvgCosSim != 0.91 || summary.MinCosSim != 0.8 || summary.MaxCosSim != 1 || summary.MatchMode != "content_only" {
		t.Fatalf("unexpected summary: %+v", summary)
	}
}

func TestCleanEmbeddingText_Characterization(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "hello world", "hello world"},
		{"empty", "", ""},
		{"simple tag", "<b>hi</b>", "hi"},
		{"nested tags", "<a><b>x</b></a>", "x"},
		{"unclosed tag stays", "a<b", "a<b"},
		{"angle in text stays", "x > y", "x > y"},
		{"multiple tags", "a<span>b</span>c", "abc"},
		{"tag with attributes", `<p class="x">text</p>`, "text"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CleanEmbeddingText(tt.in); got != tt.want {
				t.Fatalf("CleanEmbeddingText(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
