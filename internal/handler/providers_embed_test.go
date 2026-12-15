package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/service"
)

func TestProviderHandlerEmbedTextCustomInstanceModelHasOptionalDimension(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")

	var requests []map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			t.Errorf("request path = %q, want /v1/embeddings", r.URL.Path)
		}
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		requests = append(requests, body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"embed-1","data":[{"index":0,"embedding":[0.1,0.2,0.3]}],"usage":{"prompt_tokens":1,"total_tokens":1}}`))
	}))
	defer server.Close()

	db := setupProviderHandlerTestDB(t)
	useProviderHandlerTestDB(t, db)
	activeStatus := "1"
	// Use an uncatalogued fixture name so the local mock does not need a model tokenizer asset.
	const modelName = "fixture-custom-embed"
	rows := []interface{}{
		&entity.User{ID: "user-1", Nickname: "user", Email: "user-1@test.local", IsAuthenticated: "1", IsActive: "1", IsAnonymous: "0"},
		&entity.UserTenant{ID: "user-tenant-1", UserID: "user-1", TenantID: "tenant-1", Role: "owner", InvitedBy: "user-1", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-vllm", UserID: "user-1", TenantID: "tenant-1", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "instance-vllm", ProviderID: "provider-vllm", InstanceName: "default", APIKey: "sk-test", Status: "active", Extra: `{"base_url":"` + server.URL + `/v1"}`},
		&entity.TenantModel{ID: "model-custom-embed", ProviderID: "provider-vllm", InstanceID: "instance-vllm", ModelName: modelName, ModelType: int(entity.ModelTypeEmbedding), Status: "active", Extra: `{"max_tokens":8192}`},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "tenant-1", "user-1"); err != nil {
		t.Fatalf("prepare provider permission fixture: %v", err)
	}

	embedText := func(t *testing.T, body map[string]interface{}) map[string]interface{} {
		t.Helper()
		gin.SetMode(gin.TestMode)
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/embeddings", bytes.NewReader(payload))
		ctx.Request.Header.Set("Content-Type", "application/json")
		ctx.Set("user_id", "user-1")
		ctx.Request = ctx.Request.WithContext(permission.WithIdentity(ctx.Request.Context(), "user-1", "tenant-1"))
		NewProviderHandler(nil, service.NewModelProviderService(), service.NewModelCallService()).EmbedText(ctx)
		return decodeProviderHandlerResponse(t, recorder)
	}

	t.Run("omitted dimension", func(t *testing.T) {
		response := embedText(t, map[string]interface{}{
			"provider_name": "OpenAI-API-Compatible",
			"instance_name": "default",
			"model_name":    modelName,
			"texts":         []string{"hello"},
		})
		if common.ErrorCode(response["code"].(float64)) != common.CodeSuccess {
			t.Fatalf("response = %v, want success", response)
		}
		if len(requests) != 1 {
			t.Fatalf("requests = %d, want 1", len(requests))
		}
		if _, sent := requests[0]["dimensions"]; sent {
			t.Fatalf("request body = %#v, must omit dimensions when dimension is omitted", requests[0])
		}
	})

	t.Run("explicit dimension without catalog limit", func(t *testing.T) {
		before := len(requests)
		response := embedText(t, map[string]interface{}{
			"provider_name": "OpenAI-API-Compatible",
			"instance_name": "default",
			"model_name":    modelName,
			"texts":         []string{"hello"},
			"dimension":     1024,
		})
		if common.ErrorCode(response["code"].(float64)) != common.CodeSuccess {
			t.Fatalf("response = %v, want success", response)
		}
		if count := len(requests) - before; count != 1 {
			t.Fatalf("explicit-dimension requests = %d, want 1", count)
		}
		if got := requests[before]["dimensions"]; got != float64(1024) {
			t.Fatalf("request dimensions = %#v, want 1024", got)
		}
	})
}
