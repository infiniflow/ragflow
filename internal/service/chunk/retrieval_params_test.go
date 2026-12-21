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

package chunk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/service"
	"ragflow/internal/service/dataset"
	"ragflow/internal/service/nlp"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"
)

type translationStubEndpoint struct {
	server  *httptest.Server
	calls   atomic.Int32
	prompts chan string
}

func newTranslationStubEndpoint(t *testing.T, expectedModel, responseBody string, statusCode int) *translationStubEndpoint {
	t.Helper()
	ep := &translationStubEndpoint{prompts: make(chan string, 16)}
	ep.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ep.calls.Add(1)
		var body struct {
			Model    string
			Messages []struct{ Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || (expectedModel != "" && body.Model != expectedModel) || len(body.Messages) != 2 {
			t.Errorf("unexpected translation request: %+v, %v", body, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case ep.prompts <- body.Messages[1].Content:
		default:
			t.Error("unexpected overflow of translation prompts")
		}
		w.Header().Set("Content-Type", "application/json")
		if statusCode != 0 && statusCode != http.StatusOK {
			w.WriteHeader(statusCode)
		}
		fmt.Fprint(w, responseBody)
	}))
	t.Cleanup(ep.server.Close)
	return ep
}

func (e *translationStubEndpoint) drainPrompts() []string {
	var out []string
	for {
		select {
		case p := <-e.prompts:
			out = append(out, p)
		default:
			return out
		}
	}
}

func (e *translationStubEndpoint) reset() {
	e.calls.Store(0)
	e.drainPrompts()
}

type embeddingStubEndpoint struct {
	server *httptest.Server
	inputs chan string
}

func newEmbeddingStubEndpoint(t *testing.T) *embeddingStubEndpoint {
	t.Helper()
	ep := &embeddingStubEndpoint{inputs: make(chan string, 16)}
	ep.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("unexpected embedding request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(body.Input) > 0 {
			select {
			case ep.inputs <- body.Input[0]:
			default:
			}
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[{"embedding":[1.0,0.0],"index":0}]}`)
	}))
	t.Cleanup(ep.server.Close)
	return ep
}

func (e *embeddingStubEndpoint) lastInput(t *testing.T) string {
	t.Helper()
	select {
	case input := <-e.inputs:
		return input
	default:
		t.Fatalf("expected embedding endpoint to receive query input")
		return ""
	}
}

type retrievalCompleteStubEngine struct {
	parseTestDocEngine
	chunks []map[string]interface{}
}

func (e *retrievalCompleteStubEngine) Search(context.Context, *types.SearchRequest) (*types.SearchResult, error) {
	return &types.SearchResult{Chunks: e.chunks, Total: int64(len(e.chunks))}, nil
}

func (e *retrievalCompleteStubEngine) GetFields(chunks []map[string]interface{}, _ []string) map[string]map[string]interface{} {
	res := make(map[string]map[string]interface{}, len(chunks))
	for _, c := range chunks {
		if id, ok := c["id"].(string); ok {
			res[id] = c
		}
	}
	return res
}

func (e *retrievalCompleteStubEngine) GetChunkIDs(chunks []map[string]interface{}) []string {
	ids := make([]string, 0, len(chunks))
	for _, c := range chunks {
		if id, ok := c["id"].(string); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

func (e *retrievalCompleteStubEngine) KNNScores(context.Context, []map[string]interface{}, []float64, int) (map[string]interface{}, error) {
	return nil, nil
}

func (e *retrievalCompleteStubEngine) GetScores(map[string]interface{}) map[string]float64 {
	return nil
}

func (e *retrievalCompleteStubEngine) Ping(context.Context) error { return nil }
func (e *retrievalCompleteStubEngine) Close() error               { return nil }
func (e *retrievalCompleteStubEngine) GetType() string            { return "stub" }
func (e *retrievalCompleteStubEngine) SupportsPageRank() bool     { return false }
func (e *retrievalCompleteStubEngine) FilterDocIdsByMetaPushdown(context.Context, *gorm.DB, []string, []map[string]interface{}, string) []string {
	return nil
}

func captureTestLogs(t *testing.T) *observer.ObservedLogs {
	t.Helper()
	core, logs := observer.New(zapcore.DebugLevel)
	origLogger := common.Logger
	origSugar := common.Sugar
	logger := zap.New(core)
	common.Logger = logger
	common.Sugar = logger.Sugar()
	t.Cleanup(func() {
		common.Logger = origLogger
		common.Sugar = origSugar
	})
	return logs
}

func assertNoMarkersInLogs(t *testing.T, logs *observer.ObservedLogs, markers ...string) {
	t.Helper()
	for _, entry := range logs.All() {
		for _, marker := range markers {
			if marker == "" {
				continue
			}
			if strings.Contains(entry.Message, marker) {
				t.Errorf("log message %q leaked marker %q", entry.Message, marker)
			}
			for _, field := range entry.Context {
				var rendered string
				switch field.Type {
				case zapcore.StringType:
					rendered = field.String
				case zapcore.ErrorType:
					if err, ok := field.Interface.(error); ok && err != nil {
						rendered = err.Error()
					}
				default:
					rendered = fmt.Sprintf("%v", field.Interface)
				}
				if strings.Contains(rendered, marker) {
					t.Errorf("log entry %q field %q=%q leaked marker %q", entry.Message, field.Key, rendered, marker)
				}
			}
		}
	}
}

func TestSearchAppCrossLanguages(t *testing.T) {
	t.Run("same tenant", func(t *testing.T) {
		testSearchAppCrossLanguages(t, "team", "team")
	})
	if common.GetRAGFlowType() != common.EnterpriseEdition {
		t.Run("cross tenant", func(t *testing.T) {
			testSearchAppCrossLanguages(t, "dataset-team", "member")
		})
	}
}

func testSearchAppCrossLanguages(t *testing.T, datasetTenantID, userID string) {
	t.Helper()
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	if err := db.AutoMigrate(&entity.Search{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	insertChunkTestKB(t, "kb", datasetTenantID)
	insertChunkTestDoc(t, "doc", "kb")
	if datasetTenantID != "team" {
		insertChunkTestUserTenant(t, "team", "team")
		insertChunkTestUserTenant(t, userID, datasetTenantID)
		insertChunkTestUserTenant(t, userID, "team")
		insertChunkTestUserTenant(t, userID, userID)
	}
	insertChunkTestUserTenant(t, "other-tenant", "other-tenant")
	insertChunkTestUserTenant(t, "outsider", datasetTenantID)
	insertChunkTestUserTenant(t, "outsider", "outsider")
	ctx := chunkTestContext(t, userID, userID)
	outsiderCtx := chunkTestContext(t, "outsider", "outsider")

	// Model A: explicit single model in Search App's tenant.
	endpointA := newTranslationStubEndpoint(t, "translator-a",
		`{"choices":[{"message":{"role":"assistant","content":"What is\r\nRAG?\n===\nWas ist\nRAG?"}}]}`, http.StatusOK)
	// Model B: tenant default model in Search App's tenant.
	endpointB := newTranslationStubEndpoint(t, "translator-b",
		`{"choices":[{"message":{"role":"assistant","content":"Default translated"}}]}`, http.StatusOK)
	// Failing endpoint for explicit single model HTTP failure test.
	endpointFail := newTranslationStubEndpoint(t, "translator-fail",
		`{"error":{"message":"upstream failure"}}`, http.StatusInternalServerError)
	// Dataset-tenant default model (only used when datasetTenantID != "team" or no search app).
	endpointDatasetDefault := newTranslationStubEndpoint(t, "translator-dataset",
		`{"choices":[{"message":{"role":"assistant","content":"Dataset default translated"}}]}`, http.StatusOK)
	// Other-tenant model that caller has no access to.
	endpointOther := newTranslationStubEndpoint(t, "translator-other",
		`{"choices":[{"message":{"role":"assistant","content":"Other tenant translated"}}]}`, http.StatusOK)

	valid := string(entity.StatusValid)
	app := &entity.Search{ID: "app", TenantID: "team", UserID: userID, CreatedBy: userID, Status: &valid,
		SearchConfig: entity.JSONMap{"chat_id": " team-model ", "cross_languages": []any{" English ", nil, " ", 42, "German"}}}
	tenantlessApp := &entity.Search{ID: "app-no-tenant", TenantID: "", UserID: userID, CreatedBy: userID, Status: &valid,
		SearchConfig: entity.JSONMap{"chat_id": "team-model", "cross_languages": []any{"English"}}}
	for _, row := range []any{
		app,
		tenantlessApp,
		&entity.TenantModelProvider{ID: "provider", UserID: "team", TenantID: "team", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "instance-a", ProviderID: "provider", InstanceName: "local-a", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, endpointA.server.URL)},
		&entity.TenantModelInstance{ID: "instance-b", ProviderID: "provider", InstanceName: "local-b", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, endpointB.server.URL)},
		&entity.TenantModelInstance{ID: "instance-fail", ProviderID: "provider", InstanceName: "local-fail", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, endpointFail.server.URL)},
		&entity.TenantModel{ID: "team-model", ProviderID: "provider", InstanceID: "instance-a", ModelName: "translator-a", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "disabled-model", ProviderID: "provider", InstanceID: "instance-a", ModelName: "translator-a", ModelType: int(entity.ModelTypeChat), Status: "inactive", Extra: "{}"},
		&entity.TenantModel{ID: "default-model", ProviderID: "provider", InstanceID: "instance-b", ModelName: "translator-b", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "failing-model", ProviderID: "provider", InstanceID: "instance-fail", ModelName: "translator-fail", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		&entity.TenantModelProvider{ID: "other-provider", UserID: "other-tenant", TenantID: "other-tenant", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "other-instance", ProviderID: "other-provider", InstanceName: "other", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, endpointOther.server.URL)},
		&entity.TenantModel{ID: "other-model", ProviderID: "other-provider", InstanceID: "other-instance", ModelName: "translator-other", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if datasetTenantID != "team" {
		for _, row := range []any{
			&entity.TenantModelProvider{ID: "ds-provider", UserID: datasetTenantID, TenantID: datasetTenantID, ProviderName: "OpenAI-API-Compatible"},
			&entity.TenantModelInstance{ID: "ds-instance", ProviderID: "ds-provider", InstanceName: "ds-local", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, endpointDatasetDefault.server.URL)},
			&entity.TenantModel{ID: "ds-default-model", ProviderID: "ds-provider", InstanceID: "ds-instance", ModelName: "translator-dataset", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		} {
			if err := db.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", userID, datasetTenantID).
			Update("llm_id", "ds-default-model").Error; err != nil {
			t.Fatal(err)
		}
	}
	// Configure tenant default model B on the search app's tenant.
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", userID, "team").
		Update("llm_id", "default-model").Error; err != nil {
		t.Fatal(err)
	}

	checkTranslation := func(t *testing.T, ep *translationStubEndpoint, want string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "failed to get embedding model") {
			t.Fatalf("expected retrieval to reach the unconfigured embedding model, got %v", err)
		}
		prompts := ep.drainPrompts()
		if want == "" {
			if len(prompts) != 0 {
				t.Errorf("expected no translation calls, got %v", prompts)
			}
			return
		}
		if len(prompts) != 1 {
			t.Fatalf("got %d translation calls, want 1 (%s)", len(prompts), want)
		}
		prompt := strings.ReplaceAll(prompts[0], "\r\n", "\n")
		if !strings.Contains(prompt, "example\n===\n"+want+"\n") {
			t.Errorf("unexpected translation prompt: %q", prompt)
		}
	}
	t.Run("summary", func(t *testing.T) {
		endpointA.reset()
		endpointB.reset()
		opts := service.BuildAskStreamOptions(app.ID, app.SearchConfig)
		if opts.SearchID != app.ID {
			t.Fatalf("SearchID = %q, want %q", opts.SearchID, app.ID)
		}
		if len(opts.CrossLanguages) != 0 {
			t.Fatalf("BuildAskStreamOptions with SearchID must not copy saved languages as request override, got %v", opts.CrossLanguages)
		}
		_, err := NewChunkService().RetrievalTest(ctx, &service.RetrievalTestRequest{
			Question: "example", Datasets: []string{"kb"}, SearchID: &opts.SearchID, CrossLanguages: opts.CrossLanguages,
		})
		checkTranslation(t, endpointA, "English, German", err)
		if got := endpointB.calls.Load(); got != 0 {
			t.Errorf("default model B calls = %d, want 0", got)
		}
	})
	saveConfig := func(t *testing.T, chatID any, languages any) {
		t.Helper()
		config := entity.JSONMap{"chat_id": chatID, "cross_languages": languages}
		if err := db.Model(&entity.Search{}).Where("id = ?", app.ID).Update("search_config", config).Error; err != nil {
			t.Fatal(err)
		}
	}
	saved := app.SearchConfig["cross_languages"]
	for _, tc := range []struct {
		name       string
		configured any
		requested  []string
		want       string
	}{
		{"saved languages", saved, nil, "English, German"},
		{"blank request", saved, []string{" "}, "English, German"},
		{"explicit languages", saved, []string{" French ", ""}, "French"},
		{"empty saved list", []string{}, []string{"French"}, "French"},
		{"disabled", []string{}, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saveConfig(t, " team-model ", tc.configured)
			t.Run("dataset", func(t *testing.T) {
				endpointA.reset()
				endpointB.reset()
				_, err := dataset.NewDatasetService().SearchDatasets(ctx, &service.SearchDatasetsRequest{
					Question: "example", DatasetIDs: []string{"kb"}, SearchID: &app.ID, CrossLanguages: tc.requested,
				})
				checkTranslation(t, endpointA, tc.want, err)
				if got := endpointB.calls.Load(); got != 0 {
					t.Errorf("default model B calls = %d, want 0", got)
				}
			})
			t.Run("searchbot", func(t *testing.T) {
				endpointA.reset()
				endpointB.reset()
				_, err := NewChunkService().RetrievalTest(ctx, &service.RetrievalTestRequest{
					Question: "example", Datasets: []string{"kb"}, SearchID: &app.ID, CrossLanguages: tc.requested,
				})
				checkTranslation(t, endpointA, tc.want, err)
				if got := endpointB.calls.Load(); got != 0 {
					t.Errorf("default model B calls = %d, want 0", got)
				}
			})
		})
	}
	if datasetTenantID == "team" {
		t.Run("direct dataset search uses dataset default", func(t *testing.T) {
			endpointA.reset()
			endpointB.reset()
			_, err := dataset.NewDatasetService().SearchDatasets(ctx, &service.SearchDatasetsRequest{
				Question: "example", DatasetIDs: []string{"kb"}, CrossLanguages: []string{"French"},
			})
			checkTranslation(t, endpointB, "French", err)
			if got := endpointA.calls.Load(); got != 0 {
				t.Errorf("explicit model A calls = %d, want 0", got)
			}
		})
		t.Run("direct chunk retrieval uses dataset default", func(t *testing.T) {
			endpointA.reset()
			endpointB.reset()
			_, err := NewChunkService().RetrievalTest(ctx, &service.RetrievalTestRequest{
				Question: "example", Datasets: []string{"kb"}, CrossLanguages: []string{"French"},
			})
			checkTranslation(t, endpointB, "French", err)
			if got := endpointA.calls.Load(); got != 0 {
				t.Errorf("explicit model A calls = %d, want 0", got)
			}
		})
	}

	// Verify default model B works on its own when chat_id is empty, and that
	// unavailable/disabled/inaccessible/failing explicit models NEVER fall back to B.
	for _, tc := range []struct {
		name      string
		chatID    any
		wantB     string
		wantFail  int32
		wantOther int32
	}{
		{"tenant default works when chat_id empty", "", "English, German", 0, 0},
		{"malformed model never falls back to default", 42, "", 0, 0},
		{"null model never falls back to default", nil, "", 0, 0},
		{"deleted explicit model never falls back to default", "missing-model", "", 0, 0},
		{"disabled explicit model never falls back to default", "disabled-model", "", 0, 0},
		{"inaccessible explicit model never falls back to default", "other-model", "", 0, 0},
		{"failing explicit model never falls back to default", "failing-model", "", 1, 0},
		{"missing group never falls back to default", "gp-0123456789abcdef0123456789abcdef", "", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saveConfig(t, tc.chatID, saved)
			for _, path := range []string{"dataset", "searchbot"} {
				t.Run(path, func(t *testing.T) {
					endpointA.reset()
					endpointB.reset()
					endpointFail.reset()
					endpointOther.reset()
					var err error
					if path == "dataset" {
						_, err = dataset.NewDatasetService().SearchDatasets(ctx, &service.SearchDatasetsRequest{
							Question: "example", DatasetIDs: []string{"kb"}, SearchID: &app.ID,
						})
					} else {
						_, err = NewChunkService().RetrievalTest(ctx, &service.RetrievalTestRequest{
							Question: "example", Datasets: []string{"kb"}, SearchID: &app.ID,
						})
					}
					checkTranslation(t, endpointB, tc.wantB, err)
					if got := endpointA.calls.Load(); got != 0 {
						t.Errorf("endpoint A calls = %d, want 0", got)
					}
					if got := endpointFail.calls.Load(); got != tc.wantFail {
						t.Errorf("failing endpoint calls = %d, want %d", got, tc.wantFail)
					}
					if got := endpointOther.calls.Load(); got != tc.wantOther {
						t.Errorf("other-tenant endpoint calls = %d, want %d", got, tc.wantOther)
					}
				})
			}
		})
	}

	t.Run("missing search tenant never falls back to dataset default", func(t *testing.T) {
		for _, path := range []string{"dataset", "searchbot"} {
			t.Run(path, func(t *testing.T) {
				endpointA.reset()
				endpointB.reset()
				endpointDatasetDefault.reset()
				var err error
				if path == "dataset" {
					_, err = dataset.NewDatasetService().SearchDatasets(ctx, &service.SearchDatasetsRequest{
						Question: "example", DatasetIDs: []string{"kb"}, SearchID: &tenantlessApp.ID,
					})
				} else {
					_, err = NewChunkService().RetrievalTest(ctx, &service.RetrievalTestRequest{
						Question: "example", Datasets: []string{"kb"}, SearchID: &tenantlessApp.ID,
					})
				}
				if err == nil {
					t.Fatalf("expected error for search app with missing tenant, got nil")
				}
				if got := endpointA.calls.Load(); got != 0 {
					t.Errorf("endpoint A calls = %d, want 0", got)
				}
				if got := endpointB.calls.Load(); got != 0 {
					t.Errorf("endpoint B calls = %d, want 0", got)
				}
				if got := endpointDatasetDefault.calls.Load(); got != 0 {
					t.Errorf("dataset default calls = %d, want 0", got)
				}
			})
		}
	})

	t.Run("unauthorized caller rejected with zero model calls", func(t *testing.T) {
		saveConfig(t, "team-model", saved)
		for _, path := range []string{"dataset", "searchbot"} {
			t.Run(path, func(t *testing.T) {
				endpointA.reset()
				endpointB.reset()
				var err error
				if path == "dataset" {
					_, err = dataset.NewDatasetService().SearchDatasets(outsiderCtx, &service.SearchDatasetsRequest{
						Question: "example", DatasetIDs: []string{"kb"}, SearchID: &app.ID,
					})
				} else {
					_, err = NewChunkService().RetrievalTest(outsiderCtx, &service.RetrievalTestRequest{
						Question: "example", Datasets: []string{"kb"}, SearchID: &app.ID,
					})
				}
				if !errors.Is(err, permission.ErrPermissionDenied) {
					t.Fatalf("err = %v, want permission denied", err)
				}
				if got := endpointA.calls.Load(); got != 0 {
					t.Errorf("endpoint A calls = %d, want 0", got)
				}
				if got := endpointB.calls.Load(); got != 0 {
					t.Errorf("endpoint B calls = %d, want 0", got)
				}
			})
		}
	})

	if datasetTenantID == app.TenantID {
		t.Run("multiline translations", func(t *testing.T) {
			endpointA.reset()
			got, err := service.CrossLanguages(ctx, app.TenantID, "team-model", "What is RAG?", []string{"English", "German"})
			if err != nil {
				t.Fatal(err)
			}
			if got != "What is RAG?\nWas ist RAG?" {
				t.Errorf("unexpected translated question: %q", got)
			}
		})
	}
}

func TestSearchAppCrossLanguagesLogPrivacy(t *testing.T) {
	if err := nlp.InitQueryBuilder(""); err != nil {
		t.Fatal(err)
	}
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	if err := db.AutoMigrate(&entity.Search{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	insertChunkTestKB(t, "kb", "team")
	insertChunkTestDoc(t, "doc", "kb")
	ctx := chunkTestContext(t, "team", "team")

	const (
		queryMarker      = "QUERY_SECRET_MARKER_7F3A"
		translatedMarker = "TRANSLATED_SECRET_MARKER_9B2C"
		keywordMarker    = "KEYWORD_SECRET_MARKER_4D1E"
		errorEchoMarker  = "ERROR_ECHO_SECRET_MARKER_8E5F"
		filterMarker     = "FILTER_SECRET_MARKER_6A4B"
	)

	translateOK := newTranslationStubEndpoint(t, "translator-ok",
		fmt.Sprintf(`{"choices":[{"message":{"role":"assistant","content":"%s === %s_de"}}]}`, translatedMarker, translatedMarker), http.StatusOK)
	translateHTTPFail := newTranslationStubEndpoint(t, "translator-http-err",
		fmt.Sprintf(`{"error":{"message":"echo %s %s"}}`, errorEchoMarker, queryMarker), http.StatusBadRequest)
	translateUpstreamErr := newTranslationStubEndpoint(t, "translator-upstream-err",
		fmt.Sprintf(`{"error":{"message":"upstream %s %s"}}`, errorEchoMarker, queryMarker), http.StatusOK)
	keywordOK := newTranslationStubEndpoint(t, "keyword-model",
		fmt.Sprintf(`{"choices":[{"message":{"role":"assistant","content":"%s"}}]}`, keywordMarker), http.StatusOK)
	embdEP := newEmbeddingStubEndpoint(t)

	valid := string(entity.StatusValid)
	app := &entity.Search{ID: "app", TenantID: "team", UserID: "team", CreatedBy: "team", Status: &valid,
		SearchConfig: entity.JSONMap{"chat_id": "model-ok", "cross_languages": []any{"English", "German"}}}
	for _, row := range []any{
		app,
		&entity.TenantModelProvider{ID: "provider", UserID: "team", TenantID: "team", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "inst-ok", ProviderID: "provider", InstanceName: "ok", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, translateOK.server.URL)},
		&entity.TenantModelInstance{ID: "inst-http-err", ProviderID: "provider", InstanceName: "http-err", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, translateHTTPFail.server.URL)},
		&entity.TenantModelInstance{ID: "inst-up-err", ProviderID: "provider", InstanceName: "up-err", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, translateUpstreamErr.server.URL)},
		&entity.TenantModelInstance{ID: "inst-kw", ProviderID: "provider", InstanceName: "kw", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, keywordOK.server.URL)},
		&entity.TenantModelInstance{ID: "inst-embd", ProviderID: "provider", InstanceName: "embd", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, embdEP.server.URL)},
		&entity.TenantModel{ID: "model-ok", ProviderID: "provider", InstanceID: "inst-ok", ModelName: "translator-ok", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-http-err", ProviderID: "provider", InstanceID: "inst-http-err", ModelName: "translator-http-err", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-up-err", ProviderID: "provider", InstanceID: "inst-up-err", ModelName: "translator-upstream-err", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-kw", ProviderID: "provider", InstanceID: "inst-kw", ModelName: "keyword-model", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-embd", ProviderID: "provider", InstanceID: "inst-embd", ModelName: "embed-test", ModelType: int(entity.ModelTypeEmbedding), Status: "active", Extra: "{}"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb").Update("embd_id", "model-embd").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", "team", "team").Update("llm_id", "model-kw").Error; err != nil {
		t.Fatal(err)
	}

	svc := &ChunkService{
		docEngine:     &retrievalCompleteStubEngine{},
		kbDAO:         dao.NewKnowledgebaseDAO(),
		documentDAO:   dao.NewDocumentDAO(),
		searchService: service.NewSearchService(),
	}
	saveConfig := func(t *testing.T, chatID string, languages any) {
		t.Helper()
		if err := db.Model(&entity.Search{}).Where("id = ?", app.ID).
			Update("search_config", entity.JSONMap{"chat_id": chatID, "cross_languages": languages}).Error; err != nil {
			t.Fatal(err)
		}
	}

	kwEnabled := true
	cases := []struct {
		name          string
		chatID        string
		languages     any
		keyword       *bool
		keywordError  bool
		filter        map[string]interface{}
		wantEmbdInput string
	}{
		{
			name:          "translation success",
			chatID:        "model-ok",
			languages:     []any{"English", "German"},
			wantEmbdInput: translatedMarker + "\n" + translatedMarker + "_de",
		},
		{
			name:          "translation disabled",
			chatID:        "model-ok",
			languages:     []any{},
			filter:        map[string]interface{}{"method": "manual", "manual": []interface{}{map[string]interface{}{"key": "tag", "op": "is", "value": filterMarker}}},
			wantEmbdInput: queryMarker,
		},
		{
			name:          "translation http error with body echo",
			chatID:        "model-http-err",
			languages:     []any{"English"},
			wantEmbdInput: queryMarker,
		},
		{
			name:          "translation upstream error with echo",
			chatID:        "model-up-err",
			languages:     []any{"English"},
			wantEmbdInput: queryMarker,
		},
		{
			name:          "keyword HTTP error with body echo",
			chatID:        "model-ok",
			languages:     []any{},
			keyword:       &kwEnabled,
			keywordError:  true,
			wantEmbdInput: queryMarker,
		},
		{
			name:          "translation and keyword extraction",
			chatID:        "model-ok",
			languages:     []any{"English"},
			keyword:       &kwEnabled,
			wantEmbdInput: translatedMarker + "\n" + translatedMarker + "_de," + keywordMarker,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			saveConfig(t, tc.chatID, tc.languages)
			if tc.keyword != nil {
				model := "model-kw"
				if tc.keywordError {
					model = "model-http-err"
				}
				if err := db.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", "team", "team").Update("llm_id", model).Error; err != nil {
					t.Fatal(err)
				}
			}
			logs := captureTestLogs(t)
			resp, err := svc.RetrievalTest(ctx, &service.RetrievalTestRequest{
				Question: queryMarker,
				Datasets: []string{"kb"},
				SearchID: &app.ID,
				Keyword:  tc.keyword,
				Filter:   tc.filter,
			})
			if err != nil {
				t.Fatalf("RetrievalTest failed: %v", err)
			}
			if resp == nil {
				t.Fatal("expected non-nil response")
			}
			if got := embdEP.lastInput(t); got != tc.wantEmbdInput {
				t.Errorf("embedding input = %q, want %q", got, tc.wantEmbdInput)
			}
			assertNoMarkersInLogs(t, logs, queryMarker, translatedMarker, keywordMarker, errorEchoMarker, filterMarker)
			if tc.keywordError && logs.FilterMessage("Failed to extract keywords from question").Len() != 1 {
				t.Error("expected keyword failure to be logged once")
			}

			var sawStarted, sawCompleted, sawChunkCount bool
			for _, entry := range logs.All() {
				switch entry.Message {
				case "RetrievalTest started":
					sawStarted = true
				case "RetrievalTest completed":
					sawCompleted = true
					for _, f := range entry.Context {
						if f.Key == "chunkCount" {
							sawChunkCount = true
						}
					}
				}
			}
			if !sawStarted || !sawCompleted || !sawChunkCount {
				t.Errorf("missing expected lifecycle logs: started=%v completed=%v chunkCount=%v", sawStarted, sawCompleted, sawChunkCount)
			}
		})
	}
}

func TestSearchAppCrossLanguagesConfigSnapshotConsistency(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	if err := db.AutoMigrate(&entity.Search{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	insertChunkTestKB(t, "kb", "team")
	insertChunkTestDoc(t, "doc", "kb")
	ctx := chunkTestContext(t, "team", "team")

	endpointA := newTranslationStubEndpoint(t, "model-a-name",
		`{"choices":[{"message":{"role":"assistant","content":"Translated A"}}]}`, http.StatusOK)
	endpointB := newTranslationStubEndpoint(t, "model-b-name",
		`{"choices":[{"message":{"role":"assistant","content":"Translated B"}}]}`, http.StatusOK)

	valid := string(entity.StatusValid)
	app := &entity.Search{ID: "app", TenantID: "team", UserID: "team", CreatedBy: "team", Status: &valid,
		SearchConfig: entity.JSONMap{"chat_id": "model-a", "cross_languages": []any{"English"}}}
	for _, row := range []any{
		app,
		&entity.TenantModelProvider{ID: "provider", UserID: "team", TenantID: "team", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "inst-a", ProviderID: "provider", InstanceName: "a", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, endpointA.server.URL)},
		&entity.TenantModelInstance{ID: "inst-b", ProviderID: "provider", InstanceName: "b", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, endpointB.server.URL)},
		&entity.TenantModel{ID: "model-a", ProviderID: "provider", InstanceID: "inst-a", ModelName: "model-a-name", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-b", ProviderID: "provider", InstanceID: "inst-b", ModelName: "model-b-name", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	saveConfig := func(t *testing.T, chatID string, languages any) {
		t.Helper()
		if err := db.Model(&entity.Search{}).Where("id = ?", app.ID).
			Update("search_config", entity.JSONMap{"chat_id": chatID, "cross_languages": languages}).Error; err != nil {
			t.Fatal(err)
		}
	}

	t.Run("updated to German and model B uses single snapshot", func(t *testing.T) {
		saveConfig(t, "model-a", []any{"English"})
		opts := service.BuildAskStreamOptions(app.ID, entity.JSONMap{"chat_id": "model-a", "cross_languages": []any{"English"}})
		if opts.SearchID != app.ID || len(opts.CrossLanguages) != 0 {
			t.Fatalf("unexpected BuildAskStreamOptions: SearchID=%q CrossLanguages=%v", opts.SearchID, opts.CrossLanguages)
		}

		// Simulate editor saving German + model B before retrieval runs.
		saveConfig(t, "model-b", []any{"German"})
		endpointA.reset()
		endpointB.reset()

		_, err := NewChunkService().RetrievalTest(ctx, &service.RetrievalTestRequest{
			Question: "example", Datasets: []string{"kb"}, SearchID: &opts.SearchID, CrossLanguages: opts.CrossLanguages,
		})
		if err == nil || !strings.Contains(err.Error(), "failed to get embedding model") {
			t.Fatalf("unexpected retrieval error: %v", err)
		}
		if got := endpointA.calls.Load(); got != 0 {
			t.Errorf("model A calls = %d, want 0", got)
		}
		promptsB := endpointB.drainPrompts()
		if len(promptsB) != 1 || !strings.Contains(strings.ReplaceAll(promptsB[0], "\r\n", "\n"), "example\n===\nGerman\n") {
			t.Errorf("model B prompts = %q, want single German translation", promptsB)
		}
	})

	t.Run("cleared languages stops translation on both endpoints", func(t *testing.T) {
		saveConfig(t, "model-a", []any{"English"})
		opts := service.BuildAskStreamOptions(app.ID, entity.JSONMap{"chat_id": "model-a", "cross_languages": []any{"English"}})

		// Editor clears cross_languages and switches model to B.
		saveConfig(t, "model-b", []any{})
		endpointA.reset()
		endpointB.reset()

		_, err := NewChunkService().RetrievalTest(ctx, &service.RetrievalTestRequest{
			Question: "example", Datasets: []string{"kb"}, SearchID: &opts.SearchID, CrossLanguages: opts.CrossLanguages,
		})
		if err == nil || !strings.Contains(err.Error(), "failed to get embedding model") {
			t.Fatalf("unexpected retrieval error: %v", err)
		}
		if got := endpointA.calls.Load(); got != 0 {
			t.Errorf("model A calls = %d, want 0", got)
		}
		if got := endpointB.calls.Load(); got != 0 {
			t.Errorf("model B calls = %d, want 0", got)
		}
	})

	t.Run("explicit French still overrides saved German", func(t *testing.T) {
		saveConfig(t, "model-b", []any{"German"})
		endpointA.reset()
		endpointB.reset()

		_, err := NewChunkService().RetrievalTest(ctx, &service.RetrievalTestRequest{
			Question: "example", Datasets: []string{"kb"}, SearchID: &app.ID, CrossLanguages: []string{"French"},
		})
		if err == nil || !strings.Contains(err.Error(), "failed to get embedding model") {
			t.Fatalf("unexpected retrieval error: %v", err)
		}
		if got := endpointA.calls.Load(); got != 0 {
			t.Errorf("model A calls = %d, want 0", got)
		}
		promptsB := endpointB.drainPrompts()
		if len(promptsB) != 1 || !strings.Contains(strings.ReplaceAll(promptsB[0], "\r\n", "\n"), "example\n===\nFrench\n") {
			t.Errorf("model B prompts = %q, want single French translation", promptsB)
		}
	})
}

func TestSearchAppCrossLanguagesNonMemberAndPermissionPaths(t *testing.T) {
	if common.GetRAGFlowType() == common.EnterpriseEdition {
		t.Skip("community search app ownership fixture")
	}
	if err := nlp.InitQueryBuilder(""); err != nil {
		t.Fatal(err)
	}
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	if err := db.AutoMigrate(&entity.Search{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	insertChunkTestKB(t, "kb", "dataset-team")
	insertChunkTestDoc(t, "doc", "kb")
	insertChunkTestUserTenant(t, "app-team", "app-team")
	insertChunkTestUserTenant(t, "non-member", "dataset-team")
	insertChunkTestUserTenant(t, "non-member", "non-member")
	insertChunkTestUserTenant(t, "outsider", "dataset-team")
	insertChunkTestUserTenant(t, "outsider", "outsider")

	nonMemberCtx := chunkTestContext(t, "non-member", "dataset-team")
	outsiderCtx := chunkTestContext(t, "outsider", "dataset-team")

	appModelEP := newTranslationStubEndpoint(t, "app-translator",
		`{"choices":[{"message":{"role":"assistant","content":"App translated"}}]}`, http.StatusOK)
	appDefaultEP := newTranslationStubEndpoint(t, "app-default",
		`{"choices":[{"message":{"role":"assistant","content":"App default translated"}}]}`, http.StatusOK)
	datasetDefaultEP := newTranslationStubEndpoint(t, "ds-default",
		`{"choices":[{"message":{"role":"assistant","content":"Dataset default translated"}}]}`, http.StatusOK)
	embdEP := newEmbeddingStubEndpoint(t)

	valid := string(entity.StatusValid)
	// Caller "non-member" owns the search app (so GetDetail grants OperationRun),
	// but is NOT a member of "app-team" (so ModelFactory rejects model usage).
	app := &entity.Search{ID: "shared-app", TenantID: "app-team", UserID: "non-member", CreatedBy: "non-member", Status: &valid,
		SearchConfig: entity.JSONMap{"chat_id": "app-model", "cross_languages": []any{"English"}}}
	for _, row := range []any{
		app,
		&entity.TenantModelProvider{ID: "app-prov", UserID: "app-team", TenantID: "app-team", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "app-inst", ProviderID: "app-prov", InstanceName: "app", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, appModelEP.server.URL)},
		&entity.TenantModelInstance{ID: "app-def-inst", ProviderID: "app-prov", InstanceName: "app-def", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, appDefaultEP.server.URL)},
		&entity.TenantModel{ID: "app-model", ProviderID: "app-prov", InstanceID: "app-inst", ModelName: "app-translator", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "app-default", ProviderID: "app-prov", InstanceID: "app-def-inst", ModelName: "app-default", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		&entity.TenantModelProvider{ID: "ds-prov", UserID: "dataset-team", TenantID: "dataset-team", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "ds-inst", ProviderID: "ds-prov", InstanceName: "ds", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, datasetDefaultEP.server.URL)},
		&entity.TenantModelInstance{ID: "ds-embd-inst", ProviderID: "ds-prov", InstanceName: "ds-embd", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, embdEP.server.URL)},
		&entity.TenantModel{ID: "ds-default", ProviderID: "ds-prov", InstanceID: "ds-inst", ModelName: "ds-default", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "ds-embd", ProviderID: "ds-prov", InstanceID: "ds-embd-inst", ModelName: "ds-embed", ModelType: int(entity.ModelTypeEmbedding), Status: "active", Extra: "{}"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb").Update("embd_id", "ds-embd").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", "app-team", "app-team").Update("llm_id", "app-default").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", "non-member", "dataset-team").Update("llm_id", "ds-default").Error; err != nil {
		t.Fatal(err)
	}

	svc := &ChunkService{
		docEngine:     &retrievalCompleteStubEngine{},
		kbDAO:         dao.NewKnowledgebaseDAO(),
		documentDAO:   dao.NewDocumentDAO(),
		searchService: service.NewSearchService(),
	}

	t.Run("authorized app caller without app-tenant model access falls back to original question without hitting any other model", func(t *testing.T) {
		appModelEP.reset()
		appDefaultEP.reset()
		datasetDefaultEP.reset()

		resp, err := svc.RetrievalTest(nonMemberCtx, &service.RetrievalTestRequest{
			Question: "original-question", Datasets: []string{"kb"}, SearchID: &app.ID,
		})
		if err != nil {
			t.Fatalf("RetrievalTest returned error: %v", err)
		}
		if resp == nil {
			t.Fatal("expected non-nil response")
		}
		if got := embdEP.lastInput(t); got != "original-question" {
			t.Errorf("embedding input = %q, want original-question", got)
		}
		if got := appModelEP.calls.Load(); got != 0 {
			t.Errorf("app model calls = %d, want 0", got)
		}
		if got := appDefaultEP.calls.Load(); got != 0 {
			t.Errorf("app default calls = %d, want 0", got)
		}
		if got := datasetDefaultEP.calls.Load(); got != 0 {
			t.Errorf("dataset default calls = %d, want 0", got)
		}
	})

	t.Run("caller without search app access is rejected with zero model calls", func(t *testing.T) {
		appModelEP.reset()
		appDefaultEP.reset()
		datasetDefaultEP.reset()

		_, err := svc.RetrievalTest(outsiderCtx, &service.RetrievalTestRequest{
			Question: "original-question", Datasets: []string{"kb"}, SearchID: &app.ID,
		})
		if !errors.Is(err, permission.ErrPermissionDenied) {
			t.Fatalf("err = %v, want permission denied", err)
		}
		if got := appModelEP.calls.Load(); got != 0 {
			t.Errorf("app model calls = %d, want 0", got)
		}
		if got := appDefaultEP.calls.Load(); got != 0 {
			t.Errorf("app default calls = %d, want 0", got)
		}
		if got := datasetDefaultEP.calls.Load(); got != 0 {
			t.Errorf("dataset default calls = %d, want 0", got)
		}
	})
}

func TestRetrievalTestResolvesSavedRerankerInSearchTenant(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	if err := db.AutoMigrate(&entity.Search{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	insertChunkTestKB(t, "kb", "dataset-team")
	insertChunkTestUserTenant(t, "team", "team")
	insertChunkTestUserTenant(t, "member", "dataset-team")
	insertChunkTestUserTenant(t, "member", "team")
	insertChunkTestUserTenant(t, "member", "member")
	if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb").
		Update("embd_id", "BAAI/bge-large-en-v1.5@embed@Builtin").Error; err != nil {
		t.Fatal(err)
	}
	valid := string(entity.StatusValid)
	app := &entity.Search{ID: "app", TenantID: "team", CreatedBy: "member", Status: &valid,
		SearchConfig: entity.JSONMap{"rerank_id": " team-model "}}
	for _, row := range []any{
		app,
		&entity.TenantModelProvider{ID: "team-provider", UserID: "team", TenantID: "team", ProviderName: "Xinference"},
		&entity.TenantModelInstance{ID: "team-instance", ProviderID: "team-provider", InstanceName: "local", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "team-model", ProviderID: "team-provider", InstanceID: "team-instance", ModelName: "test-reranker", ModelType: int(entity.ModelTypeRerank), Status: "active"},
		&entity.TenantModel{ID: "other-team-model", ProviderID: "team-provider", InstanceID: "team-instance", ModelName: "other-reranker", ModelType: int(entity.ModelTypeRerank), Status: "active"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	chunkTestContext(t, "member", "team")
	chunkTestContext(t, "member", "dataset-team")
	ctx := chunkTestContext(t, "member", "member")
	svc := &ChunkService{kbDAO: dao.NewKnowledgebaseDAO(), searchService: service.NewSearchService()}
	// Page 2 is rejected after resolving the reranker and before querying the index.
	req := &service.RetrievalTestRequest{Question: "example", Datasets: []string{"kb"}, SearchID: &app.ID, Page: intPtr(2)}
	_, err := svc.RetrievalTest(ctx, req)
	if common.GetRAGFlowType() == common.EnterpriseEdition {
		if !errors.Is(err, permission.ErrResourceNotFound) {
			t.Errorf("retrieval with a dataset outside the active tenant returned %v, want resource not found", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), "Pagination is not supported when rerank_mdl is specified") {
		t.Errorf("saved reranker returned %v, want rerank pagination error", err)
	}

	opts := service.BuildAskStreamOptions(app.ID, app.SearchConfig)
	req.RerankID = opts.RerankID
	if _, err := svc.RetrievalTest(ctx, req); err == nil || !strings.Contains(err.Error(), "Pagination is not supported when rerank_mdl is specified") {
		t.Errorf("saved reranker forwarded by Ask returned %v, want rerank pagination error", err)
	}

	otherModel := "other-team-model"
	req.RerankID = &otherModel
	if _, err := svc.RetrievalTest(ctx, req); err == nil || !strings.Contains(err.Error(), "can use only its owner's model configuration") {
		t.Errorf("explicit model override returned %v, want active tenant ownership error", err)
	}
}

func floatPtr(v float64) *float64 { return &v }

func intPtr(v int) *int { return &v }

// TestResolveSearchbotRetrievalParams_EndpointDefaults: no request value and
// no saved config leaves the endpoint defaults.
func TestResolveSearchbotRetrievalParams_EndpointDefaults(t *testing.T) {
	threshold, weight, topK := resolveSearchbotRetrievalParams(&service.RetrievalTestRequest{}, nil)
	if threshold != 0.0 {
		t.Errorf("similarityThreshold = %v, want 0.0", threshold)
	}
	if weight != 0.3 {
		t.Errorf("vectorSimilarityWeight = %v, want 0.3", weight)
	}
	if topK != 1024 {
		t.Errorf("topK = %d, want 1024", topK)
	}
}

// TestResolveSearchbotRetrievalParams_RequestWins: a request value beats the
// saved config and the endpoint default.
func TestResolveSearchbotRetrievalParams_RequestWins(t *testing.T) {
	req := &service.RetrievalTestRequest{
		SimilarityThreshold:    floatPtr(0.5),
		VectorSimilarityWeight: floatPtr(0.8),
		TopK:                   intPtr(100),
	}
	searchConfig := map[string]interface{}{
		"similarity_threshold":     0.1,
		"vector_similarity_weight": 0.9,
		"top_k":                    50,
	}
	threshold, weight, topK := resolveSearchbotRetrievalParams(req, searchConfig)
	if threshold != 0.5 {
		t.Errorf("similarityThreshold = %v, want 0.5", threshold)
	}
	if weight != 0.8 {
		t.Errorf("vectorSimilarityWeight = %v, want 0.8", weight)
	}
	if topK != 100 {
		t.Errorf("topK = %d, want 100", topK)
	}
}

// TestResolveSearchbotRetrievalParams_SavedConfigFallback: an omitted request
// value falls back to the saved config.
func TestResolveSearchbotRetrievalParams_SavedConfigFallback(t *testing.T) {
	searchConfig := map[string]interface{}{
		"similarity_threshold":     0.2,
		"vector_similarity_weight": 0.7,
		"top_k":                    200,
	}
	threshold, weight, topK := resolveSearchbotRetrievalParams(&service.RetrievalTestRequest{}, searchConfig)
	if threshold != 0.2 {
		t.Errorf("similarityThreshold = %v, want 0.2 from search_config", threshold)
	}
	if weight != 0.7 {
		t.Errorf("vectorSimilarityWeight = %v, want 0.7 from search_config", weight)
	}
	if topK != 200 {
		t.Errorf("topK = %d, want 200 from search_config", topK)
	}
}

// TestResolveSearchbotRetrievalParams_KeywordsWeightConfig: a config carrying
// only keywords_similarity_weight drives vector as 1 - keywords.
func TestResolveSearchbotRetrievalParams_KeywordsWeightConfig(t *testing.T) {
	searchConfig := map[string]interface{}{"keywords_similarity_weight": 0.7}
	_, weight, _ := resolveSearchbotRetrievalParams(&service.RetrievalTestRequest{}, searchConfig)
	if math.Abs(weight-0.3) > 1e-9 {
		t.Errorf("vectorSimilarityWeight = %v, want 0.3 (1 - 0.7)", weight)
	}
}

// TestResolveSearchbotRetrievalParams_ExplicitZeroWins: an explicit zero
// overrides the saved config — it is how a caller disables the threshold floor
// or selects a zero vector weight. Only a nil pointer means "omitted".
func TestResolveSearchbotRetrievalParams_ExplicitZeroWins(t *testing.T) {
	req := &service.RetrievalTestRequest{
		SimilarityThreshold:    floatPtr(0),
		VectorSimilarityWeight: floatPtr(0),
		TopK:                   intPtr(0),
	}
	searchConfig := map[string]interface{}{
		"similarity_threshold":     0.15,
		"vector_similarity_weight": 0.6,
		"top_k":                    300,
	}
	threshold, weight, topK := resolveSearchbotRetrievalParams(req, searchConfig)
	if threshold != 0 {
		t.Errorf("similarityThreshold = %v, want the explicit 0", threshold)
	}
	if weight != 0 {
		t.Errorf("vectorSimilarityWeight = %v, want the explicit 0", weight)
	}
	if topK != 0 {
		t.Errorf("topK = %d, want the explicit 0", topK)
	}
}

// TestResolveSearchbotRetrievalParams_PartialConfig: fields the saved config
// omits keep their endpoint defaults.
func TestResolveSearchbotRetrievalParams_PartialConfig(t *testing.T) {
	searchConfig := map[string]interface{}{"similarity_threshold": 0.4}
	threshold, weight, topK := resolveSearchbotRetrievalParams(&service.RetrievalTestRequest{}, searchConfig)
	if threshold != 0.4 {
		t.Errorf("similarityThreshold = %v, want 0.4 from search_config", threshold)
	}
	if weight != 0.3 {
		t.Errorf("vectorSimilarityWeight = %v, want 0.3 default", weight)
	}
	if topK != 1024 {
		t.Errorf("topK = %d, want 1024 default", topK)
	}
}
