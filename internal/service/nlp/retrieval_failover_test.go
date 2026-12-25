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

package nlp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
)

func TestRetrievalFailoverTargets(t *testing.T) {
	embdGroup := "gp-4e23f42141c345aab3c7fd6f8a0de8fc"
	rerankGroup := "gp-1f8e2c9a55b64d0fb3a72d7c4e9a10bb"

	tests := []struct {
		name      string
		embdRef   string
		rerankRef string
		want      []RetrievalFailoverTarget
	}{
		{"rerank-only group", "bge-m3@BAAI", rerankGroup, []RetrievalFailoverTarget{
			{ModelType: entity.ModelTypeRerank, Ref: rerankGroup, TenantID: "rerank-tenant"},
		}},
		{"embedding-only group", embdGroup, "bge-reranker-v2@BAAI", []RetrievalFailoverTarget{
			{ModelType: entity.ModelTypeEmbedding, Ref: embdGroup, TenantID: "embd-tenant"},
		}},
		{"no groups", "bge-m3@BAAI", "bge-reranker-v2@BAAI", nil},
		{"both groups, embedding first", embdGroup, rerankGroup, []RetrievalFailoverTarget{
			{ModelType: entity.ModelTypeEmbedding, Ref: embdGroup, TenantID: "embd-tenant"},
			{ModelType: entity.ModelTypeRerank, Ref: rerankGroup, TenantID: "rerank-tenant"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RetrievalFailoverTargets(tt.embdRef, tt.rerankRef, "embd-tenant", "rerank-tenant")
			if len(got) != len(tt.want) {
				t.Fatalf("RetrievalFailoverTargets() returned %d targets, want %d", len(got), len(tt.want))
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("target[%d] = %+v, want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestRetrievalFailoverCanRetry(t *testing.T) {
	rerankRetry := RetrievalFailoverCanRetry(entity.ModelTypeRerank)
	embeddingRetry := RetrievalFailoverCanRetry(entity.ModelTypeEmbedding)
	noneRetry := RetrievalFailoverCanRetry(entity.ModelType(0))

	if !reretryMatches(rerankRetry, ErrRerankModelSide) {
		t.Fatal("rerank failover must retry on ErrRerankModelSide")
	}
	if reretryMatches(rerankRetry, ErrEmbeddingModelSide) {
		t.Fatal("rerank failover must not retry on ErrEmbeddingModelSide")
	}
	if !reretryMatches(embeddingRetry, ErrEmbeddingModelSide) {
		t.Fatal("embedding failover must retry on ErrEmbeddingModelSide")
	}
	if embeddingRetry(errors.New("engine down")) {
		t.Fatal("embedding failover must not retry on engine errors")
	}
	if reretryMatches(rerankRetry, errors.New("engine down")) {
		t.Fatal("rerank failover must not retry on engine errors")
	}
	if noneRetry(errors.New("anything")) {
		t.Fatal("no failover target must never retry")
	}

	// Wrapped errors keep the sentinel attribution.
	wrapped := errors.Join(errors.New("score failed"), ErrRerankModelSide)
	if !reretryMatches(rerankRetry, wrapped) {
		t.Fatal("wrapped ErrRerankModelSide must still retry")
	}

	// A client request rejection (payload refused, HTTP 4xx) fails
	// identically on any member and must not flip one.
	rejected := fmt.Errorf("rerank failed: %w", &models.APIStatusError{Status: http.StatusRequestEntityTooLarge})
	if reretryMatches(rerankRetry, rejected) {
		t.Fatal("request-level 4xx must not flip a member")
	}
	if reretryMatches(embeddingRetry, rejected) {
		t.Fatal("request-level 4xx must not flip a member (embedding side)")
	}
	memberDown := fmt.Errorf("%w: rerank failed: %w", ErrRerankModelSide, &models.APIStatusError{Status: http.StatusBadGateway})
	if !reretryMatches(rerankRetry, memberDown) {
		t.Fatal("5xx member failure must still flip")
	}
}

// TestInvokeRetrievalWithFailoverErrorAttribution verifies that with both
// model references behind groups each side's sentinel is handled only by that
// side's layer. The nil DB keeps the orchestrator from flipping here; the real
// flip and cascade are covered by the ee-tagged test below.
func TestInvokeRetrievalWithFailoverErrorAttribution(t *testing.T) {
	targets := []RetrievalFailoverTarget{
		{ModelType: entity.ModelTypeEmbedding, Ref: "gp-embedding", TenantID: "tenant-1"},
		{ModelType: entity.ModelTypeRerank, Ref: "gp-rerank", TenantID: "tenant-1"},
	}
	resolve := func(context.Context) (*RetrievalModels, error) {
		return &RetrievalModels{
			Embedding: &models.EmbeddingModel{ModelID: "emb-a"},
			Rerank:    &models.RerankModel{ModelID: "rer-a"},
		}, nil
	}

	tests := []struct {
		name      string
		failWith  error
		wantCalls int
	}{
		{"embedding failure", fmt.Errorf("%w: query embedding failed", ErrEmbeddingModelSide), 1},
		{"rerank failure", fmt.Errorf("%w: rerank failed", ErrRerankModelSide), 1},
		{"engine failure", errors.New("document engine down"), 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			err := InvokeRetrievalWithFailover(context.Background(), nil, targets, resolve,
				func(_ context.Context, _ *RetrievalModels) error {
					calls++
					return tt.failWith
				})
			if calls != tt.wantCalls {
				t.Fatalf("retrieval invoked %d times, want %d", calls, tt.wantCalls)
			}
			if !errors.Is(err, tt.failWith) {
				t.Fatalf("error = %v, want the original failure", err)
			}
		})
	}

	calls := 0
	err := InvokeRetrievalWithFailover(context.Background(), nil, targets, resolve,
		func(_ context.Context, _ *RetrievalModels) error {
			calls++
			return nil
		})
	if err != nil || calls != 1 {
		t.Fatalf("successful retrieval: err=%v calls=%d, want nil/1", err, calls)
	}
}

func reretryMatches(canRetry func(error) bool, target error) bool {
	return canRetry(target)
}
