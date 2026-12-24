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

package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/service"
	"ragflow/internal/testutil"
)

// The chat TTS response may carry model/driver context but never the provider's
// raw error body; the full synthesis error stays in the server-side log.
func TestChatAudioSpeechFailureOmitsProviderError(t *testing.T) {
	providerBody := `{"code":20052,"message":"Voice or reference audio should be set","request_id":"secret-internal-diagnostic"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(providerBody))
	}))
	defer server.Close()

	t.Setenv(common.EnvAllowAnyHost, "true")

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger(), TranslateError: true})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	if err = db.AutoMigrate(
		&entity.User{},
		&entity.Tenant{},
		&entity.UserTenant{},
		&entity.TenantModel{},
		&entity.TenantModelProvider{},
		&entity.TenantModelInstance{},
	); err != nil {
		t.Fatalf("failed to migrate test schema: %v", err)
	}
	origDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = origDB })

	tenantName := "tts-test-tenant"
	ttsModelID := "tm-tts-1"
	if err = db.Create(&entity.Tenant{
		ID:        "user-1",
		Name:      &tenantName,
		ParserIDs: "naive",
	}).Error; err != nil {
		t.Fatalf("failed to create tenant: %v", err)
	}
	activeStatus := string(entity.StatusValid)
	if err = db.Create(&entity.UserTenant{
		ID:        "user-1-membership",
		UserID:    "user-1",
		TenantID:  "user-1",
		Role:      "owner",
		InvitedBy: "user-1",
		Status:    &activeStatus,
		TTSID:     &ttsModelID,
	}).Error; err != nil {
		t.Fatalf("failed to create tenant owner membership: %v", err)
	}
	if err = testsupport.PrepareEnterprisePermissionFixture(db, "user-1", "user-1"); err != nil {
		t.Fatalf("prepare chat audio permission fixture: %v", err)
	}
	if err = db.Create(&entity.TenantModel{
		ID:         ttsModelID,
		ModelName:  "FunAudioLLM/CosyVoice2-0.5B",
		ProviderID: "prov-1",
		InstanceID: "inst-1",
		ModelType:  int(entity.ModelTypeTTS),
		Status:     "active",
		Extra:      "{}",
	}).Error; err != nil {
		t.Fatalf("failed to create tenant model: %v", err)
	}
	if err = db.Create(&entity.TenantModelProvider{
		ID:           "prov-1",
		UserID:       "user-1",
		ProviderName: "SILICONFLOW",
		TenantID:     "user-1",
	}).Error; err != nil {
		t.Fatalf("failed to create provider: %v", err)
	}
	if err = db.Create(&entity.TenantModelInstance{
		ID:           "inst-1",
		InstanceName: "default",
		ProviderID:   "prov-1",
		APIKey:       "test-key",
		Status:       "active",
		Extra:        fmt.Sprintf(`{"base_url":%q}`, server.URL),
	}).Error; err != nil {
		t.Fatalf("failed to create instance: %v", err)
	}

	h := NewChatHandler(service.NewChatService(), service.NewUserService())
	h.SetMindMapDependencies(nil, nil, service.NewModelFactory(), nil)

	c, w := setupGinContextWithUser(http.MethodPost, "/api/v1/chat/audio/speech", `{"text":"hello"}`)
	c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user-1", "user-1"))
	h.ChatAudioSpeech(c)

	body := w.Body.String()
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v (body=%s)", err, body)
	}
	if resp["code"] != float64(common.CodeServerError) {
		t.Fatalf("code = %v, want %d (body=%s)", resp["code"], common.CodeServerError, body)
	}
	if !strings.Contains(body, "TTS synthesis failed for model FunAudioLLM/CosyVoice2-0.5B (SILICONFLOW)") {
		t.Fatalf("response missing model/driver context: %s", body)
	}
	if !strings.Contains(body, "secret-internal-diagnostic") || !strings.Contains(body, "SiliconFlow TTS API error") {
		t.Fatalf("response missing provider error detail: %s", body)
	}
}
