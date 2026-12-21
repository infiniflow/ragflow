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
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/service"
	"ragflow/internal/testutil"
)

func setupChatHandlerTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger:         testutil.NewDBLogger(),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}

	if err = db.AutoMigrate(&entity.Chat{}, &entity.Tenant{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("failed to migrate test schema: %v", err)
	}

	origDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = origDB })

	status := string(entity.StatusValid)
	if err = db.Create(&entity.Tenant{
		ID:        "user-1",
		ParserIDs: "naive",
		Status:    &status,
	}).Error; err != nil {
		t.Fatalf("failed to create tenant: %v", err)
	}
	if err = db.Create(&entity.UserTenant{
		ID: "owner-user-1", UserID: "user-1", TenantID: "user-1", Role: "owner", Status: &status,
		LLMID: "model-a", EmbdID: "embd-a", ASRID: "asr-a", Img2TxtID: "img2txt-a", RerankID: "rerank-a",
	}).Error; err != nil {
		t.Fatalf("failed to create owner membership: %v", err)
	}
	if err = testsupport.PrepareEnterprisePermissionFixture(db, "user-1", "user-1"); err != nil {
		t.Fatalf("prepare chat permission fixture: %v", err)
	}

	return db
}

func createChatHandlerTestChat(t *testing.T, db *gorm.DB, id, tenantID string) {
	t.Helper()

	name := "chat-" + id
	status := string(entity.StatusValid)
	chat := &entity.Chat{
		ID:           id,
		TenantID:     tenantID,
		Name:         &name,
		LLMID:        "model-a",
		LLMSetting:   entity.JSONMap{},
		PromptType:   "simple",
		PromptConfig: entity.JSONMap{"system": "sys"},
		KBIDs:        entity.JSONSlice{},
		Status:       &status,
	}
	if err := db.Create(chat).Error; err != nil {
		t.Fatalf("failed to create chat: %v", err)
	}
}

func TestDeleteChatHandlerSuccess(t *testing.T) {
	db := setupChatHandlerTestDB(t)
	createChatHandlerTestChat(t, db, "chat-1", "user-1")

	h := NewChatHandler(service.NewChatService(), service.NewUserService())
	c, w := setupGinContextWithUser("DELETE", "/api/v1/chats/chat-1", "")
	c.Params = []gin.Param{{Key: "chat_id", Value: "chat-1"}}

	h.DeleteChat(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp["code"] != float64(common.CodeSuccess) {
		t.Fatalf("expected success code, got %v", resp["code"])
	}
	if data, exists := resp["data"]; exists {
		t.Fatalf("data must be omitted, got %v", data)
	}
}

func TestBulkDeleteChatsHandlerPartialSuccess(t *testing.T) {
	db := setupChatHandlerTestDB(t)
	createChatHandlerTestChat(t, db, "chat-1", "user-1")
	createChatHandlerTestChat(t, db, "chat-2", "tenant-2")

	h := NewChatHandler(service.NewChatService(), service.NewUserService())
	c, w := setupGinContextWithUser("DELETE", "/api/v1/chats", `{"ids":["chat-1","chat-2","chat-1"]}`)

	h.BulkDeleteChats(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp["code"] != float64(common.CodeSuccess) {
		t.Fatalf("expected success code, got %v", resp["code"])
	}

	data, ok := resp["data"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected object data, got %+v", resp["data"])
	}
	if data["success_count"] != float64(1) {
		t.Fatalf("expected success_count=1, got %v", data["success_count"])
	}
	errorsList, ok := data["errors"].([]interface{})
	if !ok || len(errorsList) != 2 {
		t.Fatalf("expected 2 errors, got %+v", data["errors"])
	}
	if resp["message"] != "Partially deleted 1 chats with 2 errors" {
		t.Fatalf("unexpected message: %v", resp["message"])
	}
}

func TestPatchChatHandlerSuccess(t *testing.T) {
	db := setupChatHandlerTestDB(t)
	createChatHandlerTestChat(t, db, "chat-1", "user-1")

	h := NewChatHandler(service.NewChatService(), service.NewUserService())
	c, w := setupGinContextWithUser("PATCH", "/api/v1/chats/chat-1", `{"name":" updated chat "}`)
	c.Params = []gin.Param{{Key: "chat_id", Value: "chat-1"}}

	h.PatchChat(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp["code"] != float64(common.CodeSuccess) {
		t.Fatalf("expected success code, got %v", resp["code"])
	}
	data, ok := resp["data"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected object data, got %+v", resp["data"])
	}
	if data["name"] != "updated chat" {
		t.Fatalf("expected trimmed name in response, got %+v", data["name"])
	}
	if _, ok := data["kb_ids"]; ok {
		t.Fatalf("response must not expose kb_ids: %+v", data)
	}
	if _, ok := data["dataset_ids"]; !ok {
		t.Fatalf("response should expose dataset_ids: %+v", data)
	}
}

func TestChatUpdateRejectsRoundedCompressionBudget(t *testing.T) {
	db := setupChatHandlerTestDB(t)
	createChatHandlerTestChat(t, db, "chat-1", "user-1")
	h := NewChatHandler(service.NewChatService(), service.NewUserService())
	for _, method := range []string{"PUT", "PATCH"} {
		for _, literal := range []string{"1.00000000000000001", "1e-400", "128"} {
			payload := `{"prompt_config":{"knowledge_compression_tokens":` + literal + `}}`
			c, w := setupGinContextWithUser(method, "/api/v1/chats/chat-1", payload)
			c.Params = []gin.Param{{Key: "chat_id", Value: "chat-1"}}
			if method == "PUT" {
				h.UpdateChat(c)
			} else {
				h.PatchChat(c)
			}
			var resp map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if (resp["code"] == float64(common.CodeSuccess)) != (literal == "128") {
				t.Errorf("%s budget %s: code=%v message=%v", method, literal, resp["code"], resp["message"])
			}
		}
	}
}

func TestChatUpdateRejectsUnreadableNumbersBeforeWriting(t *testing.T) {
	for _, method := range []string{"PUT", "PATCH"} {
		t.Run(method, func(t *testing.T) {
			db := setupChatHandlerTestDB(t)
			createChatHandlerTestChat(t, db, "chat-1", "user-1")
			h := NewChatHandler(service.NewChatService(), service.NewUserService())
			for _, payload := range []string{
				`{"meta_data_filter":{"threshold":1e400}}`,
				`{"prompt_config":{"rules":[{"weight":-1e400}]}}`,
			} {
				c, w := setupGinContextWithUser(method, "/api/v1/chats/chat-1", payload)
				c.Params = []gin.Param{{Key: "chat_id", Value: "chat-1"}}
				if method == "PUT" {
					h.UpdateChat(c)
				} else {
					h.PatchChat(c)
				}
				var resp map[string]any
				if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
					t.Fatal(err)
				}
				if resp["code"] != float64(common.CodeDataError) {
					t.Fatalf("expected invalid request for %s, got %v", payload, resp)
				}
				// A failed read after a successful write would also return an error.
				var saved entity.Chat
				if err := db.First(&saved, "id = ?", "chat-1").Error; err != nil {
					t.Fatalf("chat no longer readable after %s: %v", payload, err)
				}
				if saved.PromptConfig["system"] != "sys" || (saved.MetaDataFilter != nil && len(*saved.MetaDataFilter) != 0) {
					t.Fatalf("invalid request changed the stored chat: %+v", saved)
				}
			}
		})
	}
}

func TestUpdateChatHandlerRejectsNonOwner(t *testing.T) {
	db := setupChatHandlerTestDB(t)
	createChatHandlerTestChat(t, db, "chat-1", "tenant-2")
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "tenant-2", "tenant-2", "user-1"); err != nil {
		t.Fatalf("prepare non-owner chat permission fixture: %v", err)
	}

	h := NewChatHandler(service.NewChatService(), service.NewUserService())
	c, w := setupGinContextWithUser("PUT", "/api/v1/chats/chat-1", `{"name":"updated"}`)
	setGinContextSubject(c, "user-1", "tenant-2")
	c.Params = []gin.Param{{Key: "chat_id", Value: "chat-1"}}

	h.UpdateChat(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp["code"] != float64(common.CodeForbidden) {
		t.Fatalf("expected permission-denied code, got %v", resp["code"])
	}
	if resp["data"] != nil {
		t.Fatalf("expected data=null, got %v", resp["data"])
	}
	if resp["message"] != "Permission denied" {
		t.Fatalf("unexpected message: %v", resp["message"])
	}
}

func TestGetChatHandlerRejectsNonOwner(t *testing.T) {
	db := setupChatHandlerTestDB(t)
	createChatHandlerTestChat(t, db, "chat-1", "tenant-2")

	h := NewChatHandler(service.NewChatService(), service.NewUserService())
	c, w := setupGinContextWithUser("GET", "/api/v1/chats/chat-1", "")
	c.Params = []gin.Param{{Key: "chat_id", Value: "chat-1"}}

	h.GetChat(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp["code"] != float64(common.CodeNotFound) {
		t.Fatalf("expected hidden resource code, got %v", resp["code"])
	}
	if resp["data"] != nil {
		t.Fatalf("expected data=null, got %v", resp["data"])
	}
	if resp["message"] != "Resource not found" {
		t.Fatalf("unexpected message: %v", resp["message"])
	}
}

func TestDeleteChatHandlerRejectsNonOwner(t *testing.T) {
	db := setupChatHandlerTestDB(t)
	createChatHandlerTestChat(t, db, "chat-1", "tenant-2")

	h := NewChatHandler(service.NewChatService(), service.NewUserService())
	c, w := setupGinContextWithUser("DELETE", "/api/v1/chats/chat-1", "")
	c.Params = []gin.Param{{Key: "chat_id", Value: "chat-1"}}

	h.DeleteChat(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp["code"] != float64(common.CodeNotFound) {
		t.Fatalf("expected hidden resource code, got %v", resp["code"])
	}
	if resp["message"] != "Resource not found" {
		t.Fatalf("unexpected message: %v", resp["message"])
	}
}
