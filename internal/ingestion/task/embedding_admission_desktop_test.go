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

//go:build desktop

package task

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"ragflow/internal/common/aimgate"
	"ragflow/internal/entity/models"
)

func TestEmbedBatchBinarySplitsOn413AndLearnsLimit(t *testing.T) {
	gate := aimgate.New(aimgate.Config{InitialLimit: 4, Ceiling: 8})
	providerMax := 5
	calls := 0
	maxSeen := 0
	run := func(ctx context.Context, texts []string) ([]models.EmbeddingData, int, error) {
		calls++
		if len(texts) > maxSeen {
			maxSeen = len(texts)
		}
		if len(texts) > providerMax {
			return nil, 0, errors.New("provider http error: 413 Request Entity Too Large")
		}
		out := make([]models.EmbeddingData, len(texts))
		for i, s := range texts {
			out[i] = models.EmbeddingData{Embedding: []float64{float64(len(s)), float64(i)}}
		}
		return out, len(texts) * 10, nil
	}

	texts := make([]string, 23)
	for i := range texts {
		texts[i] = fmt.Sprintf("t%d", i)
	}
	quota := providerQuotaKey("test-binary-split")
	res, usage, err := embedBatchLimited(context.Background(), gate, quota, texts, run)
	if err != nil {
		t.Fatalf("embedBatchLimited failed: %v", err)
	}
	if len(res) != len(texts) {
		t.Fatalf("got %d results, want %d", len(res), len(texts))
	}
	if usage != len(texts)*10 {
		t.Fatalf("usage = %d, want %d", usage, len(texts)*10)
	}
	if gate.BatchLimit() != 10 && gate.BatchLimit() == 0 {
		t.Fatalf("expected learned batch limit > 0, got %d", gate.BatchLimit())
	}

	// Second batch respects learned cap from the start (no 413 on oversized chunk).
	callsBefore := calls
	maxSeen = 0
	res2, _, err := embedBatchLimited(context.Background(), gate, quota, texts[:20], run)
	if err != nil || len(res2) != 20 {
		t.Fatalf("second batch failed: len=%d err=%v", len(res2), err)
	}
	learned := gate.BatchLimit()
	if maxSeen > learned {
		t.Fatalf("pre-split did not respect learned cap %d: saw batch of %d", learned, maxSeen)
	}
	if calls == callsBefore {
		t.Fatal("expected second batch to execute provider calls")
	}
}
