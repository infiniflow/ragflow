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

const (
	listDatasetsTestKBID       = "123e4567e89b12d3a456426614174000"
	listDatasetsTestKBIDDashed = "123e4567-e89b-12d3-a456-426614174000"
	listDatasetsMissingKBID    = "223e4567e89b12d3a456426614174000"
)

func setupListDatasetsTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{
		Logger:         testutil.NewDBLogger(),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}

	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.User{}, &entity.UserTenant{}, &entity.Tenant{}); err != nil {
		t.Fatalf("failed to migrate test schema: %v", err)
	}

	origDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = origDB })

	return db
}

func insertListDatasetsTestKB(t *testing.T, id, tenantID, name string) {
	t.Helper()

	status := string(entity.StatusValid)
	if err := dao.DB.Where("user_id = ? AND tenant_id = ?", tenantID, tenantID).FirstOrCreate(&entity.UserTenant{
		ID:       "ut-" + tenantID,
		UserID:   tenantID,
		TenantID: tenantID,
		Role:     "owner",
		Status:   &status,
	}).Error; err != nil {
		t.Fatalf("insert tenant owner: %v", err)
	}
	kb := &entity.Knowledgebase{
		ID:           id,
		TenantID:     tenantID,
		Name:         name,
		EmbdID:       "BAAI/bge-large-zh-v1.5@Builtin",
		CreatedBy:    tenantID,
		Permission:   string(entity.TenantPermissionMe),
		ParserID:     string(entity.ParserTypeNaive),
		ParserConfig: entity.JSONMap{"chunk_token_num": float64(128)},
		Status:       &status,
	}
	if err := dao.DB.Create(kb).Error; err != nil {
		t.Fatalf("insert test kb: %v", err)
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(dao.DB, tenantID, tenantID); err != nil {
		t.Fatalf("prepare dataset list permission fixture: %v", err)
	}
}

func newListDatasetsTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	h := NewDatasetsHandler(dataset.NewDatasetService(), nil)
	r := gin.New()
	r.GET("/api/v1/datasets", func(c *gin.Context) {
		c.Set("user", &entity.User{ID: "user-1"})
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user-1", "user-1"))
		h.ListDatasets(c)
	})
	return r
}

type listDatasetsTestResponse struct {
	Code    int                      `json:"code"`
	Data    []map[string]interface{} `json:"data"`
	Message string                   `json:"message"`
	Total   int64                    `json:"total"`
}

func getListDatasets(t *testing.T, r *gin.Engine, rawQuery string) listDatasetsTestResponse {
	t.Helper()

	resp := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/datasets?"+rawQuery, nil)
	r.ServeHTTP(resp, req)

	if resp.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", resp.Code, resp.Body.String())
	}

	var body listDatasetsTestResponse
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal response: %v body=%s", err, resp.Body.String())
	}
	return body
}

func TestDatasetsHandlerListDatasetsFiltersByIDs(t *testing.T) {
	setupListDatasetsTestDB(t)
	insertListDatasetsTestKB(t, listDatasetsTestKBID, "user-1", "Alpha")

	body := getListDatasets(t, newListDatasetsTestRouter(),
		fmt.Sprintf("ids=%s&page_size=1", listDatasetsTestKBIDDashed))

	if body.Code != int(common.CodeSuccess) {
		t.Fatalf("code=%d message=%q", body.Code, body.Message)
	}
	if body.Total != 1 || len(body.Data) != 1 {
		t.Fatalf("expected exactly one dataset, got total=%d len=%d", body.Total, len(body.Data))
	}
	if body.Data[0]["id"] != listDatasetsTestKBID {
		t.Fatalf("expected dataset id %q, got %#v", listDatasetsTestKBID, body.Data[0]["id"])
	}
}

func TestDatasetsHandlerListDatasetsFiltersMissingIDs(t *testing.T) {
	setupListDatasetsTestDB(t)
	insertListDatasetsTestKB(t, listDatasetsTestKBID, "user-1", "Alpha")

	body := getListDatasets(t, newListDatasetsTestRouter(),
		fmt.Sprintf("ids=%s,%s&page_size=2", listDatasetsTestKBID, listDatasetsMissingKBID))

	if body.Code != int(common.CodeSuccess) {
		t.Fatalf("code=%d message=%q", body.Code, body.Message)
	}
	if body.Total != 1 || len(body.Data) != 1 {
		t.Fatalf("expected exactly one dataset, got total=%d len=%d", body.Total, len(body.Data))
	}
	if body.Data[0]["id"] != listDatasetsTestKBID {
		t.Fatalf("expected dataset id %q, got %#v", listDatasetsTestKBID, body.Data[0]["id"])
	}
}

func TestDatasetsHandlerListDatasetsRejectsInvalidIDInIDs(t *testing.T) {
	setupListDatasetsTestDB(t)

	body := getListDatasets(t, newListDatasetsTestRouter(), "ids=not-a-uuid")

	if body.Code != int(common.CodeArgumentError) {
		t.Fatalf("code=%d want=%d", body.Code, common.CodeArgumentError)
	}
	if body.Message != "Invalid UUID format" {
		t.Fatalf("message=%q want=%q", body.Message, "Invalid UUID format")
	}
}

func TestDatasetsHandlerListDatasetsRejectsDuplicateIDs(t *testing.T) {
	setupListDatasetsTestDB(t)

	rawQuery := fmt.Sprintf("ids=%s,%s", listDatasetsTestKBIDDashed, listDatasetsTestKBIDDashed)
	body := getListDatasets(t, newListDatasetsTestRouter(), rawQuery)

	if body.Code != int(common.CodeArgumentError) {
		t.Fatalf("code=%d want=%d", body.Code, common.CodeArgumentError)
	}
	expected := fmt.Sprintf("duplicate ids: '%s'", listDatasetsTestKBID)
	if body.Message != expected {
		t.Fatalf("message=%q want=%q", body.Message, expected)
	}
}

// `sort` is a query key like any other on this endpoint, and the key gate runs
// before the ordering is read, so the gate has to know the name.
func TestDatasetsHandlerListDatasetsAcceptsSort(t *testing.T) {
	setupListDatasetsTestDB(t)
	insertListDatasetsTestKB(t, listDatasetsTestKBID, "user-1", "Alpha")

	body := getListDatasets(t, newListDatasetsTestRouter(), "sort=update_time:asc")

	if body.Code != int(common.CodeSuccess) {
		t.Fatalf("code=%d message=%q", body.Code, body.Message)
	}
	if body.Total != 1 {
		t.Fatalf("expected the dataset to be listed, got total=%d", body.Total)
	}
}

// A request `sort` can order is not rejected for the spelling of an `orderby` or
// `desc` that will not be read, while the same values without `sort` still are.
func TestDatasetsHandlerListDatasetsLegacyOrderingValidation(t *testing.T) {
	cases := []struct {
		name     string
		rawQuery string
		wantCode common.ErrorCode
		wantMsg  string
	}{
		{
			name:     "an unrecognised orderby alone is rejected",
			rawQuery: "orderby=nonsense",
			wantCode: common.CodeArgumentError,
			wantMsg:  "Input should be 'create_time' or 'update_time'",
		},
		{
			name:     "an unparseable desc alone is rejected",
			rawQuery: "desc=maybe",
			wantCode: common.CodeArgumentError,
			wantMsg:  "Input should be a valid boolean, unable to interpret input",
		},
		{
			name:     "sort carries an unrecognised orderby",
			rawQuery: "sort=update_time:asc&orderby=nonsense",
			wantCode: common.CodeSuccess,
		},
		{
			name:     "sort carries an unparseable desc",
			rawQuery: "sort=update_time:asc&desc=maybe",
			wantCode: common.CodeSuccess,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupListDatasetsTestDB(t)
			insertListDatasetsTestKB(t, listDatasetsTestKBID, "user-1", "Alpha")

			body := getListDatasets(t, newListDatasetsTestRouter(), tc.rawQuery)

			if body.Code != int(tc.wantCode) {
				t.Fatalf("code=%d want=%d message=%q", body.Code, tc.wantCode, body.Message)
			}
			if tc.wantMsg != "" && body.Message != tc.wantMsg {
				t.Fatalf("message=%q want=%q", body.Message, tc.wantMsg)
			}
		})
	}
}

var listDatasetsParsingStatusFields = []string{"unstart_count", "running_count", "cancel_count", "done_count", "fail_count"}

// setupListDatasetsParsingStatusDB adds the document tables to the list
// fixture, including the legacy run column a database upgraded from the
// Python backend still carries.
func setupListDatasetsParsingStatusDB(t *testing.T) {
	t.Helper()

	setupListDatasetsTestDB(t)
	if err := dao.DB.AutoMigrate(&entity.Document{}, &entity.IngestionTask{}); err != nil {
		t.Fatalf("migrate document schema: %v", err)
	}
	if err := dao.DB.Exec("ALTER TABLE document ADD COLUMN run TEXT").Error; err != nil {
		t.Fatalf("add legacy run column: %v", err)
	}
}

// insertListDatasetsTestDocument adds a document to a dataset and, when status
// is not empty, the ingestion task that carries its parsing state.
func insertListDatasetsTestDocument(t *testing.T, kbID, docID, status string) {
	t.Helper()

	if err := dao.DB.Create(&entity.Document{ID: docID, KbID: kbID, ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatalf("insert document %s: %v", docID, err)
	}
	if status == "" {
		return
	}
	if err := dao.DB.Create(&entity.IngestionTask{ID: "task-" + docID, DocumentID: docID, DatasetID: kbID, Status: status}).Error; err != nil {
		t.Fatalf("insert ingestion task for %s: %v", docID, err)
	}
}

// insertListDatasetsLegacyDocument adds a document the Python backend wrote:
// its parse state lives in the run column and it has no ingestion task.
func insertListDatasetsLegacyDocument(t *testing.T, kbID, docID, run string) {
	t.Helper()

	insertListDatasetsTestDocument(t, kbID, docID, "")
	if err := dao.DB.Table("document").Where("id = ?", docID).UpdateColumn("run", run).Error; err != nil {
		t.Fatalf("set legacy run for %s: %v", docID, err)
	}
}

func TestDatasetsHandlerListDatasetsIncludesParsingStatus(t *testing.T) {
	const (
		otherKBID  = "223e4567e89b12d3a456426614174001"
		legacyKBID = "423e4567e89b12d3a456426614174000"
		emptyKBID  = "323e4567e89b12d3a456426614174000"
	)

	setupListDatasetsParsingStatusDB(t)
	insertListDatasetsTestKB(t, listDatasetsTestKBID, "user-1", "Alpha")
	insertListDatasetsTestKB(t, otherKBID, "user-1", "Beta")
	insertListDatasetsTestKB(t, legacyKBID, "user-1", "Legacy")
	insertListDatasetsTestKB(t, emptyKBID, "user-1", "Empty")

	insertListDatasetsTestDocument(t, listDatasetsTestKBID, "doc-unstarted", "")
	insertListDatasetsTestDocument(t, listDatasetsTestKBID, "doc-running", common.RUNNING)
	insertListDatasetsTestDocument(t, listDatasetsTestKBID, "doc-stopped", common.STOPPED)
	insertListDatasetsTestDocument(t, listDatasetsTestKBID, "doc-done-1", common.COMPLETED)
	insertListDatasetsTestDocument(t, listDatasetsTestKBID, "doc-done-2", common.COMPLETED)
	insertListDatasetsTestDocument(t, listDatasetsTestKBID, "doc-failed", common.FAILED)

	insertListDatasetsTestDocument(t, otherKBID, "doc-other-failed-1", common.FAILED)
	insertListDatasetsTestDocument(t, otherKBID, "doc-other-failed-2", common.FAILED)
	insertListDatasetsTestDocument(t, otherKBID, "doc-other-scheduled", common.SCHEDULED)
	insertListDatasetsTestDocument(t, otherKBID, "doc-other-stopping", common.STOPPING)

	// The document list shows these as COMPLETED, COMPLETED, FAILED, STOPPED,
	// FAILED (interrupted parse without a task) and UNSTART.
	insertListDatasetsLegacyDocument(t, legacyKBID, "doc-legacy-done-1", "3")
	insertListDatasetsLegacyDocument(t, legacyKBID, "doc-legacy-done-2", "3")
	insertListDatasetsLegacyDocument(t, legacyKBID, "doc-legacy-failed", "4")
	insertListDatasetsLegacyDocument(t, legacyKBID, "doc-legacy-stopped", "2")
	insertListDatasetsLegacyDocument(t, legacyKBID, "doc-legacy-running", "1")
	insertListDatasetsLegacyDocument(t, legacyKBID, "doc-legacy-unstarted", "0")

	body := getListDatasets(t, newListDatasetsTestRouter(), "include_parsing_status=true")

	if body.Code != int(common.CodeSuccess) {
		t.Fatalf("code=%d message=%q", body.Code, body.Message)
	}
	want := map[string]map[string]float64{
		listDatasetsTestKBID: {"unstart_count": 1, "running_count": 1, "cancel_count": 1, "done_count": 2, "fail_count": 1},
		otherKBID:            {"unstart_count": 1, "running_count": 1, "cancel_count": 0, "done_count": 0, "fail_count": 2},
		legacyKBID:           {"unstart_count": 1, "running_count": 0, "cancel_count": 1, "done_count": 2, "fail_count": 2},
		emptyKBID:            {"unstart_count": 0, "running_count": 0, "cancel_count": 0, "done_count": 0, "fail_count": 0},
	}
	if len(body.Data) != len(want) {
		t.Fatalf("expected %d datasets, got %d", len(want), len(body.Data))
	}
	for _, item := range body.Data {
		id, _ := item["id"].(string)
		wantCounts, ok := want[id]
		if !ok {
			t.Fatalf("unexpected dataset %q", id)
		}
		for _, field := range listDatasetsParsingStatusFields {
			if got, ok := item[field].(float64); !ok || got != wantCounts[field] {
				t.Errorf("dataset %s: %s=%#v, want %v", id, field, item[field], wantCounts[field])
			}
		}
	}
}

// The counts are opt-in: an omitted or false flag keeps the plain dataset
// record, and a value that is not a boolean is rejected like `desc`.
func TestDatasetsHandlerListDatasetsParsingStatusFlag(t *testing.T) {
	cases := []struct {
		name       string
		rawQuery   string
		wantCode   common.ErrorCode
		wantCounts bool
	}{
		{name: "omitted", rawQuery: "", wantCode: common.CodeSuccess},
		{name: "false", rawQuery: "include_parsing_status=false", wantCode: common.CodeSuccess},
		{name: "capitalised False", rawQuery: "include_parsing_status=False", wantCode: common.CodeSuccess},
		{name: "zero", rawQuery: "include_parsing_status=0", wantCode: common.CodeSuccess},
		{name: "one", rawQuery: "include_parsing_status=1", wantCode: common.CodeSuccess, wantCounts: true},
		{name: "capitalised True", rawQuery: "include_parsing_status=True", wantCode: common.CodeSuccess, wantCounts: true},
		{name: "not a boolean", rawQuery: "include_parsing_status=maybe", wantCode: common.CodeArgumentError},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupListDatasetsParsingStatusDB(t)
			insertListDatasetsTestKB(t, listDatasetsTestKBID, "user-1", "Alpha")
			insertListDatasetsTestDocument(t, listDatasetsTestKBID, "doc-done", common.COMPLETED)

			body := getListDatasets(t, newListDatasetsTestRouter(), tc.rawQuery)

			if body.Code != int(tc.wantCode) {
				t.Fatalf("code=%d want=%d message=%q", body.Code, tc.wantCode, body.Message)
			}
			if tc.wantCode != common.CodeSuccess {
				return
			}
			if len(body.Data) != 1 {
				t.Fatalf("expected one dataset, got %d", len(body.Data))
			}
			for _, field := range listDatasetsParsingStatusFields {
				_, present := body.Data[0][field]
				if present != tc.wantCounts {
					t.Errorf("%s present=%v, want %v", field, present, tc.wantCounts)
				}
			}
			if tc.wantCounts && body.Data[0]["done_count"] != float64(1) {
				t.Errorf("done_count=%#v, want 1", body.Data[0]["done_count"])
			}
		})
	}
}
