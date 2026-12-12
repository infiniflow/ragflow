package models

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Retrieval reranks with an empty RerankConfig (internal/service/nlp
// RerankByModel), so when TopN is unset or the config is nil a driver has to
// ask for a score for every candidate instead of sending top_n=0. A positive
// TopN is still passed through.
func TestRerankUnsetTopNRequestsEveryDocument(t *testing.T) {
	withSSRFBypass(t)
	apiKey := "test-key"
	model := "rerank-model"
	docs := []string{"one", "two", "three"}

	drivers := []struct {
		name   string
		rerank func(baseURL string, cfg *RerankConfig) error
	}{
		{"togetherai", func(baseURL string, cfg *RerankConfig) error {
			m := NewTogetherAIModel(map[string]string{"default": baseURL}, URLSuffix{Rerank: "rerank"})
			_, err := m.Rerank(t.Context(), &model, RerankRequest{Query: "q", Documents: docs}, &APIConfig{ApiKey: &apiKey}, cfg, nil)
			return err
		}},
		{"astraflow", func(baseURL string, cfg *RerankConfig) error {
			m := NewAstraflowModel(map[string]string{"default": baseURL}, URLSuffix{Rerank: "rerank"})
			_, err := m.Rerank(t.Context(), &model, RerankRequest{Query: "q", Documents: docs}, &APIConfig{ApiKey: &apiKey}, cfg, nil)
			return err
		}},
		{"302ai", func(baseURL string, cfg *RerankConfig) error {
			m := newAI302ForTest(baseURL)
			_, err := m.Rerank(t.Context(), &model, RerankRequest{Query: "q", Documents: docs}, &APIConfig{ApiKey: &apiKey}, cfg, nil)
			return err
		}},
	}
	configs := []struct {
		name string
		cfg  *RerankConfig
		want float64
	}{
		{"unset", &RerankConfig{}, float64(len(docs))},
		{"nil", nil, float64(len(docs))},
		{"explicit", &RerankConfig{TopN: 2}, 2},
	}
	for _, d := range drivers {
		for _, c := range configs {
			t.Run(d.name+"/"+c.name, func(t *testing.T) {
				var gotTopN interface{}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					raw, _ := io.ReadAll(r.Body)
					var body map[string]interface{}
					_ = json.Unmarshal(raw, &body)
					gotTopN = body["top_n"]
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"results":[]}`))
				}))
				defer srv.Close()
				if err := d.rerank(srv.URL, c.cfg); err != nil {
					t.Fatalf("Rerank: %v", err)
				}
				if gotTopN != c.want {
					t.Fatalf("top_n sent = %v, want %v", gotTopN, c.want)
				}
			})
		}
	}
}
