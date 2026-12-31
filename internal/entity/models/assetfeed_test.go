package models

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func newAssetFeedForTest(baseURL string) *AssetFeedModel {
	return NewAssetFeedModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models", Embedding: "embeddings", Rerank: "rerank"},
	)
}

func TestAssetFeedName(t *testing.T) {
	if got := newAssetFeedForTest("http://unused").Name(); got != "assetfeed" {
		t.Errorf("Name()=%q", got)
	}
}

func TestAssetFeedFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("assetfeed", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*AssetFeedModel); !ok {
		t.Fatalf("driver type=%T, want *AssetFeedModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*AssetFeedModel); !ok {
		t.Fatal("NewInstance did not return *AssetFeedModel")
	}
}

func TestAssetFeedProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "assetfeed.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("AssetFeed")
	if provider == nil {
		t.Fatal("AssetFeed provider not found")
	}
	if _, ok := provider.ModelDriver.(*AssetFeedModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.AssetFeedModel", provider.ModelDriver)
	}
}

func TestAssetFeedEmbed(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/embeddings" {
			t.Errorf("path=%s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-af-test" {
			t.Errorf("Authorization=%q", got)
		}
		var body struct {
			Model      string   `json:"model"`
			Input      []string `json:"input"`
			Dimensions int      `json:"dimensions"`
			InputType  string   `json:"input_type"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if body.Model != "assetfeed/assetfeed-embed-v1" || len(body.Input) != 2 || body.Dimensions != 512 || body.InputType != "document" {
			t.Errorf("unexpected request: %+v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "emb-1",
			"data": []map[string]any{
				{"index": 0, "embedding": []float64{0.1, 0.2}},
				{"index": 1, "embedding": []float64{0.3, 0.4}},
			},
			"usage": map[string]any{"prompt_tokens": 4, "total_tokens": 4},
		})
	}))
	defer srv.Close()

	key := "sk-af-test"
	name := "assetfeed/assetfeed-embed-v1"
	out, err := newAssetFeedForTest(srv.URL).Embed(
		t.Context(),
		&name,
		EmbedRequest{Texts: []string{"first", "second"}},
		&APIConfig{ApiKey: &key},
		&EmbeddingConfig{Dimension: 512},
		nil,
	)
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if len(out) != 2 || out[1].Index != 1 || out[1].Embedding[1] != 0.4 {
		t.Errorf("embeddings=%+v", out)
	}
}

func TestAssetFeedRerank(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rerank" {
			t.Errorf("path=%s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-af-test" {
			t.Errorf("Authorization=%q", got)
		}
		var body struct {
			Model     string   `json:"model"`
			Query     string   `json:"query"`
			Documents []string `json:"documents"`
			TopN      int      `json:"top_n"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if body.Model != "assetfeed/assetfeed-rerank-v1" || body.Query != "q" || len(body.Documents) != 3 || body.TopN != 2 {
			t.Errorf("unexpected request: %+v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{"index": 2, "relevance_score": 0.9},
				{"index": 0, "relevance_score": 0.4},
			},
		})
	}))
	defer srv.Close()

	key := "sk-af-test"
	name := "assetfeed/assetfeed-rerank-v1"
	resp, err := newAssetFeedForTest(srv.URL).Rerank(
		t.Context(),
		&name,
		RerankRequest{Query: "q", Documents: []string{"a", "b", "c"}},
		&APIConfig{ApiKey: &key},
		&RerankConfig{TopN: 2},
		nil,
	)
	if err != nil {
		t.Fatalf("Rerank: %v", err)
	}
	if len(resp.Data) != 2 || resp.Data[0].Index != 2 || resp.Data[0].RelevanceScore != 0.9 {
		t.Errorf("results=%+v", resp.Data)
	}
}

func TestAssetFeedRerankBatchesOver100(t *testing.T) {
	withSSRFBypass(t)
	var sizes []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Documents []string `json:"documents"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		sizes = append(sizes, len(body.Documents))
		last := len(body.Documents) - 1
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{"index": last, "relevance_score": 0.5 + float64(len(body.Documents))/1000},
				{"index": 0, "relevance_score": 0.1},
			},
		})
	}))
	defer srv.Close()

	key := "sk-af-test"
	name := "assetfeed/assetfeed-rerank-v1"
	resp, err := newAssetFeedForTest(srv.URL).Rerank(
		t.Context(), &name,
		RerankRequest{Query: "q", Documents: make([]string, 150)},
		&APIConfig{ApiKey: &key}, &RerankConfig{TopN: 3}, nil,
	)
	if err != nil {
		t.Fatalf("Rerank: %v", err)
	}
	if len(sizes) != 2 || sizes[0] != 100 || sizes[1] != 50 {
		t.Errorf("batch sizes=%v", sizes)
	}
	// Batch 1 best is index 99 (0.6), batch 2 best is 100+49 (0.55).
	if len(resp.Data) != 3 || resp.Data[0].Index != 99 || resp.Data[1].Index != 149 {
		t.Errorf("results=%+v", resp.Data)
	}
}

func TestAssetFeedImageToTextChat(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path=%s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-af-test" {
			t.Errorf("Authorization=%q", got)
		}
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Content []struct {
					Type     string `json:"type"`
					ImageURL struct {
						URL string `json:"url"`
					} `json:"image_url"`
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if body.Model != "assetfeed/assetfeed-ocr-v1" || len(body.Messages) != 1 ||
			len(body.Messages[0].Content) != 1 || body.Messages[0].Content[0].ImageURL.URL != "data:image/png;base64,AAAA" {
			t.Errorf("unexpected request: %+v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "ocr-1",
			"choices": []map[string]any{{"message": map[string]any{"content": "BTC 100000"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	key := "sk-af-test"
	resp, err := newAssetFeedForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"assetfeed/assetfeed-ocr-v1",
		[]Message{{Role: "user", Content: []map[string]any{
			{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,AAAA"}},
		}}},
		&APIConfig{ApiKey: &key},
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if *resp.Answer != "BTC 100000" {
		t.Errorf("Answer=%q", *resp.Answer)
	}
}

func TestAssetFeedListModelsAndCheckConnection(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "assetfeed/assetfeed-embed-v1"},
				{"id": "assetfeed/assetfeed-rerank-v1"},
			},
		})
	}))
	defer srv.Close()

	key := "sk-af-test"
	model := NewAssetFeedModel(map[string]string{"default": srv.URL + "/api/v1/models"}, URLSuffix{Models: ""})
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &key})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(list) != 2 {
		t.Errorf("models=%v", list)
	}
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &key}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}

func TestAssetFeedEmbedQueryInputType(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			InputType string `json:"input_type"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if body.InputType != "query" {
			t.Errorf("input_type=%q, want query", body.InputType)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"index": 0, "embedding": []float64{0.1}}},
		})
	}))
	defer srv.Close()

	key := "sk-af-test"
	name := "assetfeed/assetfeed-embed-v1"
	if _, err := newAssetFeedForTest(srv.URL).Embed(t.Context(), &name, EmbedRequest{Texts: []string{"q"}, Query: true}, &APIConfig{ApiKey: &key}, nil, nil); err != nil {
		t.Fatalf("Embed: %v", err)
	}
}
