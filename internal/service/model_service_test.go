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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/permission"
	"ragflow/internal/testutil"
)

type remoteModelProbeDriver struct {
	*modelModule.DummyModel
	remoteModels []modelModule.ListModelResponse
	listCalls    int
	listConfig   *modelModule.APIConfig
	baseURLs     map[string]string
	embedCalls   int
	checkCalls   int
	checkErr     error
	checkConfig  *modelModule.APIConfig
}

func (d *remoteModelProbeDriver) ListModels(_ context.Context, apiConfig *modelModule.APIConfig) ([]modelModule.ListModelResponse, error) {
	d.listCalls++
	d.listConfig = apiConfig
	return d.remoteModels, nil
}

func (d *remoteModelProbeDriver) NewInstance(baseURLs map[string]string) modelModule.ModelDriver {
	d.baseURLs = baseURLs
	return d
}

func (d *remoteModelProbeDriver) Embed(context.Context, *string, modelModule.EmbedRequest, *modelModule.APIConfig, *modelModule.EmbeddingConfig, *common.ModelUsage) ([]modelModule.EmbeddingData, error) {
	d.embedCalls++
	return nil, nil
}

func (d *remoteModelProbeDriver) CheckConnection(_ context.Context, apiConfig *modelModule.APIConfig) error {
	d.checkCalls++
	d.checkConfig = apiConfig
	return d.checkErr
}

type ocrVerificationProbeDriver struct {
	*modelModule.DummyModel
	verifyCalls int
	ocrCalls    int
}

func (d *ocrVerificationProbeDriver) VerifyOCRConnection(context.Context, *modelModule.APIConfig) error {
	d.verifyCalls++
	return nil
}

func (d *ocrVerificationProbeDriver) OCRFile(context.Context, *string, []byte, *string, *modelModule.APIConfig, *modelModule.OCRConfig, *common.ModelUsage) (*modelModule.OCRFileResponse, error) {
	d.ocrCalls++
	return nil, nil
}

func TestVerifyOCRModelUsesProviderConnectionVerifier(t *testing.T) {
	driver := &ocrVerificationProbeDriver{DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{})}
	if err := verifyOCRModel(t.Context(), driver, "somark-model", &modelModule.APIConfig{}); err != nil {
		t.Fatalf("verifyOCRModel: %v", err)
	}
	if driver.verifyCalls != 1 || driver.ocrCalls != 0 {
		t.Fatalf("verification/OCR calls = %d/%d, want 1/0", driver.verifyCalls, driver.ocrCalls)
	}
}

// A healthy self-hosted PaddleX service answers the verification probe with
// a successful result that holds no recognized text; verification must pass.
func TestVerifyOCRModelAcceptsPaddleOCRLocalWithoutRecognizedText(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")
	mux := http.NewServeMux()
	mux.HandleFunc("POST /layout-parsing", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"logId":"a1","errorCode":0,"errorMsg":"Success","result":{"layoutParsingResults":[{"prunedResult":{"width":32,"height":32,"parsing_res_list":[]},"markdown":{"text":"","images":{}}}],"dataInfo":{"type":"image","width":32,"height":32}}}`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	driver := modelModule.NewPaddleOCRLocalModel(nil, modelModule.URLSuffix{OCR: "layout-parsing"})
	baseURL := server.URL
	if err := verifyOCRModel(t.Context(), driver, "PP-StructureV3", &modelModule.APIConfig{BaseURL: &baseURL}); err != nil {
		t.Fatalf("verifyOCRModel rejected a healthy PaddleOCR.local service: %v", err)
	}
}

func TestValidateEmbeddingModel(t *testing.T) {
	maxDimension := 2048
	maxBatchSize := 128

	tests := []struct {
		name               string
		model              *modelModule.Model
		requestedDimension int
		requestedBatchSize int
		wantErr            string
	}{
		{
			name:               "rejects nil model",
			requestedDimension: 1024,
			requestedBatchSize: 16,
			wantErr:            "embedding model is nil",
		},
		{
			name:               "rejects zero dimension",
			model:              &modelModule.Model{},
			requestedDimension: 0,
			requestedBatchSize: 1,
			wantErr:            "input dimension <= 0",
		},
		{
			name:               "rejects negative dimension",
			model:              &modelModule.Model{},
			requestedDimension: -1,
			requestedBatchSize: 1,
			wantErr:            "input dimension <= 0",
		},
		{
			name:               "rejects zero batch size",
			model:              &modelModule.Model{},
			requestedDimension: 1024,
			requestedBatchSize: 0,
			wantErr:            "input batch size <= 0",
		},
		{
			name:               "rejects negative batch size",
			model:              &modelModule.Model{},
			requestedDimension: 1024,
			requestedBatchSize: -1,
			wantErr:            "input batch size <= 0",
		},
		{
			name:               "rejects missing max dimension",
			model:              &modelModule.Model{MaxBatchSize: &maxBatchSize},
			requestedDimension: 1024,
			requestedBatchSize: 1,
			wantErr:            "max dimension is nil",
		},
		{
			name:               "rejects missing max batch size",
			model:              &modelModule.Model{MaxDimension: &maxDimension},
			requestedDimension: 1024,
			requestedBatchSize: 1,
			wantErr:            "max batch size is nil",
		},
		{
			name:               "allows dimension listed in explicit options",
			model:              &modelModule.Model{Name: "embedding-3", MaxDimension: &maxDimension, MaxBatchSize: &maxBatchSize, Dimensions: []int{256, 512, 1024, 2048}},
			requestedDimension: 1024,
			requestedBatchSize: 128,
		},
		{
			name:               "rejects dimension not listed in explicit options",
			model:              &modelModule.Model{Name: "embedding-3", MaxDimension: &maxDimension, MaxBatchSize: &maxBatchSize, Dimensions: []int{256, 512, 1024, 2048}},
			requestedDimension: 1536,
			requestedBatchSize: 128,
			wantErr:            "supported dimensions",
		},
		{
			name:               "allows custom dimension within max dimension",
			model:              &modelModule.Model{Name: "flex-embedding", MaxDimension: &maxDimension, MaxBatchSize: &maxBatchSize},
			requestedDimension: 1536,
			requestedBatchSize: 1,
		},
		{
			name:               "rejects custom dimension above max dimension",
			model:              &modelModule.Model{Name: "flex-embedding", MaxDimension: &maxDimension, MaxBatchSize: &maxBatchSize},
			requestedDimension: 4096,
			requestedBatchSize: 1,
			wantErr:            "max dimension",
		},
		{
			name:               "allows batch at model limit",
			model:              &modelModule.Model{Name: "embedding-3", MaxDimension: &maxDimension, MaxBatchSize: &maxBatchSize},
			requestedDimension: 1024,
			requestedBatchSize: 128,
		},
		{
			name:               "rejects batch above model limit",
			model:              &modelModule.Model{Name: "embedding-3", MaxDimension: &maxDimension, MaxBatchSize: &maxBatchSize},
			requestedDimension: 1024,
			requestedBatchSize: 129,
			wantErr:            "max batch size",
		},
		{
			name:               "rejects batch when model limit is unspecified",
			model:              &modelModule.Model{Name: "custom-embedding", MaxDimension: &maxDimension},
			requestedDimension: 1024,
			requestedBatchSize: 10000,
			wantErr:            "max batch size is nil",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateEmbeddingModel(tt.model, tt.requestedDimension, tt.requestedBatchSize)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("validateEmbeddingModel() error = %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("validateEmbeddingModel() expected error containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("validateEmbeddingModel() error = %v, want substring %q", err, tt.wantErr)
			}
		})
	}
}

func TestVerifyProviderModelValidatesRemoteEmbeddingMetadata(t *testing.T) {
	maxDimension := 1024
	maxBatchSize := 0
	driver := &remoteModelProbeDriver{
		DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{}),
		remoteModels: []modelModule.ListModelResponse{{
			Name:         "remote-embedding",
			ModelTypes:   []string{"embedding"},
			MaxDimension: &maxDimension,
			MaxBatchSize: &maxBatchSize,
		}},
	}

	result, err := verifyProviderModel(serviceTestContext(t, "user-1", "tenant-1"), driver, nil, &modelModule.APIConfig{}, nil)
	if err == nil {
		t.Fatal("verifyProviderModel() error = nil, want validation error")
	}
	if result["remote-embedding"] != entity.ModelVerifyFail {
		t.Fatalf("verification result = %#v, want remote model failure", result)
	}
	if driver.embedCalls != 0 {
		t.Fatalf("Embed calls = %d, want 0 after metadata validation failure", driver.embedCalls)
	}
}

// A decision model has no verification except the decision endpoint, so the
// type must be dispatched to Decide; falling through the switch leaves nothing
// passing and the model fails to add even though it works.
// decisionProbeDriver stands in for a driver whose decision endpoint is the only
// thing worth verifying. It records what Decide was asked, because the point of
// the decision case in verifyProviderModel is which call it dispatches to.
type decisionProbeDriver struct {
	*modelModule.DummyModel
	decideCalls  int
	decidedModel string
	decideErr    error
}

func (d *decisionProbeDriver) Decide(_ context.Context, modelName *string, _ *modelModule.DecideRequest, _ *modelModule.APIConfig, _ *common.ModelUsage) (*modelModule.DecideResponse, error) {
	d.decideCalls++
	if modelName != nil {
		d.decidedModel = *modelName
	}
	if d.decideErr != nil {
		return nil, d.decideErr
	}
	return &modelModule.DecideResponse{Answers: map[string]modelModule.DecisionAnswer{decisionProbeQuestionID: {Type: "noul", Noul: new(0.5)}}}, nil
}

func TestVerifyProviderModelVerifiesDecisionModels(t *testing.T) {
	driver := &decisionProbeDriver{DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{})}

	result, err := verifyProviderModel(serviceTestContext(t, "user-1", "tenant-1"), driver,
		[]*modelModule.Model{{Name: "decision-model-preview", ModelTypes: []string{entity.ModelTypeDecision.String()}}},
		&modelModule.APIConfig{}, nil)
	if err != nil {
		t.Fatalf("verifyProviderModel() error = %v", err)
	}
	// Two probes: the noul one that verification requires, and the choice one
	// that reports whether memory triage can run against this endpoint.
	if driver.decideCalls != 2 {
		t.Fatalf("Decide calls = %d, want 2 (noul probe + choice capability probe)", driver.decideCalls)
	}
	if driver.decidedModel != "decision-model-preview" {
		t.Fatalf("Decide model = %q, want decision-model-preview", driver.decidedModel)
	}
	if result["decision-model-preview"] != entity.ModelVerifySuccess {
		t.Fatalf("verification result = %#v, want success", result)
	}
}

// A type falling through the switch collects no error, so the failure must name
// it: joining no errors returns nil, which %w renders as "%!w(<nil>)" — the
// message that hid this very case while decision had no verifier.
func TestVerifyProviderModelNamesUnverifiableTypes(t *testing.T) {
	driver := modelModule.NewDummyModel(nil, modelModule.URLSuffix{})

	_, err := verifyProviderModel(serviceTestContext(t, "user-1", "tenant-1"), driver,
		[]*modelModule.Model{{Name: "hypothetical-model", ModelTypes: []string{"quantum"}}},
		&modelModule.APIConfig{}, nil)
	if err == nil {
		t.Fatal("verifyProviderModel() error = nil, want a failure")
	}
	if strings.Contains(err.Error(), "%!w") {
		t.Fatalf("verifyProviderModel() leaked a formatting error: %v", err)
	}
	if !strings.Contains(err.Error(), "quantum") {
		t.Fatalf("verifyProviderModel() error = %v, want it to name the unverifiable type", err)
	}
}

func serveOvisOCR3Completion(t *testing.T, w http.ResponseWriter, r *http.Request, alias string) {
	t.Helper()
	var req struct {
		Model    string
		Messages []struct{ Content []struct{ Type, Text string } }
		Template map[string]bool `json:"chat_template_kwargs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		t.Error(err)
		return
	}
	thinking, set := req.Template["enable_thinking"]
	if r.Method != http.MethodPost || req.Model != alias || !set || thinking {
		t.Error("expected a POST for the selected alias with thinking disabled")
	}
	if len(req.Messages) != 1 || len(req.Messages[0].Content) != 2 || req.Messages[0].Content[0].Type != "image_url" ||
		!strings.Contains(req.Messages[0].Content[1].Text, "Markdown") {
		t.Error("expected an image followed by the OvisOCR3 Markdown prompt")
	}
	if r.Header.Get("Authorization") != "Bearer test-key" {
		http.Error(w, "denied", http.StatusForbidden)
		return
	}
	fmt.Fprint(w, `{"choices":[{"message":{"content":"test"},"finish_reason":"stop"}]}`)
}

// A successful /models lookup does not imply the selected model can run.
func TestVerifyProviderModelWithOvisOCR3(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")
	const alias = "custom-ocr"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"custom-ocr"}]}`)
		case "/v1/chat/completions":
			serveOvisOCR3Completion(t, w, r, alias)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	driver, err := modelModule.NewModelFactory().CreateModelDriver("OvisOCR3", nil, modelModule.URLSuffix{Chat: "chat/completions", Models: "models"})
	if err != nil {
		t.Fatal(err)
	}
	driver = driver.NewInstance(map[string]string{"default": server.URL + "/v1"})
	key := "read-only"
	cfg := &modelModule.APIConfig{ApiKey: &key}
	models, err := driver.ListModels(t.Context(), cfg)
	if err != nil || len(models) != 1 || models[0].Name != alias || !reflect.DeepEqual(models[0].ModelTypes, []string{"ocr"}) {
		t.Fatalf("discovery returned %+v, err=%v", models, err)
	}
	info := []CheckConnectionModelInfo{{ModelName: alias, ModelTypes: models[0].ModelTypes}}
	if result, err := verifyProviderModel(t.Context(), driver, nil, cfg, info); err == nil || result[alias] != entity.ModelVerifyFail {
		t.Fatalf("forbidden model: result=%v, err=%v", result, err)
	}
	key = "test-key"
	if result, err := verifyProviderModel(t.Context(), driver, nil, cfg, info); err != nil || result[alias] != entity.ModelVerifySuccess {
		t.Fatalf("authorized model: result=%v, err=%v", result, err)
	}
}

func TestOvisOCR3RequiresEnrolledModel(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer server.Close()

	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	ctx := serviceTestContext(t, "owner", "owner")
	provider := &entity.TenantModelProvider{ID: "p", TenantID: "owner", UserID: "owner", ProviderName: "OvisOCR3"}
	instance := &entity.TenantModelInstance{ID: "i", ProviderID: provider.ID, InstanceName: "default", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, server.URL)}
	for _, row := range []any{provider, instance} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	const name = "ATH-MaaS/OvisOCR3"
	const ref = name + "@default@OvisOCR3"
	service := NewModelCallService()
	check := func(ctx context.Context, ref string, allowed bool) {
		t.Helper()
		before := calls.Load()
		result, code, err := service.OCRFile(ctx, ref, minimalPNG(), nil, nil)
		sent := calls.Load() - before
		if allowed {
			if err != nil || code != common.CodeSuccess || result == nil || sent != 1 {
				t.Errorf("enrolled %q: code=%v err=%v requests=%d", ref, code, err, sent)
			}
		} else if !errors.Is(err, errModelConfigUnavailable) || code != common.CodeNotFound || result != nil || sent != 0 {
			t.Errorf("unauthorized %q: code=%v err=%v requests=%d", ref, code, err, sent)
		}
	}
	check(ctx, ref, false)
	check(ctx, name+"@OvisOCR3", false)
	model := &entity.TenantModel{ID: "m", ProviderID: provider.ID, InstanceID: instance.ID, ModelName: name, ModelType: int(entity.ModelTypeOCR), Status: "active"}
	if err := db.Create(model).Error; err != nil {
		t.Fatal(err)
	}
	check(ctx, ref, true)
	check(ctx, name+"@OvisOCR3", true)
	check(ctx, model.ID, true)
	check(serviceTestContext(t, "other", "other"), model.ID, false)
	if err := db.Model(model).Update("status", "inactive").Error; err != nil {
		t.Fatal(err)
	}
	check(ctx, ref, false)
	check(ctx, model.ID, false)
	if err := db.Model(model).Updates(map[string]any{"status": "active", "model_type": int(entity.ModelTypeChat)}).Error; err != nil {
		t.Fatal(err)
	}
	check(ctx, ref, false)
	check(ctx, model.ID, false)
}

func TestVerifyProviderModelWithPaddleOCR(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")

	const model = "PP-OCRv6"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v2/ocr/jobs":
			if got := r.FormValue("model"); got != model {
				t.Errorf("submitted model = %q, want %q", got, model)
			}
			file, header, err := r.FormFile("file")
			if err != nil {
				t.Errorf("read uploaded verification image: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			defer file.Close()
			if header.Filename != "document.png" {
				t.Errorf("uploaded filename = %q, want document.png", header.Filename)
			}
			img, err := png.Decode(file)
			if err != nil {
				t.Errorf("decode verification image: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			bounds := img.Bounds()
			for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
				for x := bounds.Min.X; x < bounds.Max.X; x++ {
					if color.GrayModel.Convert(img.At(x, y)).(color.Gray).Y < 128 {
						_, _ = fmt.Fprint(w, `{"data":{"jobId":"with-text"}}`)
						return
					}
				}
			}
			_, _ = fmt.Fprint(w, `{"data":{"jobId":"blank"}}`)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v2/ocr/jobs/"):
			jobID := strings.TrimPrefix(r.URL.Path, "/api/v2/ocr/jobs/")
			_, _ = fmt.Fprintf(w, `{"data":{"state":"done","resultUrl":{"jsonUrl":"http://%s/result/%s"}}}`, r.Host, jobID)
		case r.Method == http.MethodGet && r.URL.Path == "/result/with-text":
			_, _ = fmt.Fprintln(w, `{"result":{"ocrResults":[{"prunedResult":{"rec_texts":["test"]}}]}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/result/blank":
			_, _ = fmt.Fprintln(w, `{"result":{"ocrResults":[{"prunedResult":{"rec_texts":[]}}]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	apiKey := fmt.Sprintf(`{"paddleocr_api_url":%q,"paddleocr_access_token":"test-token"}`, server.URL+"/api")
	driver := modelModule.NewPaddleOCRModel(nil, modelModule.URLSuffix{OCR: "v2/ocr/jobs"})
	result, err := verifyProviderModel(t.Context(), driver, nil, &modelModule.APIConfig{ApiKey: &apiKey},
		[]CheckConnectionModelInfo{{ModelName: model, ModelTypes: []string{"ocr"}}})
	if err != nil || result[model] != entity.ModelVerifySuccess {
		t.Fatalf("verification result = %v, error = %v, want success", result, err)
	}
}

// Verification builds the request Decide sends, so it needs exercising against
// a real driver. The stand-in used above accepts any request — including one the
// endpoint would refuse — so it cannot catch verification asking for nothing.
func TestVerifyProviderModelAsksSystemOneDecisionEndpoint(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")

	asked := false
	var request struct {
		Model     string            `json:"model"`
		State     map[string]string `json:"state"`
		Questions map[string]struct {
			Type         string `json:"type"`
			Instructions string `json:"instructions"`
		} `json:"questions"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = true
		if r.URL.Path != "/v1/systemone" {
			t.Errorf("path=%s, want /v1/systemone", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("undecodable request body: %v", err)
		}
		_, _ = w.Write([]byte(`{"answers":{"verification":{"type":"noul","noul":0.5}}}`))
	}))
	defer srv.Close()

	apiKey := "sk-test"
	result, err := verifyProviderModel(serviceTestContext(t, "user-1", "tenant-1"),
		modelModule.NewSystemOneModel(map[string]string{"default": srv.URL + "/v1"},
			modelModule.URLSuffix{Decision: "systemone", Models: "models"}),
		[]*modelModule.Model{{Name: "decision-model-preview", ModelTypes: []string{entity.ModelTypeDecision.String()}}},
		&modelModule.APIConfig{ApiKey: &apiKey}, nil)
	if err != nil {
		t.Fatalf("verifyProviderModel() error = %v", err)
	}
	if !asked {
		t.Fatal("verification never reached the decision endpoint")
	}
	if result["decision-model-preview"] != entity.ModelVerifySuccess {
		t.Fatalf("verification result = %#v, want success", result)
	}
	question, ok := request.Questions["verification"]
	if !ok {
		t.Fatalf("request questions = %#v, want the verification question", request.Questions)
	}
	if question.Type != "noul" || question.Instructions == "" {
		t.Errorf("verification question = %+v, want a noul question with instructions", question)
	}
}

func TestVerifyProviderModelReportsFailingDecisionModels(t *testing.T) {
	driver := &decisionProbeDriver{
		DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{}),
		decideErr:  errors.New("endpoint answered 404"),
	}

	result, err := verifyProviderModel(serviceTestContext(t, "user-1", "tenant-1"), driver,
		[]*modelModule.Model{{Name: "decision-model-preview", ModelTypes: []string{entity.ModelTypeDecision.String()}}},
		&modelModule.APIConfig{}, nil)
	if err == nil {
		t.Fatal("verifyProviderModel() error = nil, want the endpoint failure")
	}
	if !strings.Contains(err.Error(), "endpoint answered 404") {
		t.Fatalf("verifyProviderModel() error = %v, want the endpoint failure", err)
	}
	if result["decision-model-preview"] != entity.ModelVerifyFail {
		t.Fatalf("verification result = %#v, want fail", result)
	}
}

func TestModelInfoWithTenantExtraAppliesEmbeddingConstraints(t *testing.T) {
	factoryMaxDimension := 2048
	factoryBatchSize := 128
	factoryContextLength := 8192
	factoryMaxOutput := 2048
	modelInfo := &modelModule.Model{
		Name:          "embedding-3",
		ContextLength: &factoryContextLength,
		MaxOutput:     &factoryMaxOutput,
		MaxDimension:  &factoryMaxDimension,
		MaxBatchSize:  &factoryBatchSize,
		Dimensions:    []int{1024, 2048},
		ModelTypes:    []string{"embedding"},
		ModelTypeMap:  map[string]bool{"embedding": true},
	}
	modelEntity := &entity.TenantModel{
		Extra: `{"max_tokens":4096,"max_dimension":768,"max_batch_size":16,"dimensions":[384,768],"model_types":["embedding"]}`,
	}

	merged, err := modelInfoWithTenantExtra(modelInfo, modelEntity)
	if err != nil {
		t.Fatalf("modelInfoWithTenantExtra() error = %v", err)
	}
	if merged == modelInfo {
		t.Fatalf("modelInfoWithTenantExtra() returned original model pointer")
	}
	if merged.MaxDimension == nil || *merged.MaxDimension != 768 {
		t.Fatalf("MaxDimension = %v, want 768", merged.MaxDimension)
	}
	if merged.MaxBatchSize == nil || *merged.MaxBatchSize != 16 {
		t.Fatalf("MaxBatchSize = %v, want 16", merged.MaxBatchSize)
	}
	if merged.ContextLength == nil || *merged.ContextLength != 4096 {
		t.Fatalf("ContextLength = %v, want legacy max_tokens value 4096", merged.ContextLength)
	}
	if merged.MaxOutput == nil || *merged.MaxOutput != factoryMaxOutput {
		t.Fatalf("MaxOutput = %v, want unchanged output cap %d", merged.MaxOutput, factoryMaxOutput)
	}
	if len(merged.Dimensions) != 2 || merged.Dimensions[0] != 384 || merged.Dimensions[1] != 768 {
		t.Fatalf("Dimensions = %v, want [384 768]", merged.Dimensions)
	}
	if validationErr := validateEmbeddingModel(merged, 1024, 16); validationErr == nil || !strings.Contains(validationErr.Error(), "supported dimensions") {
		t.Fatalf("validateEmbeddingModel() error = %v, want supported dimensions error", validationErr)
	}
	if validationErr := validateEmbeddingModel(merged, 768, 16); validationErr != nil {
		t.Fatalf("validateEmbeddingModel() error = %v", validationErr)
	}
	if validationErr := validateEmbeddingModel(merged, 768, 17); validationErr == nil || !strings.Contains(validationErr.Error(), "max batch size") {
		t.Fatalf("validateEmbeddingModel() error = %v, want max batch size error", validationErr)
	}
	if modelInfo.MaxDimension == nil || *modelInfo.MaxDimension != factoryMaxDimension {
		t.Fatalf("factory MaxDimension was mutated: %v", modelInfo.MaxDimension)
	}
	if modelInfo.MaxBatchSize == nil || *modelInfo.MaxBatchSize != factoryBatchSize {
		t.Fatalf("factory MaxBatchSize was mutated: %v", modelInfo.MaxBatchSize)
	}
	if len(modelInfo.Dimensions) != 2 || modelInfo.Dimensions[0] != 1024 || modelInfo.Dimensions[1] != 2048 {
		t.Fatalf("factory Dimensions were mutated: %v", modelInfo.Dimensions)
	}
}

func setupModelProviderServiceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger(), TranslateError: true})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&entity.User{},
		&entity.UserTenant{},
		&entity.TenantModelProvider{},
		&entity.TenantModelInstance{},
		&entity.TenantModel{},
	); err != nil {
		t.Fatalf("failed to migrate model service tables: %v", err)
	}
	return db
}

func useModelProviderServiceTestDB(t *testing.T, db *gorm.DB) {
	t.Helper()
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })
}

func seedModelProviderServiceScope(t *testing.T, db *gorm.DB) {
	t.Helper()
	activeStatus := "1"
	rows := []interface{}{
		&entity.UserTenant{ID: "user-tenant-1", UserID: "user-1", TenantID: "user-1", Role: "owner", InvitedBy: "user-1", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-1", UserID: "user-1", TenantID: "user-1", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-1", ProviderID: "provider-1", InstanceName: "default", APIKey: "sk-test", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-1", ProviderID: "provider-1", InstanceID: "instance-1", ModelName: "gpt-test", ModelType: int(entity.ModelTypeChat), Status: "active"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}
}

func TestBedrockAPIKeyInstancePersistsDiscoveredModelsWithoutRuntimeVerification(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	activeStatus := "1"
	for _, row := range []interface{}{
		&entity.UserTenant{ID: "user-tenant-bedrock", UserID: "user-1", TenantID: "tenant-bedrock", Role: "owner", InvitedBy: "user-1", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-bedrock", UserID: "user-1", TenantID: "tenant-bedrock", ProviderName: "Bedrock"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}

	provider := dao.GetModelProviderManager().FindProvider("Bedrock")
	if provider == nil {
		t.Fatal("Bedrock provider is not configured")
	}
	probe := &remoteModelProbeDriver{
		DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{}),
		checkErr:   errors.New("runtime verification must not run"),
	}
	originalDriver := provider.ModelDriver
	provider.ModelDriver = probe
	t.Cleanup(func() { provider.ModelDriver = originalDriver })

	apiKey := `{"auth_mode":"bedrock_api_key","bedrock_api_key":"test-key","bedrock_region":"us-east-1"}`
	code, err := NewModelProviderService().CreateProviderInstance(
		serviceTestContext(t, "user-1", "tenant-bedrock"),
		"Bedrock",
		"api-key-instance",
		apiKey,
		"",
		"default",
		[]CreateInstanceModelInfo{{
			ModelName:  "amazon.nova-lite-v1:0",
			ModelTypes: []string{"chat", "vision"},
			MaxTokens:  8192,
		}},
	)
	if err != nil {
		t.Fatalf("CreateProviderInstance() error = %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want %v", code, common.CodeSuccess)
	}
	if probe.checkCalls != 0 {
		t.Fatalf("CheckConnection calls = %d, want 0", probe.checkCalls)
	}

	var models []*entity.TenantModel
	if err = db.Find(&models).Error; err != nil {
		t.Fatalf("list models: %v", err)
	}
	if len(models) != 1 || models[0].ModelName != "amazon.nova-lite-v1:0" {
		t.Fatalf("models = %#v, want persisted Bedrock model", models)
	}
	code, err = NewModelProviderService().AlterProviderInstance(
		serviceTestContext(t, "user-1", "tenant-bedrock"),
		"Bedrock",
		"api-key-instance",
		"api-key-instance",
		json.RawMessage(apiKey),
		false,
		"",
		"default",
		[]CreateInstanceModelInfo{{
			ModelName:  "amazon.nova-lite-v1:0",
			ModelTypes: []string{"chat", "vision"},
			MaxTokens:  8192,
		}},
	)
	if err != nil {
		t.Fatalf("AlterProviderInstance() error = %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("alter code = %v, want %v", code, common.CodeSuccess)
	}
	if probe.checkCalls != 0 {
		t.Fatalf("CheckConnection calls after alter = %d, want 0", probe.checkCalls)
	}

}

func TestCreateProviderInstanceRollsBackInstanceWhenModelCreationFails(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)

	// Reject compensating DELETEs: failure must roll back the transaction,
	// including the first model, without issuing any cleanup statements.
	if err := db.Exec(`CREATE TRIGGER reject_instance_cleanup BEFORE DELETE ON tenant_model_instance
		BEGIN SELECT RAISE(ABORT, 'instance cleanup is forbidden'); END`).Error; err != nil {
		t.Fatal(err)
	}
	// The second entry duplicates the first, after its INSERT has succeeded.
	duplicated := CreateInstanceModelInfo{ModelName: "gpt-duplicate", ModelTypes: []string{"chat"}, MaxTokens: 8192}
	code, err := NewModelProviderService().CreateProviderInstance(
		serviceTestContext(t, "user-1", "user-1"),
		"OpenAI",
		"broken-instance",
		"sk-rollback",
		"",
		"default",
		[]CreateInstanceModelInfo{duplicated, duplicated},
	)
	if code != common.CodeServerError || err == nil {
		t.Fatalf("CreateProviderInstance() = (%v, %v), want server error", code, err)
	}

	var instanceCount int64
	if err := db.Model(&entity.TenantModelInstance{}).Where("instance_name = ?", "broken-instance").Count(&instanceCount).Error; err != nil {
		t.Fatalf("count instances: %v", err)
	}
	if instanceCount != 0 {
		t.Fatalf("instances = %d, want 0 after rollback", instanceCount)
	}

	var modelCount int64
	if err := db.Model(&entity.TenantModel{}).Where("model_name = ?", "gpt-duplicate").Count(&modelCount).Error; err != nil {
		t.Fatalf("count models: %v", err)
	}
	if modelCount != 0 {
		t.Fatalf("models = %d, want 0 after rollback", modelCount)
	}
	code, err = NewModelProviderService().CreateProviderInstance(
		serviceTestContext(t, "user-1", "user-1"), "OpenAI", "broken-instance", "sk-rollback", "", "default",
		[]CreateInstanceModelInfo{duplicated, {ModelName: "gpt-second", ModelTypes: []string{"chat"}}},
	)
	if code != common.CodeSuccess || err != nil {
		t.Fatalf("retry CreateProviderInstance() = (%v, %v)", code, err)
	}
	var instance entity.TenantModelInstance
	if err := db.Where("instance_name = ?", "broken-instance").Take(&instance).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&entity.TenantModel{}).Where("instance_id = ?", instance.ID).Count(&modelCount).Error; err != nil {
		t.Fatal(err)
	}
	if modelCount != 2 {
		t.Fatalf("retry models = %d, want 2", modelCount)
	}

}

func TestModelProviderServiceAlterModelStatusByID(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)

	ctx := serviceTestContext(t, "user-1", "user-1")
	code, err := NewModelProviderService().AlterModel(ctx, "OpenAI", "default", "", "model-1", map[string]interface{}{"status": "inactive"})
	if err != nil {
		t.Fatalf("AlterModel() error = %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want %v", code, common.CodeSuccess)
	}

	var got entity.TenantModel
	if err := db.Where("id = ?", "model-1").First(&got).Error; err != nil {
		t.Fatalf("failed to reload tenant model: %v", err)
	}
	if got.Status != "inactive" {
		t.Fatalf("status = %q, want inactive", got.Status)
	}
}

func TestListProvidersOfTenantExcludesOtherTenants(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	activeStatus := "1"
	rows := []interface{}{
		&entity.UserTenant{ID: "user-tenant-owner-2", UserID: "owner-2", TenantID: "tenant-2", Role: string(permission.RoleOwner), InvitedBy: "owner-2", Status: &activeStatus},
		&entity.UserTenant{ID: "user-tenant-member-2", UserID: "user-1", TenantID: "tenant-2", Role: string(permission.RoleNormal), InvitedBy: "owner-2", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-2", UserID: "owner-2", TenantID: "tenant-2", ProviderName: "Anthropic"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}

	providers, code, err := NewModelProviderService().ListProvidersOfTenant(serviceTestContext(t, "user-1", "user-1"))
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ListProvidersOfTenant() = (%v, %v), want success", code, err)
	}
	if len(providers) != 1 || providers[0]["name"] != "OpenAI" {
		t.Fatalf("ListProvidersOfTenant() = %v, want only user-1's own-tenant OpenAI provider", providers)
	}
}

func TestListProviderInstancesUsesOwnedTenantProvider(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	activeStatus := "1"
	rows := []interface{}{
		&entity.UserTenant{ID: "user-tenant-owner-2", UserID: "owner-2", TenantID: "tenant-2", Role: string(permission.RoleOwner), InvitedBy: "owner-2", Status: &activeStatus},
		&entity.UserTenant{ID: "user-tenant-member-2", UserID: "user-1", TenantID: "tenant-2", Role: string(permission.RoleNormal), InvitedBy: "owner-2", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-2", UserID: "owner-2", TenantID: "tenant-2", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-2", ProviderID: "provider-2", InstanceName: "other-default", APIKey: "sk-other", Status: "active", Extra: "{}"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}

	service := NewModelProviderService()
	instances, code, err := service.ListProviderInstances(serviceTestContext(t, "user-1", "user-1"), "OpenAI")
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ListProviderInstances() = (%v, %v), want success", code, err)
	}
	if len(instances) != 1 || instances[0]["id"] != "instance-1" {
		t.Fatalf("ListProviderInstances() = %v, want only the instance from user-1's own tenant", instances)
	}

	if instances, code, err = service.ListProviderInstances(serviceTestContext(t, "user-1", "user-1"), "provider-2"); err == nil || len(instances) != 0 {
		t.Fatalf("ListProviderInstances() for another tenant's provider = (%v, %v, %v), want it hidden", instances, code, err)
	}
}

func TestProviderModelListingUsesOwnedTenant(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	activeStatus := "1"
	rows := []interface{}{
		&entity.UserTenant{ID: "user-tenant-owner-2", UserID: "owner-2", TenantID: "tenant-2", Role: string(permission.RoleOwner), InvitedBy: "owner-2", Status: &activeStatus},
		&entity.UserTenant{ID: "user-tenant-member-2", UserID: "user-1", TenantID: "tenant-2", Role: string(permission.RoleNormal), InvitedBy: "owner-2", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-2", UserID: "owner-2", TenantID: "tenant-2", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-2", ProviderID: "provider-2", InstanceName: "default", APIKey: "sk-other", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-2", ProviderID: "provider-2", InstanceID: "instance-2", ModelName: "foreign-model", ModelType: int(entity.ModelTypeChat), Status: "active"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}

	service := NewModelProviderService()
	models, err := service.ListInstanceModels(serviceTestContext(t, "user-1", "user-1"), "OpenAI", "default")
	if err != nil {
		t.Fatalf("ListInstanceModels() error = %v, want success", err)
	}
	if len(models) != 1 || models[0]["name"] != "gpt-test" {
		t.Fatalf("ListInstanceModels() = %v, want only user-1's own-tenant model", models)
	}

	if _, err = service.ListInstanceModels(serviceTestContext(t, "user-1", "user-1"), "provider-2", "default"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("ListInstanceModels() for another tenant's provider error = %v, want record not found", err)
	}
	if _, err = service.ResolveSavedProviderModelConfig(serviceTestContext(t, "user-1", "user-1"), "provider-2", "default", SavedProviderModelOptions{}); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("ResolveSavedProviderModelConfig() for another tenant's provider error = %v, want record not found", err)
	}
}

func TestShowProviderInstanceUsesOwnedTenantProvider(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	activeStatus := "1"
	rows := []interface{}{
		&entity.UserTenant{ID: "user-tenant-owner-2", UserID: "owner-2", TenantID: "tenant-2", Role: string(permission.RoleOwner), InvitedBy: "owner-2", Status: &activeStatus},
		&entity.UserTenant{ID: "user-tenant-member-2", UserID: "user-1", TenantID: "tenant-2", Role: string(permission.RoleNormal), InvitedBy: "owner-2", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-2", UserID: "owner-2", TenantID: "tenant-2", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-2", ProviderID: "provider-2", InstanceName: "default", APIKey: "sk-other", Status: "active", Extra: "{}"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}

	service := NewModelProviderService()
	ctx := serviceTestContext(t, "user-1", "user-1")
	instance, code, err := service.ShowProviderInstance(ctx, "OpenAI", "instance-1")
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ShowProviderInstance() = (%v, %v), want success", code, err)
	}
	if instance["id"] != "instance-1" || instance["provider_id"] != "provider-1" {
		t.Fatalf("ShowProviderInstance() = %v, want user-1's own-tenant instance", instance)
	}
	if instance["is_owner"] != true {
		t.Fatalf("ShowProviderInstance() is_owner = %v, want true", instance["is_owner"])
	}
	if _, exists := instance["api_key"]; exists {
		t.Fatalf("ShowProviderInstance() returned the stored API key: %v", instance["api_key"])
	}
	if instance["api_key_configured"] != true {
		t.Fatalf("ShowProviderInstance() api_key_configured = %v, want true", instance["api_key_configured"])
	}
	if status, ok := instance["credential_status"].(map[string]bool); !ok || status["api_key"] != true {
		t.Fatalf("ShowProviderInstance() credential_status = %v, want api_key configured", instance["credential_status"])
	}

	if _, code, err = service.ShowProviderInstance(ctx, "provider-2", "instance-2"); err == nil || code != common.CodeNotFound {
		t.Fatalf("ShowProviderInstance() for another tenant's provider = (%v, %v), want hidden provider", code, err)
	}
}

func TestProviderInstanceCredentialMetadataDoesNotExposeSecrets(t *testing.T) {
	apiKey := `{"api_key":"sk-secret","group_id":"group-1","auth_mode":"bedrock_api_key","aws_role_arn":"arn:aws:iam::123456789012:role/model","bedrock_api_key":"br-secret","bedrock_region":"us-east-1","google_service_account_key":"google-secret","unknown_secret":"hidden"}`
	configured, config, status, _ := providerInstanceCredentialMetadata(apiKey)
	if !configured {
		t.Fatal("providerInstanceCredentialMetadata() configured = false, want true")
	}
	if config["group_id"] != "group-1" || config["auth_mode"] != "bedrock_api_key" || config["bedrock_region"] != "us-east-1" {
		t.Fatalf("safe config = %v, missing expected fields", config)
	}
	for _, secret := range []string{"api_key", "aws_role_arn", "bedrock_api_key", "unknown_secret"} {
		if _, exists := config[secret]; exists {
			t.Fatalf("safe config contains secret field %q: %v", secret, config)
		}
	}
	if status["api_key"] != true || status["aws_role_arn"] != true || status["bedrock_api_key"] != true || status["google_service_account_key"] != true || status["unknown_secret"] != true {
		t.Fatalf("credential status = %v, want configured secret field names", status)
	}
}

func TestMergeProviderAPIKeyPreservesBlankCredentialsAndSupportsClear(t *testing.T) {
	tests := []struct {
		name      string
		existing  string
		submitted string
		clear     bool
		want      map[string]string
	}{
		{
			name:      "blank plain key keeps existing",
			existing:  "sk-existing",
			submitted: `""`,
			want:      map[string]string{"api_key": "sk-existing"},
		},
		{
			name:      "structured update keeps blank secrets and updates metadata",
			existing:  `{"api_key":"sk-existing","group_id":"old-group","bedrock_sk":"aws-secret"}`,
			submitted: `{"api_key":"","group_id":"new-group"}`,
			want:      map[string]string{"api_key": "sk-existing", "group_id": "new-group", "bedrock_sk": "aws-secret"},
		},
		{
			name:      "null removes one credential and keeps the rest",
			existing:  `{"api_key":"sk-existing","bedrock_api_key":"br-secret","bedrock_region":"us-east-1"}`,
			submitted: `{"bedrock_api_key":null}`,
			want:      map[string]string{"api_key": "sk-existing", "bedrock_region": "us-east-1"},
		},
		{
			name:      "clear removes old secret fields before applying new config",
			existing:  `{"api_key":"sk-existing","bedrock_sk":"aws-secret"}`,
			submitted: `{"auth_mode":"iam_role","aws_role_arn":"arn:aws:iam::1:role/model"}`,
			clear:     true,
			want:      map[string]string{"auth_mode": "iam_role", "aws_role_arn": "arn:aws:iam::1:role/model"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := mergeProviderAPIKey(tt.existing, json.RawMessage(tt.submitted), tt.clear)
			if err != nil {
				t.Fatalf("mergeProviderAPIKey() error = %v", err)
			}
			var gotMap map[string]string
			if err = json.Unmarshal([]byte(got), &gotMap); err != nil {
				gotMap = map[string]string{"api_key": got}
			}
			if !reflect.DeepEqual(gotMap, tt.want) {
				t.Fatalf("mergeProviderAPIKey() = %v, want %v", gotMap, tt.want)
			}
		})
	}
}

func TestResolveSavedProviderModelConfigUsesStoredEndpointForOwner(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	activeStatus := string(entity.TenantMembershipStatusJoined)
	if err := db.Model(&entity.TenantModelProvider{}).Where("id = ?", "provider-1").Update("tenant_id", "tenant-1").Error; err != nil {
		t.Fatalf("move provider into test tenant: %v", err)
	}
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-1").Updates(map[string]interface{}{
		"api_key": "sk-owner-secret",
		"extra":   `{"region":"us-east-1","base_url":"https://stored.example"}`,
	}).Error; err != nil {
		t.Fatalf("update saved instance: %v", err)
	}
	if err := db.Create(&entity.UserTenant{
		ID: "user-tenant-owner", UserID: "user-1", TenantID: "tenant-1", Role: string(permission.RoleOwner), Status: &activeStatus,
	}).Error; err != nil {
		t.Fatalf("seed tenant owner: %v", err)
	}

	svc := NewModelProviderService()
	ownerCtx := serviceTestContext(t, "user-1", "tenant-1")
	config, err := svc.ResolveSavedProviderModelConfig(ownerCtx, "OpenAI", "default", SavedProviderModelOptions{})
	if err != nil {
		t.Fatalf("ResolveSavedProviderModelConfig(stored credentials) error = %v, want success", err)
	}
	if config.APIKey != "sk-owner-secret" || config.BaseURL != "https://stored.example" || config.Region != "us-east-1" {
		t.Fatalf("saved model config = %+v, want stored credentials and endpoint", config)
	}

	ownerURL := "https://owner-override.example"
	ownerRegion := "eu-west-1"
	ownerConfig, err := svc.ResolveSavedProviderModelConfig(ownerCtx, "OpenAI", "default", SavedProviderModelOptions{
		APIKeyConfig: json.RawMessage(`{"group_id":"owner-group"}`),
		BaseURL:      &ownerURL,
		Region:       &ownerRegion,
	})
	if err != nil {
		t.Fatalf("ResolveSavedProviderModelConfig(owner overrides) error = %v, want success", err)
	}
	if ownerConfig.BaseURL != ownerURL || ownerConfig.Region != ownerRegion || ownerConfig.APIKey != `{"api_key":"sk-owner-secret","group_id":"owner-group"}` {
		t.Fatalf("owner override config = %+v; want stored key, owner config and endpoint overrides", ownerConfig)
	}
}

func TestCheckConnectionDeniesBeforeCallingProvider(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	activeStatus := "1"
	if err := db.Create(&entity.UserTenant{
		ID:        "user-tenant-member",
		UserID:    "member-1",
		TenantID:  "tenant-1",
		Role:      string(permission.RoleNormal),
		InvitedBy: "user-1",
		Status:    &activeStatus,
	}).Error; err != nil {
		t.Fatalf("seed tenant member: %v", err)
	}

	provider := dao.GetModelProviderManager().FindProvider("OpenAI")
	if provider == nil {
		t.Fatal("OpenAI provider is not configured")
	}
	probe := &remoteModelProbeDriver{DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{})}
	originalDriver := provider.ModelDriver
	provider.ModelDriver = probe
	t.Cleanup(func() { provider.ModelDriver = originalDriver })

	code, err := NewModelProviderService().CheckConnection(serviceTestContext(t, "member-1", "tenant-1", "user-1"), "OpenAI", CheckConnectionRequest{
		APIKey:     json.RawMessage(`"sk-test"`),
		Region:     "default",
		InstanceID: "instance-1",
	})
	if err == nil || code != common.CodeNotFound {
		t.Fatalf("CheckConnection() = (%v, %v), want hidden update denial", code, err)
	}
	if probe.checkCalls != 0 {
		t.Fatalf("provider was contacted %d times before authorization", probe.checkCalls)
	}
}

func TestCheckConnectionUsesStoredCredentialsAndAllowsOwnerOverrides(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	if err := db.Model(&entity.TenantModelProvider{}).Where("id = ?", "provider-1").Update("tenant_id", "tenant-1").Error; err != nil {
		t.Fatalf("move provider into test tenant: %v", err)
	}
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-1").Updates(map[string]interface{}{
		"api_key": "sk-stored-secret",
		"extra":   `{"region":"us-east-1","base_url":"https://stored.example"}`,
	}).Error; err != nil {
		t.Fatalf("update saved instance: %v", err)
	}

	provider := dao.GetModelProviderManager().FindProvider("OpenAI")
	if provider == nil {
		t.Fatal("OpenAI provider is not configured")
	}
	probe := &remoteModelProbeDriver{DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{})}
	originalDriver := provider.ModelDriver
	provider.ModelDriver = probe
	t.Cleanup(func() { provider.ModelDriver = originalDriver })

	service := NewModelProviderService()
	ctx := serviceTestContext(t, "user-1", "tenant-1", "user-1")
	modelInfo := []CheckConnectionModelInfo{{ModelName: "gpt-test", ModelTypes: []string{"doc_parse"}}}
	code, err := service.CheckConnection(ctx, "OpenAI", CheckConnectionRequest{
		UseSavedCredentials: true,
		InstanceID:          "instance-1",
		ModelInfo:           modelInfo,
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CheckConnection(saved) = (%v, %v), want success", code, err)
	}
	if probe.checkConfig == nil || probe.checkConfig.ApiKey == nil || *probe.checkConfig.ApiKey != "sk-stored-secret" {
		t.Fatalf("saved API key = %+v, want stored credential", probe.checkConfig)
	}
	if probe.checkConfig.BaseURL == nil || *probe.checkConfig.BaseURL != "https://stored.example" || probe.checkConfig.Region == nil || *probe.checkConfig.Region != "us-east-1" {
		t.Fatalf("saved endpoint config = %+v, want persisted endpoint settings", probe.checkConfig)
	}

	code, err = service.CheckConnection(ctx, "OpenAI", CheckConnectionRequest{
		BaseURL:    "https://attacker.example",
		InstanceID: "instance-1",
		ModelInfo:  modelInfo,
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CheckConnection(custom endpoint) = (%v, %v), want provider probe success", code, err)
	}
	if probe.checkConfig == nil || probe.checkConfig.ApiKey == nil || *probe.checkConfig.ApiKey != "" {
		t.Fatalf("custom endpoint received saved credential: %+v", probe.checkConfig)
	}
	if probe.checkConfig.BaseURL == nil || *probe.checkConfig.BaseURL != "https://attacker.example" {
		t.Fatalf("custom endpoint = %+v, want caller-supplied URL", probe.checkConfig)
	}

	code, err = service.CheckConnection(ctx, "OpenAI", CheckConnectionRequest{
		UseSavedCredentials: true,
		BaseURL:             "https://owner-override.example",
		Region:              "eu-west-1",
		APIKeyConfig:        json.RawMessage(`{"group_id":"owner-group"}`),
		InstanceID:          "instance-1",
		ModelInfo:           modelInfo,
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("CheckConnection(owner saved credential overrides) = (%v, %v), want success", code, err)
	}
	if probe.checkConfig == nil || probe.checkConfig.ApiKey == nil || *probe.checkConfig.ApiKey != `{"api_key":"sk-stored-secret","group_id":"owner-group"}` {
		t.Fatalf("owner-saved API key config = %+v, want stored key plus config override", probe.checkConfig)
	}
	if probe.checkConfig.BaseURL == nil || *probe.checkConfig.BaseURL != "https://owner-override.example" || probe.checkConfig.Region == nil || *probe.checkConfig.Region != "eu-west-1" {
		t.Fatalf("owner-saved endpoint override = %+v, want supplied URL and region", probe.checkConfig)
	}
}

func TestModelFactoryResolveModelConfigByID(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)

	ctx := serviceTestContext(t, "user-1", "user-1")
	target, err := NewModelFactory().resolveConfig(permission.WithTenantID(ctx, "user-1"), entity.ModelTypeChat, "model-1")
	if err != nil {
		t.Fatalf("resolveConfig() error = %v", err)
	}
	if target == nil || target.Driver == nil {
		t.Fatal("resolveConfig() returned nil target or driver")
	}
	if target.ModelName != "gpt-test" {
		t.Fatalf("modelName = %q, want %q", target.ModelName, "gpt-test")
	}
	if target.APIConfig == nil || target.APIConfig.ApiKey == nil || *target.APIConfig.ApiKey != "sk-test" {
		t.Fatalf("apiConfig.ApiKey = %v, want %q", target.APIConfig.ApiKey, "sk-test")
	}
}

func TestModelProviderServiceMissingProviderAndInstancePreserveLookupError(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	if err := db.Create(&entity.TenantModelProvider{
		ID:           "provider-1",
		UserID:       "user-1",
		TenantID:     "tenant-1",
		ProviderName: "OpenAI",
	}).Error; err != nil {
		t.Fatalf("create provider: %v", err)
	}

	for _, modelRef := range []string{
		"unknown@ZHIPU-AI",
		"unknown@default@OpenAI",
	} {
		t.Run(modelRef, func(t *testing.T) {
			_, err := NewModelFactory().resolveConfig(
				permission.WithTenantID(serviceTestContext(t, "user-1", "tenant-1"), "tenant-1"), entity.ModelTypeEmbedding, modelRef,
			)
			if !errors.Is(err, errModelConfigUnavailable) || !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatalf("resolveConfig() error = %v, want unavailable record-not-found error", err)
			}
			if !strings.Contains(err.Error(), "lookup failed: record not found") {
				t.Fatalf("resolveConfig() error = %q, want lookup failure contract", err)
			}
		})
	}
}

// TestModelProviderServiceDecodesCompatibleInstanceExtra verifies both model
// resolution paths accept empty configuration and unrelated typed fields.
func TestModelProviderServiceDecodesCompatibleInstanceExtra(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)

	solver := NewModelFactory()
	resolvers := []struct {
		name    string
		resolve func() (*modelTarget, error)
	}{
		{
			name: "model ID",
			resolve: func() (*modelTarget, error) {
				return solver.resolveConfig(permission.WithTenantID(serviceTestContext(t, "user-1", "user-1"), "user-1"), entity.ModelTypeChat, "model-1")
			},
		},
		{
			name: "provider instance",
			resolve: func() (*modelTarget, error) {
				return solver.resolveConfig(permission.WithTenantID(serviceTestContext(t, "user-1", "user-1"), "user-1"), entity.ModelTypeChat, "gpt-test@default@OpenAI")
			},
		},
	}
	configs := []struct {
		name        string
		raw         string
		wantRegion  string
		wantBaseURL string
	}{
		{name: "empty", raw: ""},
		{
			name:        "unrelated typed fields",
			raw:         `{"region":"us-east-1","base_url":"https://models.example.com","enabled":true,"retries":3,"options":{"mode":"custom"}}`,
			wantRegion:  "us-east-1",
			wantBaseURL: "https://models.example.com",
		},
	}
	for _, config := range configs {
		t.Run(config.name, func(t *testing.T) {
			if err := db.Model(&entity.TenantModelInstance{}).
				Where("id = ?", "instance-1").
				Update("extra", config.raw).Error; err != nil {
				t.Fatalf("update instance extra: %v", err)
			}

			for _, resolver := range resolvers {
				t.Run(resolver.name, func(t *testing.T) {
					target, err := resolver.resolve()
					if err != nil {
						t.Fatalf("resolve model config: %v", err)
					}
					driver := target.Driver
					apiConfig := target.APIConfig
					if driver == nil || apiConfig == nil || apiConfig.Region == nil || *apiConfig.Region != config.wantRegion || apiConfig.BaseURL == nil || *apiConfig.BaseURL != config.wantBaseURL {
						t.Fatalf("resolved driver/config = %v/%+v, want region %q and base URL %q", driver, apiConfig, config.wantRegion, config.wantBaseURL)
					}
				})
			}
		})
	}
}

func TestModelInfoSeparatesContextLengthAndMaxOutput(t *testing.T) {
	legacyMaxTokens := 4096
	maxOutput := 1024
	modelInfo := &modelModule.Model{MaxTokens: &legacyMaxTokens, MaxOutput: &maxOutput}
	for _, modelType := range []entity.ModelType{entity.ModelTypeChat, entity.ModelTypeEmbedding, entity.ModelTypeRerank} {
		if got := contextLengthFromModelInfo(modelInfo); got != legacyMaxTokens {
			t.Errorf("context length for %s = %d, want legacy max_tokens %d", modelType, got, legacyMaxTokens)
		}
	}
	if got := maxOutputFromModelInfo(modelInfo); got != maxOutput {
		t.Fatalf("max output = %d, want %d", got, maxOutput)
	}
}

func TestModelProviderServiceAlterModelRejectsInvalidStatus(t *testing.T) {
	ctx := serviceTestContext(t, "user-1", "tenant-1")
	code, err := NewModelProviderService().AlterModel(ctx, "OpenAI", "default", "", "model-1", map[string]interface{}{"status": "disabled"})
	if err == nil {
		t.Fatalf("AlterModel() error = nil, want invalid status error")
	}
	if code != common.CodeBadRequest {
		t.Fatalf("code = %v, want %v", code, common.CodeBadRequest)
	}
	if !strings.Contains(err.Error(), "status must be") {
		t.Fatalf("error = %v, want status validation message", err)
	}
}

func TestModelProviderServiceAlterModelRejectsMissingModelSelector(t *testing.T) {
	ctx := serviceTestContext(t, "user-1", "tenant-1")
	code, err := NewModelProviderService().AlterModel(ctx, "OpenAI", "default", "", "", map[string]interface{}{"status": "active"})
	if err == nil {
		t.Fatalf("AlterModel() error = nil, want missing model selector error")
	}
	if code != common.CodeBadRequest {
		t.Fatalf("code = %v, want %v", code, common.CodeBadRequest)
	}
	if !strings.Contains(err.Error(), "model name or model ID is required") {
		t.Fatalf("error = %v, want missing model selector message", err)
	}
}

func TestModelProviderServiceAlterModelRejectsWrongScopedModelID(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	if err := db.Create(&entity.TenantModelInstance{ID: "instance-2", ProviderID: "provider-1", InstanceName: "other", APIKey: "sk-test", Status: "active", Extra: "{}"}).Error; err != nil {
		t.Fatalf("failed to seed second instance: %v", err)
	}

	ctx := serviceTestContext(t, "user-1", "user-1")
	code, err := NewModelProviderService().AlterModel(ctx, "OpenAI", "other", "", "model-1", map[string]interface{}{"status": "inactive"})
	if err == nil {
		t.Fatalf("AlterModel() error = nil, want not found error")
	}
	if code != common.CodeNotFound {
		t.Fatalf("code = %v, want %v", code, common.CodeNotFound)
	}
}

func TestParseModelName(t *testing.T) {
	tests := []struct {
		name         string
		composite    string
		wantModel    string
		wantInstance string
		wantProvider string
		wantErr      bool
	}{
		{
			name:         "three parts: model@instance@provider",
			composite:    "text-embedding-3-small@primary@OpenAI",
			wantModel:    "text-embedding-3-small",
			wantInstance: "primary",
			wantProvider: "OpenAI",
		},
		{
			name:         "two parts: model@provider defaults instance",
			composite:    "BAAI/bge-m3@Builtin",
			wantModel:    "BAAI/bge-m3",
			wantInstance: "default",
			wantProvider: "Builtin",
		},
		{
			name:      "single part bare name returns error",
			composite: "BAAI/bge-m3",
			wantErr:   true,
		},
		{
			name:         "embedded @ in modelName preserved (four parts)",
			composite:    "text-embedding-nomic-embed-text-v1.5@q8_0@default@LM-Studio",
			wantModel:    "text-embedding-nomic-embed-text-v1.5@q8_0",
			wantInstance: "default",
			wantProvider: "LM-Studio",
		},
		{
			name:         "multiple embedded @ in modelName preserved (five parts)",
			composite:    "org/repo@tag@1.0@default@Ollama",
			wantModel:    "org/repo@tag@1.0",
			wantInstance: "default",
			wantProvider: "Ollama",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model, instance, provider, err := common.ParseCompositeModelName(tt.composite)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseModelName(%q) error = nil, want error", tt.composite)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseModelName(%q) unexpected error: %v", tt.composite, err)
			}
			if model != tt.wantModel {
				t.Errorf("parseModelName(%q) model = %q, want %q", tt.composite, model, tt.wantModel)
			}
			if instance != tt.wantInstance {
				t.Errorf("parseModelName(%q) instance = %q, want %q", tt.composite, instance, tt.wantInstance)
			}
			if provider != tt.wantProvider {
				t.Errorf("parseModelName(%q) provider = %q, want %q", tt.composite, provider, tt.wantProvider)
			}
		})
	}
}

func TestSplitRightAnchoredModelName(t *testing.T) {
	tests := []struct {
		name         string
		composite    string
		wantModel    string
		wantInstance string
		wantProvider string
	}{
		{
			name:         "three parts: model@instance@provider",
			composite:    "text-embedding-3-small@primary@OpenAI",
			wantModel:    "text-embedding-3-small",
			wantInstance: "primary",
			wantProvider: "OpenAI",
		},
		{
			name:         "two parts: model@provider defaults instance",
			composite:    "BAAI/bge-m3@Builtin",
			wantModel:    "BAAI/bge-m3",
			wantInstance: "default",
			wantProvider: "Builtin",
		},
		{
			name:         "single part bare name returns empty provider and instance",
			composite:    "BAAI/bge-m3",
			wantModel:    "BAAI/bge-m3",
			wantInstance: "",
			wantProvider: "",
		},
		{
			// Regression for the CodeRabbit "Major" comment on PR #16468:
			// a 2-segment key whose '@' is part of the model name (not a
			// provider separator) must stay bare. Without this branch the
			// helper would return ("text-embedding-nomic-embed-text-v1.5",
			// "default", "q8_0"), mis-classifying the quantization tag as a
			// provider and missing the TEI fast path's `modelName == teiModel`
			// match when TEI_MODEL is the full embedded string.
			name:         "two parts bare default with embedded '@' stays bare",
			composite:    "text-embedding-nomic-embed-text-v1.5@q8_0",
			wantModel:    "text-embedding-nomic-embed-text-v1.5@q8_0",
			wantInstance: "",
			wantProvider: "",
		},
		{
			name:         "embedded @ in modelName preserved (four parts)",
			composite:    "text-embedding-nomic-embed-text-v1.5@q8_0@default@LM-Studio",
			wantModel:    "text-embedding-nomic-embed-text-v1.5@q8_0",
			wantInstance: "default",
			wantProvider: "LM-Studio",
		},
		{
			name:         "multiple embedded @ in modelName preserved (five parts)",
			composite:    "org/repo@tag@1.0@default@Ollama",
			wantModel:    "org/repo@tag@1.0",
			wantInstance: "default",
			wantProvider: "Ollama",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model, instance, provider := splitRightAnchoredModelName(tt.composite)
			if model != tt.wantModel {
				t.Errorf("splitRightAnchoredModelName(%q) model = %q, want %q", tt.composite, model, tt.wantModel)
			}
			if instance != tt.wantInstance {
				t.Errorf("splitRightAnchoredModelName(%q) instance = %q, want %q", tt.composite, instance, tt.wantInstance)
			}
			if provider != tt.wantProvider {
				t.Errorf("splitRightAnchoredModelName(%q) provider = %q, want %q", tt.composite, provider, tt.wantProvider)
			}
		})
	}
}

// TestModelFactoryResolveModelConfigReportsToolSupport verifies that the
// resolved target carries tool support and invalid references fail during the
// same resolution.
func TestModelFactoryResolveModelConfigReportsToolSupport(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	activeStatus := "1"
	rows := []interface{}{
		&entity.UserTenant{ID: "ut-1", UserID: "tenant-1", TenantID: "tenant-1", Role: "owner", InvitedBy: "tenant-1", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-own", UserID: "tenant-1", TenantID: "tenant-1", ProviderName: "OpenAI"},
		&entity.TenantModelProvider{ID: "provider-other", UserID: "owner-2", TenantID: "tenant-2", ProviderName: "Anthropic"},
		&entity.TenantModelInstance{ID: "instance-own", ProviderID: "provider-own", InstanceName: "default", APIKey: "sk-test", Status: "active", Extra: "{}"},
		&entity.TenantModelInstance{ID: "instance-other", ProviderID: "provider-other", InstanceName: "default", APIKey: "sk-test", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-active", ProviderID: "provider-own", InstanceID: "instance-own", ModelName: "gpt-test", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"is_tools":true}`},
		&entity.TenantModel{ID: "model-disabled", ProviderID: "provider-own", InstanceID: "instance-own", ModelName: "gpt-test-off", ModelType: int(entity.ModelTypeChat), Status: "inactive", Extra: `{"is_tools":true}`},
		&entity.TenantModel{ID: "model-embedding", ProviderID: "provider-own", InstanceID: "instance-own", ModelName: "text-embedding-test", ModelType: int(entity.ModelTypeEmbedding), Status: "active", Extra: `{"is_tools":true}`},
		&entity.TenantModel{ID: "model-foreign", ProviderID: "provider-other", InstanceID: "instance-other", ModelName: "claude-test", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"is_tools":true}`},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}

	solver := NewModelFactory()
	ctx := serviceTestContext(t, "tenant-1", "tenant-1")

	// A reference that passes validation still reads the persisted flag.
	target, err := solver.resolveConfig(permission.WithTenantID(ctx, "tenant-1"), entity.ModelTypeChat, "model-active")
	if err != nil || target == nil || !target.SupportsTools {
		t.Fatalf("active chat model = (%v, %v), want tool support", target, err)
	}

	for _, tc := range []struct {
		name    string
		modelID string
	}{
		{"disabled", "model-disabled"},
		{"not enrolled as chat", "model-embedding"},
		{"provider owned by another tenant", "model-foreign"},
	} {
		target, err := solver.resolveConfig(permission.WithTenantID(ctx, "tenant-1"), entity.ModelTypeChat, tc.modelID)
		if err == nil {
			t.Errorf("%s: err = nil, want a validation error", tc.name)
		}
		if target != nil && target.SupportsTools {
			t.Errorf("%s: tool support = true, want false", tc.name)
		}
	}
}

// TestModelFactoryResolveModelConfigPrefersTenantToolFlag covers the
// composite "<model>@<instance>@<provider>" reference shape (chat.llm_id and the
// harness ModelID accept both a UUID and a composite ref): the flag persisted on
// the tenant_model row must beat the provider catalog in both directions,
// mirroring Python's model_extra.get("is_tools", is_tool), and a disabled row
// must be rejected instead of falling back to the catalog.
func TestModelFactoryResolveModelConfigPrefersTenantToolFlag(t *testing.T) {
	catalog := dao.GetModelProviderManager().FindProvider("OpenAI")
	if catalog == nil {
		t.Skip("OpenAI catalog is unavailable")
	}
	var toolsOn, toolsOff string
	for _, m := range catalog.Models {
		if strings.Contains(m.Name, "@") {
			continue // the composite ref parser would split such a name
		}
		if toolsOn == "" && m.Tools != nil && m.Tools.Support {
			toolsOn = m.Name
		}
		if toolsOff == "" && (m.Tools == nil || !m.Tools.Support) {
			toolsOff = m.Name
		}
	}
	if toolsOn == "" || toolsOff == "" {
		t.Skipf("OpenAI catalog lacks both a tool-capable and a tool-incapable model (on=%q off=%q)", toolsOn, toolsOff)
	}
	if !catalogToolSupport("OpenAI", toolsOn) || catalogToolSupport("OpenAI", toolsOff) {
		t.Fatalf("catalog baseline changed: on=%v off=%v", catalogToolSupport("OpenAI", toolsOn), catalogToolSupport("OpenAI", toolsOff))
	}

	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	rows := []interface{}{
		&entity.TenantModelProvider{ID: "provider-openai", UserID: "tenant-1", TenantID: "tenant-1", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-openai", ProviderID: "provider-openai", InstanceName: "default", APIKey: "sk-test", Status: "active", Extra: "{}"},
		// Catalog says tools are supported; the tenant disabled them.
		&entity.TenantModel{ID: "model-on-off", ProviderID: "provider-openai", InstanceID: "instance-openai", ModelName: toolsOn, ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"is_tools":false}`},
		// Catalog does not declare tools; the tenant enabled them.
		&entity.TenantModel{ID: "model-off-on", ProviderID: "provider-openai", InstanceID: "instance-openai", ModelName: toolsOff, ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"is_tools":true}`},
		// Disabled row: must be rejected rather than resolved from the catalog.
		&entity.TenantModel{ID: "model-on-disabled", ProviderID: "provider-openai", InstanceID: "instance-openai", ModelName: toolsOn + "-disabled", ModelType: int(entity.ModelTypeChat), Status: "inactive", Extra: `{"is_tools":true}`},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}

	solver := NewModelFactory()
	ctx := serviceTestContext(t, "tenant-1", "tenant-1")

	target, err := solver.resolveConfig(permission.WithTenantID(ctx, "tenant-1"), entity.ModelTypeChat, toolsOn+"@default@OpenAI")
	if err != nil {
		t.Fatalf("tool-capable model: err = %v", err)
	}
	if target.SupportsTools {
		t.Errorf("tool support = true, want false: the tenant_model flag must win over the catalog")
	}

	target, err = solver.resolveConfig(permission.WithTenantID(ctx, "tenant-1"), entity.ModelTypeChat, toolsOff+"@default@OpenAI")
	if err != nil {
		t.Fatalf("tool-incapable model: err = %v", err)
	}
	if !target.SupportsTools {
		t.Errorf("tool support = false, want true: the tenant_model flag must win over the catalog")
	}

	target, err = solver.resolveConfig(permission.WithTenantID(ctx, "tenant-1"), entity.ModelTypeChat, toolsOn+"-disabled@default@OpenAI")
	if err == nil || (target != nil && target.SupportsTools) {
		t.Errorf("disabled model = (%v, %v), want (false, error)", target, err)
	}
}

// TestModelFactoryResolveModelConfigPropagatesLookupFailure verifies that model
// resolution surfaces database failures instead of returning a partial target.
func TestModelFactoryResolveModelConfigPropagatesLookupFailure(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	activeStatus := "1"
	rows := []interface{}{
		&entity.UserTenant{ID: "ut-1", UserID: "tenant-1", TenantID: "tenant-1", Role: "owner", InvitedBy: "tenant-1", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-1", UserID: "tenant-1", TenantID: "tenant-1", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-1", ProviderID: "provider-1", InstanceName: "default", APIKey: "sk-test", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-1", ProviderID: "provider-1", InstanceID: "instance-1", ModelName: "gpt-test", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"is_tools":true}`},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}

	solver := NewModelFactory()
	ctx := serviceTestContext(t, "tenant-1", "tenant-1")
	if target, err := solver.resolveConfig(permission.WithTenantID(ctx, "tenant-1"), entity.ModelTypeChat, "model-1"); err != nil || target == nil || !target.SupportsTools {
		t.Fatalf("baseline = (%v, %v), want tool support", target, err)
	}

	// Drop the provider table: the lookup now fails with a database error
	// ("no such table"), which is neither a not-found fallback nor a
	// tool-support verdict.
	if err := db.Migrator().DropTable(&entity.TenantModelProvider{}); err != nil {
		t.Fatalf("failed to drop provider table: %v", err)
	}
	// Composite refs resolve the provider row directly.
	if target, err := solver.resolveConfig(permission.WithTenantID(ctx, "tenant-1"), entity.ModelTypeChat, "gpt-test@default@OpenAI"); err == nil {
		t.Errorf("composite provider lookup failure = (%v, nil), want a propagated error", target)
	}
	// The UUID path too.
	if target, err := solver.resolveConfig(permission.WithTenantID(ctx, "tenant-1"), entity.ModelTypeChat, "model-1"); err == nil {
		t.Errorf("uuid provider lookup failure = (%v, nil), want a propagated error", target)
	}

	// A failing tenant_model lookup must propagate as well.
	if err := db.Migrator().DropTable(&entity.TenantModel{}); err != nil {
		t.Fatalf("failed to drop model table: %v", err)
	}
	if target, err := solver.resolveConfig(permission.WithTenantID(ctx, "tenant-1"), entity.ModelTypeChat, "model-1"); err == nil {
		t.Errorf("model lookup failure = (%v, nil), want a propagated error", target)
	}
}

func checkProviderInstanceRows(t *testing.T, db *gorm.DB, instanceID, modelID string, want int64) {
	t.Helper()
	for id, row := range map[string]any{instanceID: &entity.TenantModelInstance{}, modelID: &entity.TenantModel{}} {
		var count int64
		if err := db.Model(row).Where("id = ?", id).Count(&count).Error; err != nil {
			t.Fatal(err)
		}
		if count != want {
			t.Errorf("%s: got %d rows, want %d", id, count, want)
		}
	}
}

func TestDropProviderInstancesRequiresClearingDecisionDefault(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	if err := db.Model(&entity.TenantModel{}).Where("id = ?", "model-1").Update("model_type", int(entity.ModelTypeDecision)).Error; err != nil {
		t.Fatal(err)
	}
	ctx := serviceTestContext(t, "user-1", "user-1")
	settings := NewUserTenantService()
	code, err := settings.SetModelSettings(ctx, &SetModelSettingsRequest{
		Raw: map[string]interface{}{"tenant_decision_id": "model-1"},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("SetModelSettings() = (%v, %v), want success", code, err)
	}
	service := NewModelProviderService()
	code, err = service.DropProviderInstances(ctx, "provider-1", []string{"instance-1"})
	if code != common.CodeConflict || err == nil || !strings.Contains(err.Error(), "change or clear") || !strings.Contains(err.Error(), "Decision Model") {
		t.Errorf("DropProviderInstances() = (%v, %v), want an actionable conflict", code, err)
	}
	checkProviderInstanceRows(t, db, "instance-1", "model-1", 1)
	checkDecisionDefault(t, db, "user-tenant-1", "model-1", "model-1")

	code, err = settings.SetModelSettings(ctx, &SetModelSettingsRequest{
		Raw: map[string]interface{}{"tenant_decision_id": nil},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("clear default = (%v, %v), want success", code, err)
	}
	code, err = service.DropProviderInstances(ctx, "provider-1", []string{"instance-1"})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("retry after clearing = (%v, %v), want success", code, err)
	}
	checkProviderInstanceRows(t, db, "instance-1", "model-1", 0)
}

func TestDropProviderInstancesChecksMemberDefaultsAcrossBatch(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)

	first, selected := "model-1", "model-2"
	removed := entity.TenantMembershipStatusRemoved
	for _, row := range []any{
		&entity.TenantModelInstance{ID: "instance-2", ProviderID: "provider-1", InstanceName: "other", Status: "active"},
		&entity.TenantModel{ID: selected, ProviderID: "provider-1", InstanceID: "instance-2", ModelName: "gpt-test", ModelType: int(entity.ModelTypeDecision), Status: "active"},
		&entity.UserTenant{ID: "membership-2", UserID: "user-2", TenantID: "user-1", Role: "normal", DecisionID: &selected},
		&entity.UserTenant{ID: "former", UserID: "user-3", TenantID: "user-1", Status: &removed, DecisionID: &first, TenantDecisionID: &first},
		&entity.UserTenant{ID: "unrelated", UserID: "user-4", TenantID: "user-1", Status: &removed, DecisionID: &selected, TenantDecisionID: &selected},
		&entity.UserTenant{ID: "foreign", UserID: "user-1", TenantID: "tenant-2", Role: "normal", DecisionID: &first, TenantDecisionID: &first},
		&entity.UserTenant{ID: "foreign-removed", UserID: "user-3", TenantID: "tenant-2", Status: &removed, DecisionID: &first, TenantDecisionID: &first},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}

	service := NewModelProviderService()
	member := serviceTestContext(t, "user-2", "user-1")
	code, err := service.DropProviderInstances(member, "provider-1", []string{"instance-2"})
	if code != common.CodeNotFound || err == nil {
		t.Fatalf("unauthorized deletion = (%v, %v), want hidden denial", code, err)
	}
	ctx := serviceTestContext(t, "user-1", "user-1")
	code, err = service.DropProviderInstances(ctx, "provider-1", []string{"instance-1", "other"})
	if code != common.CodeConflict || err == nil || strings.Contains(err.Error(), "user-2") || strings.Contains(err.Error(), "membership-2") {
		t.Fatalf("batch deletion = (%v, %v), want conflict without member details", code, err)
	}
	checkProviderInstanceRows(t, db, "instance-1", "model-1", 1)
	checkProviderInstanceRows(t, db, "instance-2", "model-2", 1)
	checkDecisionDefault(t, db, "former", first, first)
	checkDecisionDefault(t, db, "membership-2", selected, "")

	// Only the former member in this tenant needs cleanup for instance-1.
	code, err = service.DropProviderInstances(ctx, "provider-1", []string{"instance-1"})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("DropProviderInstances() = (%v, %v), want success", code, err)
	}
	checkProviderInstanceRows(t, db, "instance-1", "model-1", 0)
	checkProviderInstanceRows(t, db, "instance-2", "model-2", 1)
	checkDecisionDefault(t, db, "former", "", "")
	checkDecisionDefault(t, db, "membership-2", selected, "")
	checkDecisionDefault(t, db, "unrelated", selected, selected)
	checkDecisionDefault(t, db, "foreign", first, first)
	checkDecisionDefault(t, db, "foreign-removed", first, first)
}

func checkDecisionDefault(t *testing.T, db *gorm.DB, id, want, wantTenant string) {
	t.Helper()
	var membership entity.UserTenant
	if err := db.Where("id = ?", id).First(&membership).Error; err != nil {
		t.Fatal(err)
	}
	if membership.DecisionID == nil || *membership.DecisionID != want {
		t.Errorf("%s decision_id = %q, want %q", id, ptrStringValue(membership.DecisionID), want)
	}
	if got := ptrStringValue(membership.TenantDecisionID); got != wantTenant || (wantTenant == "" && membership.TenantDecisionID != nil) {
		t.Errorf("%s tenant_decision_id = %q, want %q (NULL when empty)", id, got, wantTenant)
	}
}

func TestDropProviderInstancesClearsInactiveDecisionDefaults(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	modelID := "model-1"
	statuses := map[string]string{
		"left":      entity.TenantMembershipStatusLeft,
		"invited":   entity.TenantMembershipStatusInvited,
		"no-status": entity.TenantMembershipStatusRemoved,
	}
	for id, status := range statuses {
		if err := db.Create(&entity.UserTenant{ID: id, UserID: id, TenantID: "user-1", Status: &status, DecisionID: &modelID, TenantDecisionID: &modelID}).Error; err != nil {
			t.Fatal(err)
		}
	}
	// A nil status on Create would use the column's joined default.
	if err := db.Model(&entity.UserTenant{}).Where("id = ?", "no-status").Update("status", nil).Error; err != nil {
		t.Fatal(err)
	}
	ctx := serviceTestContext(t, "user-1", "user-1")
	code, err := NewModelProviderService().DropProviderInstances(ctx, "provider-1", []string{"instance-1"})
	if code != common.CodeSuccess || err != nil {
		t.Fatalf("inactive defaults blocked deletion: (%v, %v)", code, err)
	}
	checkProviderInstanceRows(t, db, "instance-1", modelID, 0)
	for id := range statuses {
		checkDecisionDefault(t, db, id, "", "")
	}
}

func TestDropProviderInstancesRollsBackWhenInstanceDeleteFails(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	removed, modelID := entity.TenantMembershipStatusRemoved, "model-1"
	if err := db.Create(&entity.UserTenant{ID: "former", UserID: "user-2", TenantID: "user-1", Status: &removed, DecisionID: &modelID, TenantDecisionID: &modelID}).Error; err != nil {
		t.Fatal(err)
	}

	// Force the second delete (tenant_model_instance) to fail so the
	// transaction must roll back the already-applied tenant_model delete.
	if err := db.Callback().Delete().Before("gorm:DELETE").Register(
		"test:fail_tenant_model_instance_delete",
		func(tx *gorm.DB) {
			if tx.Statement != nil && tx.Statement.Table == "tenant_model_instance" {
				_ = tx.AddError(errors.New("forced tenant_model_instance delete failure"))
			}
		},
	); err != nil {
		t.Fatalf("failed to register failing delete callback: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Callback().Delete().Remove("test:fail_tenant_model_instance_delete")
	})

	code, err := NewModelProviderService().DropProviderInstances(serviceTestContext(t, "user-1", "user-1"), "provider-1", []string{"instance-1"})
	if err == nil {
		t.Fatalf("DropProviderInstances() error = nil, want forced instance delete failure")
	}
	if code != common.CodeServerError {
		t.Fatalf("code = %v, want %v", code, common.CodeServerError)
	}

	checkProviderInstanceRows(t, db, "instance-1", modelID, 1)
	checkDecisionDefault(t, db, "former", modelID, modelID)
}

// seedDeepSeekProvidersForeignFirst inserts a DeepSeek provider plus a "ds"
// instance into tenant-1 before tenant-2, so both insertion order and the
// tenant_id index order put tenant-1 first. Any provider lookup that scans
// every tenant a user belongs to therefore resolves tenant-1, and every
// assertion about tenant-2 fails unless the lookup stays inside the request's
// active tenant.
func seedDeepSeekProvidersForeignFirst(t *testing.T, db *gorm.DB, tenant1UserID, tenant2UserID string) {
	t.Helper()
	activeStatus := entity.TenantMembershipStatusJoined
	rows := []interface{}{
		&entity.UserTenant{ID: "user-tenant-1", UserID: tenant1UserID, TenantID: "tenant-1", Role: string(permission.RoleOwner), InvitedBy: tenant1UserID, Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-1", UserID: tenant1UserID, TenantID: "tenant-1", ProviderName: "DeepSeek"},
		&entity.TenantModelInstance{ID: "instance-1", ProviderID: "provider-1", InstanceName: "ds", APIKey: "sk-tenant-1", Status: "active", Extra: "{}"},
		&entity.UserTenant{ID: "user-tenant-2", UserID: tenant2UserID, TenantID: "tenant-2", Role: string(permission.RoleOwner), InvitedBy: tenant2UserID, Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-2", UserID: tenant2UserID, TenantID: "tenant-2", ProviderName: "DeepSeek"},
		&entity.TenantModelInstance{ID: "instance-2", ProviderID: "provider-2", InstanceName: "ds", APIKey: "sk-tenant-2", Status: "active", Extra: "{}"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}
}

func reloadTenantModelInstance(t *testing.T, db *gorm.DB, id string) *entity.TenantModelInstance {
	t.Helper()
	var instance entity.TenantModelInstance
	if err := db.Where("id = ?", id).First(&instance).Error; err != nil {
		t.Fatalf("failed to reload instance %s: %v", id, err)
	}
	return &instance
}

// TestAlterProviderInstanceUsesActiveTenantProvider pins the reported bug: the
// saved instance belongs to the active tenant's DeepSeek provider even though
// the user can also read another tenant's same-named provider.
func TestAlterProviderInstanceUsesActiveTenantProvider(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedDeepSeekProvidersForeignFirst(t, db, "owner-2", "user-1")

	activeStatus := entity.TenantMembershipStatusJoined
	if err := db.Create(&entity.UserTenant{
		ID: "user-tenant-1-member", UserID: "user-1", TenantID: "tenant-1", Role: string(permission.RoleNormal), InvitedBy: "owner-2", Status: &activeStatus,
	}).Error; err != nil {
		t.Fatalf("failed to seed tenant-1 membership: %v", err)
	}

	code, err := NewModelProviderService().AlterProviderInstance(
		serviceTestContext(t, "user-1", "tenant-2"),
		"DeepSeek",
		"instance-2",
		"ds",
		json.RawMessage(`"sk-tenant-2-updated"`),
		false,
		"https://api.deepseek.com",
		"default",
		[]CreateInstanceModelInfo{{ModelName: "deepseek-v4-pro", ModelTypes: []string{"chat"}, MaxTokens: 8192}},
	)
	if err != nil {
		t.Fatalf("AlterProviderInstance() error = %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want %v", code, common.CodeSuccess)
	}

	instance2 := reloadTenantModelInstance(t, db, "instance-2")
	if instance2.APIKey != "sk-tenant-2-updated" {
		t.Fatalf("instance-2 api_key = %q, want the submitted key", instance2.APIKey)
	}
	if !strings.Contains(instance2.Extra, "https://api.deepseek.com") {
		t.Fatalf("instance-2 extra = %q, want the submitted base_url", instance2.Extra)
	}
	instance1 := reloadTenantModelInstance(t, db, "instance-1")
	if instance1.APIKey != "sk-tenant-1" {
		t.Fatalf("instance-1 api_key = %q, want it untouched", instance1.APIKey)
	}

	var models []*entity.TenantModel
	if err := db.Where("instance_id = ?", "instance-2").Find(&models).Error; err != nil {
		t.Fatalf("failed to list models: %v", err)
	}
	if len(models) != 1 || models[0].ModelName != "deepseek-v4-pro" || models[0].ProviderID != "provider-2" {
		t.Fatalf("models = %#v, want one model under provider-2", models)
	}

	var foreignModels int64
	if err := db.Model(&entity.TenantModel{}).Where("instance_id = ?", "instance-1").Count(&foreignModels).Error; err != nil {
		t.Fatalf("failed to count instance-1 models: %v", err)
	}
	if foreignModels != 0 {
		t.Fatalf("instance-1 models = %d, want none", foreignModels)
	}
}

// TestAlterProviderInstanceReportsInstanceProviderMismatch covers the instance
// identifier of another provider inside the same tenant: the request must fail
// with an explicit message and leave the data untouched.
func TestAlterProviderInstanceReportsInstanceProviderMismatch(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	activeStatus := entity.TenantMembershipStatusJoined
	rows := []interface{}{
		&entity.UserTenant{ID: "user-tenant-2", UserID: "user-1", TenantID: "tenant-2", Role: string(permission.RoleOwner), InvitedBy: "user-1", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-deepseek", UserID: "user-1", TenantID: "tenant-2", ProviderName: "DeepSeek"},
		&entity.TenantModelInstance{ID: "instance-deepseek", ProviderID: "provider-deepseek", InstanceName: "ds", APIKey: "sk-deepseek", Status: "active", Extra: "{}"},
		&entity.TenantModelProvider{ID: "provider-openai", UserID: "user-1", TenantID: "tenant-2", ProviderName: "OpenAI"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}

	code, err := NewModelProviderService().AlterProviderInstance(
		serviceTestContext(t, "user-1", "tenant-2"),
		"OpenAI",
		"instance-deepseek",
		"ds",
		json.RawMessage(`"sk-should-not-be-written"`),
		false,
		"",
		"",
		[]CreateInstanceModelInfo{{ModelName: "gpt-test", ModelTypes: []string{"chat"}, MaxTokens: 8192}},
	)
	if err == nil {
		t.Fatal("AlterProviderInstance() error = nil, want an instance/provider mismatch")
	}
	if code != common.CodeNotFound {
		t.Fatalf("code = %v, want %v", code, common.CodeNotFound)
	}
	if !strings.Contains(err.Error(), "does not belong to provider") {
		t.Fatalf("error = %q, want an explicit mismatch message", err)
	}

	instance := reloadTenantModelInstance(t, db, "instance-deepseek")
	if instance.APIKey != "sk-deepseek" {
		t.Fatalf("api_key = %q, want the original key", instance.APIKey)
	}
	var modelCount int64
	if err := db.Model(&entity.TenantModel{}).Where("instance_id = ?", "instance-deepseek").Count(&modelCount).Error; err != nil {
		t.Fatalf("failed to count models: %v", err)
	}
	if modelCount != 0 {
		t.Fatalf("models = %d, want no writes after the mismatch", modelCount)
	}
}

// TestAlterProviderInstanceScopesToActiveTenant saves the same provider name in
// two tenants owned by one user and asserts each save touches only its own row.
func TestAlterProviderInstanceScopesToActiveTenant(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedDeepSeekProvidersForeignFirst(t, db, "user-1", "user-1")

	service := NewModelProviderService()
	if code, err := service.AlterProviderInstance(
		serviceTestContext(t, "user-1", "tenant-2"),
		"DeepSeek", "instance-2", "ds", json.RawMessage(`"sk-from-tenant-2"`), false, "", "",
		[]CreateInstanceModelInfo{{ModelName: "model-2", ModelTypes: []string{"chat"}, MaxTokens: 8192}},
	); err != nil || code != common.CodeSuccess {
		t.Fatalf("AlterProviderInstance(tenant-2) = (%v, %v), want success", code, err)
	}
	if code, err := service.AlterProviderInstance(
		serviceTestContext(t, "user-1", "tenant-1"),
		"DeepSeek", "instance-1", "ds", json.RawMessage(`"sk-from-tenant-1"`), false, "", "",
		[]CreateInstanceModelInfo{{ModelName: "model-1", ModelTypes: []string{"chat"}, MaxTokens: 8192}},
	); err != nil || code != common.CodeSuccess {
		t.Fatalf("AlterProviderInstance(tenant-1) = (%v, %v), want success", code, err)
	}

	instance2 := reloadTenantModelInstance(t, db, "instance-2")
	if instance2.APIKey != "sk-from-tenant-2" {
		t.Fatalf("instance-2 api_key = %q, want %q", instance2.APIKey, "sk-from-tenant-2")
	}
	instance1 := reloadTenantModelInstance(t, db, "instance-1")
	if instance1.APIKey != "sk-from-tenant-1" {
		t.Fatalf("instance-1 api_key = %q, want %q", instance1.APIKey, "sk-from-tenant-1")
	}

	var models2, models1 []*entity.TenantModel
	if err := db.Where("provider_id = ?", "provider-2").Find(&models2).Error; err != nil {
		t.Fatalf("failed to list provider-2 models: %v", err)
	}
	if err := db.Where("provider_id = ?", "provider-1").Find(&models1).Error; err != nil {
		t.Fatalf("failed to list provider-1 models: %v", err)
	}
	if len(models2) != 1 || models2[0].ModelName != "model-2" || models2[0].InstanceID != "instance-2" {
		t.Fatalf("provider-2 models = %#v, want model-2 on instance-2", models2)
	}
	if len(models1) != 1 || models1[0].ModelName != "model-1" || models1[0].InstanceID != "instance-1" {
		t.Fatalf("provider-1 models = %#v, want model-1 on instance-1", models1)
	}
}

// TestAddModelUsesActiveTenantProvider keeps AddModel inside the active tenant.
func TestAddModelUsesActiveTenantProvider(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedDeepSeekProvidersForeignFirst(t, db, "user-1", "user-1")

	code, err := NewModelProviderService().AddModel(
		serviceTestContext(t, "user-1", "tenant-2"),
		&AddModelRequest{ProviderName: "DeepSeek", InstanceName: "instance-2", ModelName: "added-model", ModelTypes: []string{"chat"}, MaxTokens: 1024},
	)
	if err != nil {
		t.Fatalf("AddModel() error = %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want %v", code, common.CodeSuccess)
	}

	var model entity.TenantModel
	if err := db.Where("model_name = ?", "added-model").First(&model).Error; err != nil {
		t.Fatalf("failed to reload added model: %v", err)
	}
	if model.ProviderID != "provider-2" || model.InstanceID != "instance-2" {
		t.Fatalf("model provider/instance = %q/%q, want provider-2/instance-2", model.ProviderID, model.InstanceID)
	}
}

// TestCreateProviderInstanceUsesActiveTenantProvider keeps new instances inside
// the active tenant's provider row.
func TestCreateProviderInstanceUsesActiveTenantProvider(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedDeepSeekProvidersForeignFirst(t, db, "user-1", "user-1")

	code, err := NewModelProviderService().CreateProviderInstance(
		serviceTestContext(t, "user-1", "tenant-2"),
		"DeepSeek", "created-in-tenant-2", "sk-created", "", "default",
		[]CreateInstanceModelInfo{{ModelName: "deepseek-v4-pro", ModelTypes: []string{"chat"}, MaxTokens: 8192}},
	)
	if err != nil {
		t.Fatalf("CreateProviderInstance() error = %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want %v", code, common.CodeSuccess)
	}

	var created entity.TenantModelInstance
	if err := db.Where("instance_name = ?", "created-in-tenant-2").First(&created).Error; err != nil {
		t.Fatalf("failed to reload created instance: %v", err)
	}
	if created.ProviderID != "provider-2" {
		t.Fatalf("created instance provider_id = %q, want provider-2", created.ProviderID)
	}
}

// TestListModelsDoesNotProvisionFromEnv is a regression guard for removing the
// ensure_*_from_env path. Listing models as a tenant owner must NOT silently
// create OCR provider instances from process environment variables: instances
// are created explicitly through the model-provider API or UI only.
func TestListModelsDoesNotProvisionFromEnv(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	if err := db.AutoMigrate(&entity.Tenant{}); err != nil {
		t.Fatalf("migrate tenant: %v", err)
	}
	if err := db.Create(&entity.Tenant{ID: "tenant-1"}).Error; err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	service := NewModelProviderService()
	// userID == tenantID makes serviceTestContext seed an owner membership,
	// which is required for ListModels to enter the env-provisioning block.
	ctx := serviceTestContext(t, "tenant-1", "tenant-1")

	t.Setenv(common.EnvXiaomiOCRServerURL, "http://primary:8000/v1")
	t.Setenv(common.EnvXiaomiOCRAPIServer, "http://alias:8000/v1")

	if _, _, err := service.ListModelsForUserInTenant(ctx, "tenant-1", nil, "", ""); err != nil {
		t.Fatalf("ListModelsForUserInTenant: %v", err)
	}

	var providers []entity.TenantModelProvider
	if err := db.Where("provider_name = ?", "XiaomiOCR").Find(&providers).Error; err != nil {
		t.Fatalf("query XiaomiOCR providers: %v", err)
	}
	if len(providers) != 0 {
		t.Fatalf("listing models auto-created %d XiaomiOCR provider(s) from env; want 0", len(providers))
	}
}
