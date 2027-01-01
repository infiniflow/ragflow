package models

import "testing"

// Retrieval reranks with an empty RerankConfig (internal/service/nlp
// RerankByModel), so when TopN is unset or the config is nil a driver has to
// ask for a score for every candidate instead of sending top_n=0. A positive
// TopN is still passed through.
func TestRerankUnsetTopNRequestsEveryDocument(t *testing.T) {
	withSSRFBypass(t)
	apiKey := "test-key"
	model := "rerank-model"
	request := RerankRequest{Query: "q", Documents: []string{"one", "two", "three"}}
	suffix := URLSuffix{Rerank: "rerank"}

	type baseURLs = map[string]string
	drivers := []struct {
		name string
		new  func(baseURLs) ModelDriver
	}{
		{"togetherai", func(u baseURLs) ModelDriver { return NewTogetherAIModel(u, suffix) }},
		{"astraflow", func(u baseURLs) ModelDriver { return NewAstraflowModel(u, suffix) }},
		{"302ai", func(u baseURLs) ModelDriver { return NewAI302Model(u, suffix) }},
	}
	configs := []struct {
		name string
		cfg  *RerankConfig
		want float64
	}{
		{"unset", &RerankConfig{}, 3},
		{"nil", nil, 3},
		{"explicit", &RerankConfig{TopN: 2}, 2},
	}
	for _, d := range drivers {
		for _, c := range configs {
			t.Run(d.name+"/"+c.name, func(t *testing.T) {
				baseURL, bodies := captureEmbedBodies(t, `{"results":[]}`)
				driver := d.new(baseURLs{"default": baseURL})
				if _, err := driver.Rerank(t.Context(), &model, request, &APIConfig{ApiKey: &apiKey}, c.cfg, nil); err != nil {
					t.Fatalf("Rerank: %v", err)
				}
				if len(*bodies) != 1 {
					t.Fatalf("driver sent %d requests, want 1", len(*bodies))
				}
				if got := (*bodies)[0]["top_n"]; got != c.want {
					t.Fatalf("top_n sent = %v, want %v", got, c.want)
				}
			})
		}
	}
}
