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
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	dataset "ragflow/internal/service/dataset"
	"ragflow/internal/testutil"
)

func TestDatasetsHandlerListIngestionMessagesValidatesAndPages(t *testing.T) {
	db := setupIngestionMessagesHandlerDB(t)
	insertIngestionMessagesHandlerKB(t, db, "kb-1", "user-1")
	runCount := 1
	if err := db.Create(&entity.PipelineOperationLog{
		ID:              "run-1",
		DocumentID:      "doc-1",
		TenantID:        "user-1",
		KbID:            "kb-1",
		ParserID:        "naive",
		DocumentName:    "doc.txt",
		DocumentSuffix:  ".txt",
		DocumentType:    "text",
		SourceFrom:      "local",
		TaskType:        string(entity.PipelineTaskTypeParse),
		OperationStatus: string(entity.TaskStatusRunning),
		RunCount:        &runCount,
	}).Error; err != nil {
		t.Fatalf("insert run: %v", err)
	}
	for i := 0; i < 3; i++ {
		if err := db.Model(&entity.IngestionTaskLog{}).Create(map[string]interface{}{
			"task_id":         "task-1",
			"pipeline_log_id": "run-1",
			"checkpoint":      entity.JSONMap{},
			"event_type":      dao.EventTypeMessage,
			"component":       "",
			"phase":           0,
			"message":         "detail",
		}).Error; err != nil {
			t.Fatalf("insert event: %v", err)
		}
	}

	router := newIngestionMessagesHandlerRouter()
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/datasets/kb-1/ingestions/run-1/messages?limit=2", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var body struct {
		Code common.ErrorCode `json:"code"`
		Data struct {
			Items []struct {
				ID int `json:"id"`
			} `json:"items"`
			OldestID      int  `json:"oldest_id"`
			NewestID      int  `json:"newest_id"`
			HasMoreBefore bool `json:"has_more_before"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal success response: %v", err)
	}
	if body.Code != common.CodeSuccess || len(body.Data.Items) != 2 || body.Data.Items[0].ID != 2 || body.Data.Items[1].ID != 3 || body.Data.OldestID != 2 || body.Data.NewestID != 3 || !body.Data.HasMoreBefore {
		t.Fatalf("success response = %+v, want latest two events", body)
	}

	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/datasets/kb-1/ingestions/run-1/messages?after_id=1&before_id=2", nil))
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal invalid response: %v", err)
	}
	if body.Code != common.CodeArgumentError {
		t.Fatalf("invalid cursor code = %d, want %d", body.Code, common.CodeArgumentError)
	}

	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/datasets/kb-1/ingestions/run-1/messages?limit=0", nil))
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal invalid limit response: %v", err)
	}
	if body.Code != common.CodeArgumentError {
		t.Fatalf("zero limit code = %d, want %d", body.Code, common.CodeArgumentError)
	}
}

func TestDatasetsHandlerListIngestionLogsDatasourceLogType(t *testing.T) {
	db := setupIngestionMessagesHandlerDB(t)
	insertIngestionMessagesHandlerKB(t, db, "kb-1", "user-1")

	connectors := []entity.Connector{
		{ID: "connector-1", TenantID: "user-1", Name: "configured", Source: "rss", InputType: "poll", Config: entity.ConnectorConfig{}, Status: string(entity.TaskStatusDone)},
		{ID: "connector-2", TenantID: "user-1", Name: "unlinked", Source: "rss", InputType: "poll", Config: entity.ConnectorConfig{}, Status: string(entity.TaskStatusDone)},
	}
	if err := db.Create(&connectors).Error; err != nil {
		t.Fatalf("insert connectors: %v", err)
	}
	if err := db.Create(&entity.Connector2Kb{ID: "connector-1-kb-1", ConnectorID: "connector-1", KbID: "kb-1", AutoParse: "1"}).Error; err != nil {
		t.Fatalf("link configured connector: %v", err)
	}
	logs := []entity.SyncLogs{
		{ID: "sync-linked", ConnectorID: "connector-1", KbID: "kb-1", TaskType: dao.TaskTypeSync, Status: dao.SyncStatusDone, ErrorMsg: ""},
		{ID: "sync-unlinked", ConnectorID: "connector-2", KbID: "kb-1", TaskType: dao.TaskTypeSync, Status: dao.SyncStatusDone, ErrorMsg: ""},
	}
	if err := db.Create(&logs).Error; err != nil {
		t.Fatalf("insert sync logs: %v", err)
	}

	router := newIngestionLogsHandlerRouter()
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/datasets/kb-1/ingestions?log_type=datasource&page=1&page_size=10", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var body struct {
		Code common.ErrorCode `json:"code"`
		Data struct {
			Total int64 `json:"total"`
			Logs  []struct {
				ID          string `json:"id"`
				ConnectorID string `json:"connector_id"`
				KbID        string `json:"kb_id"`
			} `json:"logs"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if body.Code != common.CodeSuccess || body.Data.Total != 1 || len(body.Data.Logs) != 1 {
		t.Fatalf("response = %+v, raw=%s, want one configured connector log", body, response.Body.String())
	}
	if body.Data.Logs[0].ID != "sync-linked" || body.Data.Logs[0].ConnectorID != "connector-1" || body.Data.Logs[0].KbID != "kb-1" {
		t.Fatalf("sync log = %+v, want configured connector's log", body.Data.Logs[0])
	}
}

func newIngestionMessagesHandlerRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	h := NewDatasetsHandler(dataset.NewDatasetService(), nil)
	r := gin.New()
	r.GET("/api/v1/datasets/:dataset_id/ingestions/:log_id/messages", func(c *gin.Context) {
		c.Set("user", &entity.User{ID: "user-1"})
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user-1", "user-1"))
		h.ListIngestionMessages(c)
	})
	return r
}

func newIngestionLogsHandlerRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	h := NewDatasetsHandler(dataset.NewDatasetService(), nil)
	r := gin.New()
	r.GET("/api/v1/datasets/:dataset_id/ingestions", func(c *gin.Context) {
		c.Set("user", &entity.User{ID: "user-1"})
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user-1", "user-1"))
		h.ListIngestionLogs(c)
	})
	return r
}

func setupIngestionMessagesHandlerDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger(), TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.Document{}, &entity.PipelineOperationLog{}, &entity.IngestionTaskLog{}, &entity.User{}, &entity.UserTenant{}, &entity.Connector{}, &entity.Connector2Kb{}, &entity.SyncLogs{}); err != nil {
		t.Fatalf("migrate test schema: %v", err)
	}
	original := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = original })
	return db
}

func insertIngestionMessagesHandlerKB(t *testing.T, db *gorm.DB, id, userID string) {
	t.Helper()
	status := string(entity.StatusValid)
	if err := db.Create(&entity.UserTenant{
		ID:       "ut-owner-" + id,
		UserID:   userID,
		TenantID: userID,
		Role:     "owner",
		Status:   &status,
	}).Error; err != nil {
		t.Fatalf("insert tenant owner: %v", err)
	}
	if err := db.Create(&entity.Knowledgebase{
		ID:           id,
		TenantID:     userID,
		Name:         "messages",
		EmbdID:       "BAAI/bge-large-zh-v1.5@Builtin",
		CreatedBy:    userID,
		Permission:   string(entity.TenantPermissionMe),
		ParserID:     string(entity.ParserTypeNaive),
		ParserConfig: entity.JSONMap{},
		Status:       &status,
	}).Error; err != nil {
		t.Fatalf("insert knowledgebase: %v", err)
	}
	if err := db.Create(&entity.Document{
		ID: "doc-1", KbID: id, CreatedBy: userID, ParserID: "naive",
		ParserConfig: entity.JSONMap{}, SourceType: "local", Type: "text", Status: &status,
	}).Error; err != nil {
		t.Fatalf("insert document: %v", err)
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(db, userID, userID); err != nil {
		t.Fatalf("prepare ingestion permission fixture: %v", err)
	}
}
