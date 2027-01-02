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

//go:build !desktop

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/server"
	"ragflow/internal/service"
	"ragflow/internal/service/document"
	"ragflow/internal/storage"
	"ragflow/internal/testutil"
)

var testPNGBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde")

func setupTokenScopeTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	t.Setenv(common.EnvRAGFlowSecretKey, "token-scope-test-secret")
	if err := server.Init(""); err != nil {
		t.Fatalf("server.Init: %v", err)
	}

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger:         testutil.NewDBLogger(),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&entity.User{},
		&entity.Tenant{},
		&entity.UserTenant{},
		&entity.APIToken{},
		&entity.Knowledgebase{},
		&entity.Document{},
		&entity.Task{},
		&entity.IngestionTask{},
		&entity.IngestionTaskLog{},
		&entity.File{},
		&entity.File2Document{},
		&entity.Chat{},
		&entity.ChatSession{},
		&entity.ChatTurn{},
		&entity.ConversationMessage{},
		&entity.UserCanvas{},
		&entity.UserCanvasVersion{},
		&entity.API4Conversation{},
		&entity.Search{},
		&entity.SystemSettings{},
	); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}

	origDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = origDB })

	memStorage := storage.NewMemoryStorage()
	factory := storage.GetStorageFactory()
	origStorage := factory.GetStorage()
	factory.SetStorage(memStorage)
	t.Cleanup(func() { factory.SetStorage(origStorage) })

	return db
}

func seedTokenScopeOwner(t *testing.T, db *gorm.DB, userID string) {
	t.Helper()
	status := string(entity.StatusValid)
	accessToken := "access-" + userID
	if err := db.Create(&entity.User{
		ID:              userID,
		Email:           userID + "@example.com",
		Nickname:        userID,
		AccessToken:     &accessToken,
		IsAuthenticated: "1",
		IsActive:        "1",
		IsAnonymous:     "0",
		Status:          &status,
	}).Error; err != nil {
		t.Fatalf("seed user %s: %v", userID, err)
	}
	if err := db.Create(&entity.Tenant{
		ID:     userID,
		Name:   new(userID + "-tenant"),
		Status: &status,
	}).Error; err != nil {
		t.Fatalf("seed tenant %s: %v", userID, err)
	}
	if err := db.Create(&entity.UserTenant{
		ID:        "ut-" + userID,
		UserID:    userID,
		TenantID:  userID,
		Role:      "owner",
		InvitedBy: userID,
		Status:    &status,
	}).Error; err != nil {
		t.Fatalf("seed user_tenant %s: %v", userID, err)
	}
}

func seedTokenScopeDocument(t *testing.T, db *gorm.DB, kbID, docID, ownerID, content string) {
	t.Helper()
	status := string(entity.StatusValid)
	if err := db.Create(&entity.Knowledgebase{
		ID:         kbID,
		TenantID:   ownerID,
		Name:       kbID,
		EmbdID:     "embd-1",
		CreatedBy:  ownerID,
		Permission: string(entity.TenantPermissionMe),
		DocNum:     1,
		Status:     &status,
	}).Error; err != nil {
		t.Fatalf("seed kb %s: %v", kbID, err)
	}
	loc := docID + ".txt"
	thumb := docID + ".png"
	if err := db.Create(&entity.Document{
		ID:           docID,
		KbID:         kbID,
		Name:         new(docID + ".txt"),
		Location:     &loc,
		Thumbnail:    &thumb,
		Type:         "doc",
		ParserConfig: entity.JSONMap{},
		CreatedBy:    ownerID,
		Status:       &status,
	}).Error; err != nil {
		t.Fatalf("seed doc %s: %v", docID, err)
	}
	store := storage.GetStorageFactory().GetStorage()
	if err := store.Put(context.Background(), kbID, loc, []byte(content)); err != nil {
		t.Fatalf("put doc %s: %v", docID, err)
	}
	if err := store.Put(context.Background(), kbID, thumb, testPNGBytes); err != nil {
		t.Fatalf("put thumb %s: %v", docID, err)
	}
}

func seedTokenScopeCanvas(t *testing.T, db *gorm.DB, canvasID, ownerID, title, prologue string, kbIDs []string) {
	t.Helper()
	components := map[string]any{
		"begin": map[string]any{
			"obj": map[string]any{
				"component_name": "Begin",
				"params": map[string]any{
					"mode":     "conversational",
					"prologue": prologue,
					"inputs": map[string]any{
						"topic": map[string]any{"type": "line", "name": "Topic"},
					},
				},
			},
		},
	}
	if len(kbIDs) > 0 {
		rawKBs := make([]any, 0, len(kbIDs))
		for _, id := range kbIDs {
			rawKBs = append(rawKBs, id)
		}
		components["retrieval"] = map[string]any{
			"obj": map[string]any{
				"component_name": "Retrieval",
				"params": map[string]any{
					"kb_ids": rawKBs,
				},
			},
		}
	}
	if err := db.Create(&entity.UserCanvas{
		ID:             canvasID,
		UserID:         ownerID,
		TenantID:       new(ownerID),
		Title:          new(title),
		Permission:     string(entity.TenantPermissionMe),
		CanvasCategory: "agent_canvas",
		DSL:            entity.JSONMap{"components": components},
	}).Error; err != nil {
		t.Fatalf("seed canvas %s: %v", canvasID, err)
	}
}

func seedTokenScopeAPIToken(t *testing.T, db *gorm.DB, ownerID, token, beta string, dialogID, source *string) {
	t.Helper()
	if err := db.Create(&entity.APIToken{
		TenantID: ownerID,
		UserID:   &ownerID,
		Token:    token,
		Beta:     &beta,
		DialogID: dialogID,
		Source:   source,
	}).Error; err != nil {
		t.Fatalf("seed api token %s: %v", token, err)
	}
}

func doAuthRequest(r *gin.Engine, method, path, authHeader, body string) *httptest.ResponseRecorder {
	var bodyReader *bytes.Reader
	if body != "" {
		bodyReader = bytes.NewReader([]byte(body))
	} else {
		bodyReader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, bodyReader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func decodeEnvelope(t *testing.T, w *httptest.ResponseRecorder) (int, string, json.RawMessage) {
	t.Helper()
	var resp struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response JSON (%d %q): %v", w.Code, w.Body.String(), err)
	}
	return resp.Code, resp.Message, resp.Data
}

func TestSharedBotToken_DocumentDownloadScopeSameOwner(t *testing.T) {
	db := setupTokenScopeTestDB(t)
	seedTokenScopeOwner(t, db, "owner-1")
	seedTokenScopeOwner(t, db, "outsider-1")

	// Same owner owns content shared with the bot and unrelated private content.
	seedTokenScopeDocument(t, db, "kb-shared", "doc-shared", "owner-1", "shared bot document content")
	seedTokenScopeDocument(t, db, "kb-private", "doc-private", "owner-1", "unrelated same-owner secret")
	seedTokenScopeDocument(t, db, "kb-outsider", "doc-outsider", "outsider-1", "other tenant secret")

	status := string(entity.StatusValid)
	if err := db.Create(&entity.Chat{
		ID:           "chat-1",
		UserID:       "owner-1",
		TenantID:     "owner-1",
		Name:         new("Shared Chat"),
		LLMID:        "llm-1",
		LLMSetting:   entity.JSONMap{},
		PromptType:   "simple",
		PromptConfig: entity.JSONMap{"prologue": "Hello from chat 1"},
		KBIDs:        entity.JSONSlice{"kb-shared"},
		Status:       &status,
	}).Error; err != nil {
		t.Fatalf("seed chat: %v", err)
	}
	seedTokenScopeCanvas(t, db, "agent-1", "owner-1", "Shared Agent", "Hello from agent 1", []string{"kb-shared"})
	if err := db.Create(&entity.Search{
		ID:           "search-1",
		TenantID:     "owner-1",
		UserID:       "owner-1",
		CreatedBy:    "owner-1",
		Name:         "Shared Search",
		SearchConfig: entity.JSONMap{"kb_ids": []any{"kb-shared"}},
		Status:       &status,
	}).Error; err != nil {
		t.Fatalf("seed search: %v", err)
	}

	seedTokenScopeAPIToken(t, db, "owner-1", "ragflow-chat-1", "beta-chat-1", new("chat-1"), new("dialog"))
	seedTokenScopeAPIToken(t, db, "owner-1", "ragflow-agent-1", "beta-agent-1", new("agent-1"), new("agent"))
	seedTokenScopeAPIToken(t, db, "owner-1", "ragflow-search-1", "beta-search-1", new("search-1"), new("search"))
	seedTokenScopeAPIToken(t, db, "owner-1", "ragflow-embed-1", "beta-embed-1", nil, nil)

	if err := testsupport.PrepareEnterprisePermissionFixture(db, "owner-1", "owner-1"); err != nil {
		t.Fatalf("prepare permission fixture: %v", err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	auth := NewAuthHandler()
	docHandler := NewDocumentHandler(document.NewDocumentService(), nil, nil)

	betaGroup := r.Group("/api/v1")
	betaGroup.Use(auth.BetaAuthMiddleware())
	betaGroup.GET("/documents/:id/preview", docHandler.GetDocumentPreview)
	betaGroup.GET("/documents/:id/thumbnail", docHandler.GetDocumentThumbnail)
	betaGroup.GET("/thumbnails", docHandler.GetThumbnail)

	strictGroup := r.Group("/api/v1")
	strictGroup.Use(auth.AuthMiddleware())
	strictGroup.GET("/datasets/:dataset_id/documents/:document_id", docHandler.DownloadDocument)

	// 1. Chatbot-scoped beta token allows content shared with the bot and denies
	// unrelated content owned by the same user across preview, thumbnail, and batch list.
	w := doAuthRequest(r, http.MethodGet, "/api/v1/documents/doc-shared/preview", "Bearer beta-chat-1", "")
	if w.Code != http.StatusOK || w.Body.String() != "shared bot document content" {
		t.Fatalf("chatbot shared doc preview = (%d, %q), want 200 shared content", w.Code, w.Body.String())
	}

	w = doAuthRequest(r, http.MethodGet, "/api/v1/documents/doc-private/preview", "Bearer beta-chat-1", "")
	code, _, _ := decodeEnvelope(t, w)
	if code != int(common.CodeDataError) || strings.Contains(w.Body.String(), "unrelated same-owner secret") {
		t.Fatalf("chatbot unrelated same-owner doc preview = (%d, %q), want denied without leaking content", code, w.Body.String())
	}

	w = doAuthRequest(r, http.MethodGet, "/api/v1/documents/doc-shared/thumbnail", "Bearer beta-chat-1", "")
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), testPNGBytes) {
		t.Fatalf("chatbot shared doc thumbnail = (%d, len=%d), want 200 PNG", w.Code, w.Body.Len())
	}

	w = doAuthRequest(r, http.MethodGet, "/api/v1/documents/doc-private/thumbnail", "Bearer beta-chat-1", "")
	code, _, _ = decodeEnvelope(t, w)
	if code != int(common.CodeDataError) {
		t.Fatalf("chatbot unrelated same-owner doc thumbnail code = %d, want %d", code, common.CodeDataError)
	}

	w = doAuthRequest(r, http.MethodGet, "/api/v1/thumbnails?doc_ids=doc-shared&doc_ids=doc-private", "Bearer beta-chat-1", "")
	code, _, rawData := decodeEnvelope(t, w)
	if code != int(common.CodeSuccess) {
		t.Fatalf("chatbot thumbnails list code = %d, want 0; body=%s", code, w.Body.String())
	}
	var thumbs map[string]string
	if err := json.Unmarshal(rawData, &thumbs); err != nil {
		t.Fatalf("unmarshal thumbnails: %v", err)
	}
	if _, ok := thumbs["doc-shared"]; !ok {
		t.Fatalf("expected shared document in thumbnails map, got %v", thumbs)
	}
	if _, ok := thumbs["doc-private"]; ok {
		t.Fatalf("unrelated same-owner document leaked in thumbnails map: %v", thumbs)
	}

	// Bound API key on dataset document download endpoint enforces the same resource scope.
	w = doAuthRequest(r, http.MethodGet, "/api/v1/datasets/kb-shared/documents/doc-shared", "Bearer ragflow-chat-1", "")
	if w.Code != http.StatusOK || w.Body.String() != "shared bot document content" {
		t.Fatalf("bound API key shared doc download = (%d, %q), want 200 shared content", w.Code, w.Body.String())
	}
	w = doAuthRequest(r, http.MethodGet, "/api/v1/datasets/kb-private/documents/doc-private", "Bearer ragflow-chat-1", "")
	code, _, _ = decodeEnvelope(t, w)
	if code != int(common.CodeNotFound) || strings.Contains(w.Body.String(), "unrelated same-owner secret") {
		t.Fatalf("bound API key unrelated same-owner doc download = (%d, %q), want hidden denial", code, w.Body.String())
	}

	// 2. Agent-scoped and search-scoped beta tokens enforce the same dataset boundary.
	for _, tc := range []struct {
		name  string
		token string
	}{
		{"agent", "beta-agent-1"},
		{"search", "beta-search-1"},
	} {
		w = doAuthRequest(r, http.MethodGet, "/api/v1/documents/doc-shared/preview", "Bearer "+tc.token, "")
		if w.Code != http.StatusOK || w.Body.String() != "shared bot document content" {
			t.Fatalf("%s token shared doc preview = (%d, %q), want 200 shared content", tc.name, w.Code, w.Body.String())
		}
		w = doAuthRequest(r, http.MethodGet, "/api/v1/documents/doc-private/preview", "Bearer "+tc.token, "")
		code, _, _ = decodeEnvelope(t, w)
		if code != int(common.CodeDataError) || strings.Contains(w.Body.String(), "unrelated same-owner secret") {
			t.Fatalf("%s token unrelated same-owner doc preview = (%d, %q), want denied", tc.name, code, w.Body.String())
		}
	}

	// 3. Legitimate unbound embedded client token keeps access to owner content while staying tenant-isolated.
	w = doAuthRequest(r, http.MethodGet, "/api/v1/documents/doc-shared/preview", "Bearer beta-embed-1", "")
	if w.Code != http.StatusOK || w.Body.String() != "shared bot document content" {
		t.Fatalf("unbound embedded client shared doc preview = (%d, %q), want 200", w.Code, w.Body.String())
	}
	w = doAuthRequest(r, http.MethodGet, "/api/v1/documents/doc-outsider/preview", "Bearer beta-embed-1", "")
	code, _, _ = decodeEnvelope(t, w)
	if code != int(common.CodeDataError) || strings.Contains(w.Body.String(), "other tenant secret") {
		t.Fatalf("cross-tenant doc preview = (%d, %q), want denied", code, w.Body.String())
	}

	// 4. Revoked token is rejected immediately on both beta and strict download routes.
	ownerCtx := permission.WithIdentity(context.Background(), "owner-1", "owner-1")
	if err := service.NewSystemService().DeleteAPIKey(ownerCtx, "ragflow-chat-1"); err != nil {
		t.Fatalf("revoke chat token: %v", err)
	}
	w = doAuthRequest(r, http.MethodGet, "/api/v1/documents/doc-shared/preview", "Bearer beta-chat-1", "")
	code, msg, _ := decodeEnvelope(t, w)
	if code != int(common.CodeDataError) || msg != "Authorization is not valid!" {
		t.Fatalf("revoked beta token preview = (%d, %q), want auth failure", code, msg)
	}
	w = doAuthRequest(r, http.MethodGet, "/api/v1/datasets/kb-shared/documents/doc-shared", "Bearer ragflow-chat-1", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked API token download status = %d, want 401; body=%s", w.Code, w.Body.String())
	}
}

func TestSharedAgentToken_SameOwnerScopeAndNoJobsStarted(t *testing.T) {
	db := setupTokenScopeTestDB(t)
	seedTokenScopeOwner(t, db, "owner-1")
	seedTokenScopeOwner(t, db, "outsider-1")

	// Same owner owns two agents; outsider owns a third agent for tenant isolation.
	seedTokenScopeCanvas(t, db, "agent-a", "owner-1", "Agent A", "Prologue A", nil)
	seedTokenScopeCanvas(t, db, "agent-b", "owner-1", "Agent B", "Prologue B", nil)
	seedTokenScopeCanvas(t, db, "agent-outsider", "outsider-1", "Outsider Agent", "Prologue O", nil)

	seedTokenScopeAPIToken(t, db, "owner-1", "ragflow-agent-a", "beta-agent-a", new("agent-a"), new("agent"))
	seedTokenScopeAPIToken(t, db, "owner-1", "ragflow-embed", "beta-embed", nil, nil)

	if err := testsupport.PrepareEnterprisePermissionFixture(db, "owner-1", "owner-1"); err != nil {
		t.Fatalf("prepare permission fixture: %v", err)
	}

	gin.SetMode(gin.TestMode)

	// Part 1: Full middleware + BotHandler + recording botService proves denied
	// requests never invoke execution and start zero jobs.
	var completionCalls []string
	var inputsCalls []string
	var logsCalls []string
	var chatInfoCalls []string
	recordingStub := &stubBotService{
		agentbotCompleteFn: func(_ context.Context, agentID string, _ service.AgentbotCompletionRequest) (<-chan canvas.RunEvent, common.ErrorCode, error) {
			completionCalls = append(completionCalls, agentID)
			ch := make(chan canvas.RunEvent, 2)
			ch <- canvas.RunEvent{Type: "message", Data: "ok from " + agentID}
			ch <- canvas.RunEvent{Type: "done"}
			close(ch)
			return ch, common.CodeSuccess, nil
		},
		agentbotInputsFn: func(_ context.Context, agentID string) (string, string, string, string, map[string]any, common.ErrorCode, error) {
			inputsCalls = append(inputsCalls, agentID)
			return "Title " + agentID, "", "Prologue " + agentID, "conversational", map[string]any{}, common.CodeSuccess, nil
		},
		agentbotLogsFn: func(_ context.Context, agentID, _ string) (map[string]any, common.ErrorCode, error) {
			logsCalls = append(logsCalls, agentID)
			return map[string]any{"events": []any{}}, common.CodeSuccess, nil
		},
		chatbotInfoFn: func(_ context.Context, dialogID string) (string, string, string, string, bool, common.ErrorCode, error) {
			chatInfoCalls = append(chatInfoCalls, dialogID)
			return "Chat " + dialogID, "", "", "llm-1", false, common.CodeSuccess, nil
		},
	}

	rStub := gin.New()
	auth := NewAuthHandler()
	hStub := NewBotHandler(nil)
	hStub.botService = recordingStub
	agentHandler := &AgentHandler{}

	gStub := rStub.Group("/api/v1")
	gStub.Use(auth.BetaAuthMiddleware())
	gStub.POST("/agentbots/:agent_id/completions", hStub.AgentbotCompletion)
	gStub.GET("/agentbots/:agent_id/inputs", hStub.AgentbotInputs)
	gStub.GET("/agentbots/:agent_id/logs/:message_id", hStub.GetAgentbotLogs)
	gStub.GET("/chatbots/:dialog_id/info", hStub.ChatbotInfo)
	gStub.POST("/agents/:canvas_id/upload", agentHandler.UploadAgentFile)

	// Denied: same-owner agent-b via bound beta token starts no jobs and never reaches service.
	w := doAuthRequest(rStub, http.MethodPost, "/api/v1/agentbots/agent-b/completions", "Bearer beta-agent-a", `{"question":"run b"}`)
	code, msg, _ := decodeEnvelope(t, w)
	if code != int(common.CodeUnauthorized) {
		t.Fatalf("bound beta token on same-owner agent-b completion: code=%d msg=%q, want %d", code, msg, common.CodeUnauthorized)
	}
	if len(completionCalls) != 0 {
		t.Fatalf("denied agent-b request started execution: calls=%v", completionCalls)
	}

	// Denied: bound regular API key on same-owner agent-b also starts no jobs.
	w = doAuthRequest(rStub, http.MethodPost, "/api/v1/agentbots/agent-b/completions", "Bearer ragflow-agent-a", `{"question":"run b"}`)
	code, _, _ = decodeEnvelope(t, w)
	if code != int(common.CodeUnauthorized) || len(completionCalls) != 0 {
		t.Fatalf("bound API key on same-owner agent-b completion: code=%d calls=%v, want unauthorized & 0 calls", code, completionCalls)
	}

	// Denied: same-owner agent-b inputs, logs, upload, and cross-source chatbot endpoint.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/agentbots/agent-b/inputs"},
		{http.MethodGet, "/api/v1/agentbots/agent-b/logs/msg-1"},
		{http.MethodPost, "/api/v1/agents/agent-b/upload"},
		{http.MethodGet, "/api/v1/chatbots/agent-a/info"},
	} {
		w = doAuthRequest(rStub, tc.method, tc.path, "Bearer beta-agent-a", "")
		code, _, _ = decodeEnvelope(t, w)
		if code != int(common.CodeUnauthorized) {
			t.Fatalf("%s %s with bound agent-a token: code=%d body=%s, want %d", tc.method, tc.path, code, w.Body.String(), common.CodeUnauthorized)
		}
	}
	if len(inputsCalls) != 0 || len(logsCalls) != 0 || len(chatInfoCalls) != 0 {
		t.Fatalf("denied requests reached service: inputs=%v logs=%v chatInfo=%v", inputsCalls, logsCalls, chatInfoCalls)
	}

	// Allowed: bound beta token succeeds on intended agent-a.
	w = doAuthRequest(rStub, http.MethodPost, "/api/v1/agentbots/agent-a/completions", "Bearer beta-agent-a", `{"question":"hello a"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "ok from agent-a") {
		t.Fatalf("bound beta token on intended agent-a completion: status=%d body=%s", w.Code, w.Body.String())
	}
	if len(completionCalls) != 1 || completionCalls[0] != "agent-a" {
		t.Fatalf("completionCalls = %v, want [agent-a]", completionCalls)
	}

	// Allowed: legitimate unbound embedded client can run agent-a.
	w = doAuthRequest(rStub, http.MethodPost, "/api/v1/agentbots/agent-a/completions", "Bearer beta-embed", `{"question":"hello embed"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "ok from agent-a") {
		t.Fatalf("unbound embedded client on agent-a completion: status=%d body=%s", w.Code, w.Body.String())
	}
	if len(completionCalls) != 2 {
		t.Fatalf("expected unbound embedded client to run agent-a, calls=%v", completionCalls)
	}

	// Part 2: Real BotService + real AgentService + SQLite DB verifies no job/session
	// rows are persisted for denied same-owner or cross-tenant calls, while legitimate
	// embedded reads succeed end-to-end.
	realBotSvc := service.NewBotService(service.NewAgentService())
	rReal := gin.New()
	hReal := NewBotHandler(realBotSvc)
	gReal := rReal.Group("/api/v1")
	gReal.Use(auth.BetaAuthMiddleware())
	gReal.POST("/agentbots/:agent_id/completions", hReal.AgentbotCompletion)
	gReal.GET("/agentbots/:agent_id/inputs", hReal.AgentbotInputs)

	// Positive: bound token reads intended agent-a inputs from real DB.
	w = doAuthRequest(rReal, http.MethodGet, "/api/v1/agentbots/agent-a/inputs", "Bearer beta-agent-a", "")
	code, _, rawData := decodeEnvelope(t, w)
	if code != int(common.CodeSuccess) || !strings.Contains(string(rawData), "Agent A") || !strings.Contains(string(rawData), "Prologue A") {
		t.Fatalf("real agent-a inputs = (%d, %s), want Agent A metadata", code, w.Body.String())
	}

	// Positive: unbound embedded token reads owner's agent-a inputs from real DB.
	w = doAuthRequest(rReal, http.MethodGet, "/api/v1/agentbots/agent-a/inputs", "Bearer beta-embed", "")
	code, _, _ = decodeEnvelope(t, w)
	if code != int(common.CodeSuccess) {
		t.Fatalf("unbound embedded client real agent-a inputs code=%d body=%s", code, w.Body.String())
	}

	// Denied: same-owner agent-b via HTTP and via direct service call creates zero sessions/jobs.
	w = doAuthRequest(rReal, http.MethodPost, "/api/v1/agentbots/agent-b/completions", "Bearer beta-agent-a", `{"question":"run b"}`)
	code, _, _ = decodeEnvelope(t, w)
	if code != int(common.CodeUnauthorized) {
		t.Fatalf("real agent-b completion with agent-a token: code=%d body=%s, want %d", code, w.Body.String(), common.CodeUnauthorized)
	}
	scopedCtx := permission.WithTokenScope(
		permission.WithIdentity(context.Background(), "owner-1", "owner-1"),
		permission.TokenScope{ResourceID: "agent-a", Source: "agent"},
	)
	if _, svcCode, svcErr := realBotSvc.AgentbotCompletion(scopedCtx, "agent-b", service.AgentbotCompletionRequest{Question: "run b"}); svcErr == nil || svcCode != common.CodeUnauthorized {
		t.Fatalf("direct BotService.AgentbotCompletion(agent-b) = (%d, %v), want CodeUnauthorized", svcCode, svcErr)
	}

	// Denied: cross-tenant agent-outsider via unbound token creates zero sessions/jobs.
	w = doAuthRequest(rReal, http.MethodPost, "/api/v1/agentbots/agent-outsider/completions", "Bearer beta-embed", `{"question":"run outsider"}`)
	code, _, _ = decodeEnvelope(t, w)
	if code == int(common.CodeSuccess) {
		t.Fatalf("cross-tenant agent completion unexpectedly succeeded: %s", w.Body.String())
	}

	var convCount int64
	if err := db.Model(&entity.API4Conversation{}).Count(&convCount).Error; err != nil {
		t.Fatalf("count api_4_conversation: %v", err)
	}
	if convCount != 0 {
		t.Fatalf("expected 0 agent jobs/conversations started by denied requests, got %d", convCount)
	}

	// Part 3: Revoked token is rejected and starts no jobs even for the originally bound agent-a.
	ownerCtx := permission.WithIdentity(context.Background(), "owner-1", "owner-1")
	if err := service.NewSystemService().DeleteAPIKey(ownerCtx, "ragflow-agent-a"); err != nil {
		t.Fatalf("revoke agent-a token: %v", err)
	}
	beforeCalls := len(completionCalls)
	w = doAuthRequest(rStub, http.MethodPost, "/api/v1/agentbots/agent-a/completions", "Bearer beta-agent-a", `{"question":"after revoke"}`)
	code, msg, _ = decodeEnvelope(t, w)
	if code != int(common.CodeDataError) || msg != "Authorization is not valid!" {
		t.Fatalf("revoked token completion = (%d, %q), want auth failure", code, msg)
	}
	if len(completionCalls) != beforeCalls {
		t.Fatalf("revoked token triggered agent execution: calls=%v", completionCalls)
	}
	w = doAuthRequest(rReal, http.MethodGet, "/api/v1/agentbots/agent-a/inputs", "Bearer beta-agent-a", "")
	code, msg, _ = decodeEnvelope(t, w)
	if code != int(common.CodeDataError) || msg != "Authorization is not valid!" {
		t.Fatalf("revoked token inputs = (%d, %q), want auth failure", code, msg)
	}
}

func TestSharedChatbotToken_SameOwnerScopeAndRevocation(t *testing.T) {
	db := setupTokenScopeTestDB(t)
	seedTokenScopeOwner(t, db, "owner-1")

	status := string(entity.StatusValid)
	for _, chat := range []entity.Chat{
		{
			ID:           "chat-a",
			UserID:       "owner-1",
			TenantID:     "owner-1",
			Name:         new("Chat A"),
			LLMID:        "llm-1",
			LLMSetting:   entity.JSONMap{},
			PromptType:   "simple",
			PromptConfig: entity.JSONMap{"prologue": "Welcome A"},
			KBIDs:        entity.JSONSlice{},
			Status:       &status,
		},
		{
			ID:           "chat-b",
			UserID:       "owner-1",
			TenantID:     "owner-1",
			Name:         new("Chat B"),
			LLMID:        "llm-1",
			LLMSetting:   entity.JSONMap{},
			PromptType:   "simple",
			PromptConfig: entity.JSONMap{"prologue": "Welcome B"},
			KBIDs:        entity.JSONSlice{},
			Status:       &status,
		},
	} {
		row := chat
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed %s: %v", row.ID, err)
		}
	}
	seedTokenScopeAPIToken(t, db, "owner-1", "ragflow-chat-a", "beta-chat-a", new("chat-a"), new("dialog"))
	seedTokenScopeAPIToken(t, db, "owner-1", "ragflow-embed", "beta-embed", nil, nil)

	if err := testsupport.PrepareEnterprisePermissionFixture(db, "owner-1", "owner-1"); err != nil {
		t.Fatalf("prepare permission fixture: %v", err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	auth := NewAuthHandler()
	h := NewBotHandler(service.NewBotService(nil))
	g := r.Group("/api/v1")
	g.Use(auth.BetaAuthMiddleware())
	g.GET("/chatbots/:dialog_id/info", h.ChatbotInfo)
	g.POST("/chatbots/:dialog_id/completions", h.ChatbotCompletion)

	// Allowed: bound token reads intended chat-a info and completes opening handshake.
	w := doAuthRequest(r, http.MethodGet, "/api/v1/chatbots/chat-a/info", "Bearer beta-chat-a", "")
	code, _, rawData := decodeEnvelope(t, w)
	if code != int(common.CodeSuccess) || !strings.Contains(string(rawData), "Chat A") {
		t.Fatalf("bound token chat-a info = (%d, %s), want Chat A", code, w.Body.String())
	}
	w = doAuthRequest(r, http.MethodPost, "/api/v1/chatbots/chat-a/completions", "Bearer beta-chat-a", `{"question":""}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Welcome A") {
		t.Fatalf("bound token chat-a handshake = (%d, %s), want Welcome A", w.Code, w.Body.String())
	}

	// Denied: bound token cannot read or start a session on same-owner chat-b.
	w = doAuthRequest(r, http.MethodGet, "/api/v1/chatbots/chat-b/info", "Bearer beta-chat-a", "")
	code, _, _ = decodeEnvelope(t, w)
	if code != int(common.CodeUnauthorized) {
		t.Fatalf("bound token chat-b info code = %d, want %d", code, common.CodeUnauthorized)
	}
	w = doAuthRequest(r, http.MethodPost, "/api/v1/chatbots/chat-b/completions", "Bearer beta-chat-a", `{"question":""}`)
	code, _, _ = decodeEnvelope(t, w)
	if code != int(common.CodeUnauthorized) {
		t.Fatalf("bound token chat-b completion code = %d, want %d", code, common.CodeUnauthorized)
	}

	var chatBSessions int64
	if err := db.Model(&entity.ChatSession{}).Where("dialog_id = ?", "chat-b").Count(&chatBSessions).Error; err != nil {
		t.Fatalf("count chat-b sessions: %v", err)
	}
	if chatBSessions != 0 {
		t.Fatalf("denied chat-b request created %d sessions, want 0", chatBSessions)
	}

	// Allowed: legitimate unbound embedded client accesses chat-b.
	w = doAuthRequest(r, http.MethodGet, "/api/v1/chatbots/chat-b/info", "Bearer beta-embed", "")
	code, _, rawData = decodeEnvelope(t, w)
	if code != int(common.CodeSuccess) || !strings.Contains(string(rawData), "Chat B") {
		t.Fatalf("unbound embedded client chat-b info = (%d, %s), want Chat B", code, w.Body.String())
	}

	// Revoked token is rejected on chat-a.
	ownerCtx := permission.WithIdentity(context.Background(), "owner-1", "owner-1")
	if err := service.NewSystemService().DeleteAPIKey(ownerCtx, "ragflow-chat-a"); err != nil {
		t.Fatalf("revoke chat-a token: %v", err)
	}
	w = doAuthRequest(r, http.MethodGet, "/api/v1/chatbots/chat-a/info", "Bearer beta-chat-a", "")
	code, msg, _ := decodeEnvelope(t, w)
	if code != int(common.CodeDataError) || msg != "Authorization is not valid!" {
		t.Fatalf("revoked chat-a token info = (%d, %q), want auth failure", code, msg)
	}
}

func TestSharedSearchToken_SameOwnerScope(t *testing.T) {
	db := setupTokenScopeTestDB(t)
	seedTokenScopeOwner(t, db, "owner-1")

	status := string(entity.StatusValid)
	for _, s := range []entity.Search{
		{
			ID:           "search-a",
			TenantID:     "owner-1",
			UserID:       "owner-1",
			CreatedBy:    "owner-1",
			Name:         "Search A",
			SearchConfig: entity.JSONMap{"kb_ids": []any{"kb-a"}},
			Status:       &status,
		},
		{
			ID:           "search-b",
			TenantID:     "owner-1",
			UserID:       "owner-1",
			CreatedBy:    "owner-1",
			Name:         "Search B",
			SearchConfig: entity.JSONMap{"kb_ids": []any{"kb-b"}},
			Status:       &status,
		},
	} {
		row := s
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed %s: %v", row.ID, err)
		}
	}
	seedTokenScopeAPIToken(t, db, "owner-1", "ragflow-search-a", "beta-search-a", new("search-a"), new("search"))

	if err := testsupport.PrepareEnterprisePermissionFixture(db, "owner-1", "owner-1"); err != nil {
		t.Fatalf("prepare permission fixture: %v", err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	auth := NewAuthHandler()
	h := NewSearchBotHandler(service.NewSearchService(), nil, nil, nil)
	r.GET("/api/v1/searchbots/detail", h.SearchBotDetail)
	g := r.Group("/api/v1/searchbots")
	g.Use(auth.BetaAuthMiddleware())
	g.POST("/retrieval", h.RetrievalTest)

	// Allowed: intended search-a.
	w := doAuthRequest(r, http.MethodGet, "/api/v1/searchbots/detail?search_id=search-a", "Bearer beta-search-a", "")
	code, _, rawData := decodeEnvelope(t, w)
	if code != int(common.CodeSuccess) || !strings.Contains(string(rawData), "search-a") {
		t.Fatalf("bound search-a detail = (%d, %s), want search-a", code, w.Body.String())
	}

	// Denied: same-owner search-b on detail and retrieval, or retrieval without search_id.
	w = doAuthRequest(r, http.MethodGet, "/api/v1/searchbots/detail?search_id=search-b", "Bearer beta-search-a", "")
	code, _, _ = decodeEnvelope(t, w)
	if code != int(common.CodeUnauthorized) {
		t.Fatalf("bound search-a token on search-b detail: code=%d body=%s, want %d", code, w.Body.String(), common.CodeUnauthorized)
	}
	for _, body := range []string{
		`{"kb_ids":["kb-b"],"question":"secret","search_id":"search-b"}`,
		`{"kb_ids":["kb-b"],"question":"secret"}`,
	} {
		w = doAuthRequest(r, http.MethodPost, "/api/v1/searchbots/retrieval", "Bearer beta-search-a", body)
		code, _, _ = decodeEnvelope(t, w)
		if code != int(common.CodeUnauthorized) {
			t.Fatalf("bound search-a token on retrieval %s: code=%d body=%s, want %d", body, code, w.Body.String(), common.CodeUnauthorized)
		}
	}
}
