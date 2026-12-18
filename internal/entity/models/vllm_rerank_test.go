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

package models

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ragflow/internal/common"
)

func newVllmRerankServer(t *testing.T, expectAuth string, handler func(t *testing.T, body map[string]interface{}, w http.ResponseWriter)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
			return
		}
		if r.URL.Path != "/rerank" {
			t.Errorf("expected path=/rerank, got %s", r.URL.Path)
			return
		}
		if got := r.Header.Get("Authorization"); got != expectAuth {
			t.Errorf("expected Authorization=%q, got %q", expectAuth, got)
			return
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("expected Content-Type=application/json, got %q", got)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("failed to read body: %v", err)
			return
		}
		var body map[string]interface{}
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("invalid JSON body: %v\n%s", err, string(raw))
			return
		}
		handler(t, body, w)
	}))
}

func newVllmModelForTest(baseURL string) *VllmModel {
	return NewVllmModel(
		map[string]string{"default": baseURL},
		URLSuffix{Rerank: "rerank"},
	)
}

func TestVllmRerankHappyPath(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := newVllmRerankServer(t, "Bearer test-key", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
		if body["model"] != "BAAI/bge-reranker-v2-m3" {
			t.Errorf("expected model=BAAI/bge-reranker-v2-m3, got %v", body["model"])
		}
		if body["query"] != "What is RAPTOR?" {
			t.Errorf("expected query=What is RAPTOR?, got %v", body["query"])
		}
		// vLLM differs from NVIDIA: documents is a flat []string, not [{text}].
		docs, ok := body["documents"].([]interface{})
		if !ok || len(docs) != 3 {
			t.Errorf("expected 3 documents, got %v", body["documents"])
			return
		}
		for i, want := range []string{"doc-zero", "doc-one", "doc-two"} {
			if docs[i] != want {
				t.Errorf("documents[%d]=%v, want %s", i, docs[i], want)
			}
		}
		if body["top_n"] != float64(3) {
			t.Errorf("expected top_n=3 (matching len(documents)), got %v", body["top_n"])
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"results": []map[string]interface{}{
				{"index": 2, "relevance_score": 0.95},
				{"index": 0, "relevance_score": 0.42},
				{"index": 1, "relevance_score": 0.78},
			},
		})
	})
	defer srv.Close()

	model := newVllmModelForTest(srv.URL)
	apiKey := "test-key"
	modelName := "BAAI/bge-reranker-v2-m3"
	resp, err := model.Rerank(
		ctx,
		&modelName,
		RerankRequest{Query: "What is RAPTOR?", Documents: []string{"doc-zero", "doc-one", "doc-two"}},
		&APIConfig{ApiKey: &apiKey},
		&RerankConfig{},
		nil,
	)
	if err != nil {
		t.Fatalf("Rerank failed: %v", err)
	}
	if len(resp.Data) != 3 {
		t.Fatalf("expected 3 results, got %d", len(resp.Data))
	}
	want := map[int]float64{0: 0.42, 1: 0.78, 2: 0.95}
	for _, r := range resp.Data {
		if got, ok := want[r.Index]; !ok || got != r.RelevanceScore {
			t.Errorf("unexpected result Index=%d RelevanceScore=%v", r.Index, r.RelevanceScore)
		}
	}
}

func TestVllmRerankTopNClamp(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := newVllmRerankServer(t, "Bearer test-key", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
		if body["top_n"] != float64(2) {
			t.Errorf("expected top_n clamp to RerankConfig.TopN=2, got %v", body["top_n"])
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"results": []map[string]interface{}{}})
	})
	defer srv.Close()

	model := newVllmModelForTest(srv.URL)
	apiKey := "test-key"
	modelName := "BAAI/bge-reranker-v2-m3"
	if _, err := model.Rerank(
		ctx,
		&modelName,
		RerankRequest{Query: "q", Documents: []string{"a", "b", "c", "d"}},
		&APIConfig{ApiKey: &apiKey},
		&RerankConfig{TopN: 2},
		nil,
	); err != nil {
		t.Fatalf("Rerank failed: %v", err)
	}
}

func TestVllmRerankEmptyDocuments(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	model := newVllmModelForTest("http://unused")
	apiKey := "test-key"
	modelName := "BAAI/bge-reranker-v2-m3"
	resp, err := model.Rerank(ctx, &modelName, RerankRequest{Query: "q", Documents: nil}, &APIConfig{ApiKey: &apiKey}, &RerankConfig{}, nil)
	if err != nil {
		t.Fatalf("expected nil error for empty documents, got %v", err)
	}
	if len(resp.Data) != 0 {
		t.Errorf("expected empty Data, got %d entries", len(resp.Data))
	}
}

// vLLM is a local driver; the Authorization header must be omitted when
// no APIConfig.ApiKey is configured. This diverges from the NVIDIA driver
// which requires an API key.
func TestVllmRerankWithoutAPIKey(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := newVllmRerankServer(t, "", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"results": []map[string]interface{}{
				{"index": 0, "relevance_score": 0.5},
			},
		})
	})
	defer srv.Close()

	model := newVllmModelForTest(srv.URL)
	modelName := "BAAI/bge-reranker-v2-m3"
	resp, err := model.Rerank(ctx, &modelName, RerankRequest{Query: "q", Documents: []string{"a"}}, &APIConfig{}, &RerankConfig{}, nil)
	if err != nil {
		t.Fatalf("Rerank failed without api key: %v", err)
	}
	if len(resp.Data) != 1 || resp.Data[0].Index != 0 {
		t.Errorf("unexpected response: %+v", resp)
	}
}

func TestVllmRerankRequiresModelName(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	model := newVllmModelForTest("http://unused")
	apiKey := "test-key"
	_, err := model.Rerank(ctx, nil, RerankRequest{Query: "q", Documents: []string{"a"}}, &APIConfig{ApiKey: &apiKey}, &RerankConfig{}, nil)
	if err == nil || !strings.Contains(err.Error(), "model name is required") {
		t.Errorf("expected model-name error, got %v", err)
	}
}

func TestVllmRerankRejectsHTTPError(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := newVllmRerankServer(t, "Bearer test-key", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"boom"}`))
	})
	defer srv.Close()

	model := newVllmModelForTest(srv.URL)
	apiKey := "test-key"
	modelName := "BAAI/bge-reranker-v2-m3"
	_, err := model.Rerank(ctx, &modelName, RerankRequest{Query: "q", Documents: []string{"a"}}, &APIConfig{ApiKey: &apiKey}, &RerankConfig{}, nil)
	if err == nil || !strings.Contains(err.Error(), "vLLM rerank API error") {
		t.Errorf("expected API error, got %v", err)
	}
}

func TestVllmRerankRejectsOutOfRangeIndex(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := newVllmRerankServer(t, "Bearer test-key", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"results": []map[string]interface{}{
				{"index": 5, "relevance_score": 0.9},
			},
		})
	})
	defer srv.Close()

	model := newVllmModelForTest(srv.URL)
	apiKey := "test-key"
	modelName := "BAAI/bge-reranker-v2-m3"
	_, err := model.Rerank(ctx, &modelName, RerankRequest{Query: "q", Documents: []string{"a", "b"}}, &APIConfig{ApiKey: &apiKey}, &RerankConfig{}, nil)
	if err == nil || !strings.Contains(err.Error(), "unexpected rerank index") {
		t.Errorf("expected out-of-range error, got %v", err)
	}
}

// The rerank response's usage is the oracle a local reranker's tokenizer
// calibration has; without it a llama-server/vLLM deployment reports 0 tokens.
func TestVllmRerankReportsUsage(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := newVllmRerankServer(t, "Bearer test-key", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id":      "rerank-1",
			"results": []map[string]interface{}{{"index": 0, "relevance_score": 0.5}},
			"usage":   map[string]interface{}{"prompt_tokens": 7, "total_tokens": 7},
		})
	})
	defer srv.Close()

	model := newVllmModelForTest(srv.URL)
	apiKey := "test-key"
	modelName := "BAAI/bge-reranker-v2-m3"
	usage := &common.ModelUsage{}
	if _, err := model.Rerank(ctx, &modelName, RerankRequest{Query: "q", Documents: []string{"a"}}, &APIConfig{ApiKey: &apiKey}, &RerankConfig{}, usage); err != nil {
		t.Fatalf("Rerank failed: %v", err)
	}
	if usage.InputTokens != 7 || usage.TotalTokens != 7 {
		t.Fatalf("usage=(%d,%d), want (7,7)", usage.InputTokens, usage.TotalTokens)
	}
	if usage.Type != "rerank" {
		t.Fatalf("usage.Type=%q, want rerank", usage.Type)
	}
}
