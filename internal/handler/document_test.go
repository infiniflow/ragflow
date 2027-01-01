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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/license"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/service"
	dataset "ragflow/internal/service/dataset"
	"ragflow/internal/service/document"
	"ragflow/internal/testutil"
)

func TestParseMetadataUpdatesPreservesTypeAndMatch(t *testing.T) {
	var body map[string]any
	if err := json.Unmarshal([]byte(`{"updates":[
		{"key":"score","value":"42","value_type":"number"},
		{"key":"tags","value":"new","match":"old","value_type":"list"}
	]}`), &body); err != nil {
		t.Fatal(err)
	}
	updates, errMsg := parseMetadataUpdates(body["updates"])
	want := []document.MetadataUpdate{
		{Key: "score", Value: "42", ValueType: "number"},
		{Key: "tags", Value: "new", Match: "old", ValueType: "list"},
	}
	if errMsg != "" || !reflect.DeepEqual(updates, want) {
		t.Fatalf("updates = %#v, error = %q, want %#v", updates, errMsg, want)
	}
}

func TestParseMetadataUpdatesAcceptsNullButRequiresTheKey(t *testing.T) {
	// An explicit null clears the field, so it must parse as a nil value; a
	// missing "value" is a malformed update and is refused here, before the
	// service would read both as the same clear.
	var body map[string]any
	if err := json.Unmarshal([]byte(`{"updates":[{"key":"author","value":null}]}`), &body); err != nil {
		t.Fatal(err)
	}
	updates, errMsg := parseMetadataUpdates(body["updates"])
	if errMsg != "" || len(updates) != 1 || updates[0].Key != "author" || updates[0].Value != nil {
		t.Fatalf("updates = %#v, error = %q, want a nil value on author", updates, errMsg)
	}

	var missing map[string]any
	if err := json.Unmarshal([]byte(`{"updates":[{"key":"author"}]}`), &missing); err != nil {
		t.Fatal(err)
	}
	_, errMsg = parseMetadataUpdates(missing["updates"])
	if !strings.Contains(errMsg, `send "value": null`) {
		t.Fatalf("error = %q, want it to name how to clear a field", errMsg)
	}
}

func TestParseMetadataDeletesPreservesValue(t *testing.T) {
	var body map[string]any
	if err := json.Unmarshal([]byte(`{"deletes":[
		{"key":"tags","value":"a"},
		{"key":"status"}
	]}`), &body); err != nil {
		t.Fatal(err)
	}
	deletes, errMsg := parseMetadataDeletes(body["deletes"])
	want := []document.MetadataDelete{
		{Key: "tags", Value: "a"},
		{Key: "status"},
	}
	if errMsg != "" || !reflect.DeepEqual(deletes, want) {
		t.Fatalf("deletes = %#v, error = %q, want %#v", deletes, errMsg, want)
	}
}

func TestParseMetadataSelectorDocumentIDs(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantIDs []string
		wantErr string
	}{
		{name: "missing selector", body: `{}`},
		{name: "missing IDs", body: `{"selector":{}}`},
		{name: "null IDs", body: `{"selector":{"document_ids":null}}`},
		{name: "empty IDs", body: `{"selector":{"document_ids":[]}}`},
		{name: "string IDs", body: `{"selector":{"document_ids":["doc-1","doc-2"]}}`, wantIDs: []string{"doc-1", "doc-2"}},
		{name: "non-list IDs", body: `{"selector":{"document_ids":"doc-1"}}`, wantErr: "document_ids must be a list."},
		{name: "numeric ID", body: `{"selector":{"document_ids":[123]}}`, wantErr: "document_ids must contain only strings."},
		{name: "boolean ID", body: `{"selector":{"document_ids":[true]}}`, wantErr: "document_ids must contain only strings."},
		{name: "null ID", body: `{"selector":{"document_ids":[null]}}`, wantErr: "document_ids must contain only strings."},
		{name: "object ID", body: `{"selector":{"document_ids":[{}]}}`, wantErr: "document_ids must contain only strings."},
		{name: "array ID", body: `{"selector":{"document_ids":[[]]}}`, wantErr: "document_ids must contain only strings."},
		{name: "mixed IDs", body: `{"selector":{"document_ids":["doc-1",123]}}`, wantErr: "document_ids must contain only strings."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body map[string]interface{}
			if err := json.Unmarshal([]byte(tt.body), &body); err != nil {
				t.Fatal(err)
			}
			selector, errMsg := parseMetadataSelector(body["selector"])
			if errMsg != tt.wantErr {
				t.Fatalf("error = %q, want %q", errMsg, tt.wantErr)
			}
			if tt.wantErr != "" {
				if selector != nil {
					t.Fatalf("selector = %#v, want nil", selector)
				}
				return
			}
			if selector == nil || !reflect.DeepEqual(selector.DocumentIDs, tt.wantIDs) {
				t.Fatalf("selector = %#v, want IDs %v", selector, tt.wantIDs)
			}
		})
	}
}

func TestDocumentMetadataBatchRejectsNonStringIDs(t *testing.T) {
	setupDocumentPermissionDB(t, true)
	h := &DocumentHandler{
		datasetService: dataset.NewDatasetService(),
	}
	tests := []struct {
		method  string
		path    string
		handler gin.HandlerFunc
	}{
		{http.MethodPost, "/api/v1/datasets/kb-owner/metadata/update", h.MetadataBatchUpdate},
		{http.MethodPatch, "/api/v1/datasets/kb-owner/documents/metadatas", h.UpdateDocumentMetadatas},
	}
	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			c, w := setupGinContextWithUser(tt.method, tt.path, `{"selector":{"document_ids":[123]}}`)
			c.Params = gin.Params{{Key: "dataset_id", Value: "kb-owner"}}
			setGinContextSubject(c, "user-1", "tenant-owner")
			tt.handler(c)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
			}
			var resp struct {
				Code    common.ErrorCode `json:"code"`
				Message string           `json:"message"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if resp.Code != common.CodeDataError || resp.Message != "document_ids must contain only strings." {
				t.Fatalf("unexpected response: %s", w.Body.String())
			}
		})
	}
}

// fakeDocumentService implements documentServiceIface for handler tests.
type fakeDocumentService struct {
	deleted                int
	err                    error
	downloadErr            error
	doc                    *document.DocumentResponse
	docErr                 error
	updateCalled           bool
	updatedID              string
	updateCode             common.ErrorCode
	updateErr              error
	deleteCalled           bool
	deletedID              string
	stopResult             map[string]interface{}
	stopErr                error
	stopIngestionTasks     []*entity.IngestionTask
	stopIngestionTaskErr   error
	removeIngestionTasks   []map[string]string
	removeIngestionTaskErr error
	thumbnails             map[string]string
	thumbnailErr           error
	thumbnailUserID        string
	thumbnailDocIDs        []string
	metadataSummary        map[string]interface{}
	metadataErr            error
	metadataKBID           string
	metadataDocIDs         []string
	metadataByIDsCalls     int
	metadataByIDsKBID      string
	metadataByIDsDocIDs    []string
	metadataByIDsResult    map[string]map[string]interface{}
	metadataByIDsErr       error
	metadataSingleCalls    int
	batchMetaCalled        bool
	batchMetaDatasetID     string
	batchMetaSelector      *document.MetadataSelector
	batchMetaUpdates       []document.MetadataUpdate
	batchMetaDeletes       []document.MetadataDelete
	updateDatasetDocCalled bool
	updateDatasetDocReq    *document.UpdateDatasetDocumentRequest
	uploadLocalData        []map[string]interface{}
	uploadLocalStatus      string
	uploadLocalErrs        []string
	uploadLocalKB          *entity.Knowledgebase
	uploadLocalPath        string
	uploadOverride         map[string]interface{}
	uploadWebData          map[string]interface{}
	uploadWebCalled        bool
	ingestCode             common.ErrorCode
	ingestErr              error
	ingestUserID           string
	ingestReq              *document.IngestDocumentRequest
	listOpts               dao.DocumentListOptions
	filterOpts             dao.DocumentListOptions
	filterResult           map[string]interface{}
	filterTotal            int64
	listIDs                []string
	documentList           []*entity.DocumentListItem
	documentListTotal      int64
	metadataByKBs          map[string]interface{}
	conditionDatasetID     string
	condition              map[string]interface{}
	conditionIDs           []string
	conditionErr           error
	hasActiveTasks         bool
	hasActiveTasksErr      error
	resyncCalled           bool
	resyncDatasetID        string
	resyncResult           *document.ResyncDatasetResponse
	resyncCode             common.ErrorCode
	resyncErr              error
	imageData              []byte
	imageErr               error
	imageUserID            string
	imageID                string
	imageDocumentID        string
	imageChunkID           string

	cancelAllCalled      bool
	cancelAllDataset     string
	cancelAllRunStatuses []string
	stopAllResult        map[string]interface{}
	stopAllErr           error
}

type documentDAOListService struct {
	*fakeDocumentService
}

func (documentDAOListService) ListDocumentsByDatasetIDWithOptions(ctx context.Context, opts dao.DocumentListOptions, _, _ int) ([]*entity.DocumentListItem, int64, error) {
	return dao.NewDocumentDAO().ListByKBIDWithOptions(ctx, dao.DB, opts)
}

func TestMapDocumentListItemIncludesLatestIngestionEvent(t *testing.T) {
	event := &service.IngestionEventItem{ID: 42, EventType: dao.EventTypeMessage, Message: "queued"}
	item := mapDocumentListItem(&entity.DocumentListItem{ID: "doc-1", KbID: "kb-1"}, map[string]interface{}{}, event)
	got, ok := item["latest_ingestion_event"].(*service.IngestionEventItem)
	if !ok || got != event {
		t.Fatalf("latest_ingestion_event = %#v, want original event", item["latest_ingestion_event"])
	}
}

func (f *fakeDocumentService) Ingest(ctx context.Context, req *document.IngestDocumentRequest) (common.ErrorCode, error) {
	f.ingestUserID = permission.UserIDFromContext(ctx)
	f.ingestReq = req
	if f.ingestCode != 0 || f.ingestErr != nil {
		return f.ingestCode, f.ingestErr
	}
	return common.CodeSuccess, nil
}

const uploadTestDatasetID = "123e4567-e89b-12d3-a456-426614174000"

func (f *fakeDocumentService) UpdateDatasetDocument(ctx context.Context, datasetID, documentID string, req *document.UpdateDatasetDocumentRequest, present map[string]bool) (*document.UpdateDatasetDocumentResponse, common.ErrorCode, error) {
	f.updateDatasetDocCalled = true
	f.updateDatasetDocReq = req
	return nil, common.CodeSuccess, nil
}
func (f *fakeDocumentService) BatchUpdateDocumentMetadatas(ctx context.Context, datasetID string, selector *document.MetadataSelector, updates []document.MetadataUpdate, deletes []document.MetadataDelete) (*document.BatchUpdateMetadatasResponse, common.ErrorCode, error) {
	f.batchMetaCalled = true
	f.batchMetaDatasetID = datasetID
	f.batchMetaSelector = selector
	f.batchMetaUpdates = updates
	f.batchMetaDeletes = deletes
	return &document.BatchUpdateMetadatasResponse{Updated: len(updates), MatchedDocs: len(updates)}, common.CodeSuccess, nil
}

func (f *fakeDocumentService) GetDocumentArtifact(ctx context.Context, filename string) (*document.ArtifactResponse, error) {
	if filename == "error.txt" {
		return nil, document.ErrArtifactNotFound
	}
	if filename == "unexpected.txt" {
		return nil, fmt.Errorf("unexpected error")
	}
	return &document.ArtifactResponse{
		Data:            []byte("artifact content"),
		ContentType:     "text/plain",
		SafeFilename:    "safe.txt",
		ForceAttachment: false,
	}, nil
}
func (f *fakeDocumentService) GetDocumentPreview(ctx context.Context, docID string) (*document.DocumentPreview, error) {
	if docID == "not-found" {
		return nil, document.ErrPreviewDocumentNotFound
	}
	if docID == "empty-file" {
		return nil, document.ErrPreviewFileEmpty
	}
	if docID == "storage-error" {
		return nil, fmt.Errorf("read document object b/k: connection refused")
	}
	return &document.DocumentPreview{
		Data:        []byte("preview content"),
		ContentType: "text/plain",
		FileName:    "preview.txt",
	}, nil
}
func (f *fakeDocumentService) DownloadDocument(ctx context.Context, datasetID, docID string) (*document.DownloadDocumentResp, error) {
	if f.downloadErr != nil {
		return nil, f.downloadErr
	}
	if docID == "not-found" {
		return nil, document.ErrDocumentNotFound
	}
	return &document.DownloadDocumentResp{
		Data:        []byte("document data"),
		ContentType: "application/pdf",
		FileName:    "doc.pdf",
	}, nil
}
func (f *fakeDocumentService) GetDocumentByID(ctx context.Context, id string) (*document.DocumentResponse, error) {
	if f.docErr != nil {
		return nil, f.docErr
	}
	if f.doc != nil {
		return f.doc, nil
	}
	return nil, gorm.ErrRecordNotFound
}
func (f *fakeDocumentService) UpdateDocument(ctx context.Context, id string, req *document.UpdateDocumentRequest) (common.ErrorCode, error) {
	f.updateCalled = true
	f.updatedID = id
	return f.updateCode, f.updateErr
}
func (f *fakeDocumentService) DeleteDocument(ctx context.Context, id string) error {
	f.deleteCalled = true
	f.deletedID = id
	return nil
}
func (f *fakeDocumentService) DeleteDocuments(ctx context.Context, ids []string, deleteAll bool, datasetID string) (int, error) {
	return f.deleted, f.err
}
func (f *fakeDocumentService) ParseDocuments(ctx context.Context, datasetID string, docIDs []string) ([]*service.ParseDocumentResponse, error) {
	return nil, nil
}
func (f *fakeDocumentService) StopParseDocuments(ctx context.Context, datasetID string, docIDs []string) (map[string]interface{}, error) {
	return f.stopResult, f.stopErr
}

func (f *fakeDocumentService) StopParseDocumentsAll(ctx context.Context, datasetID string, runStatuses []string) (map[string]interface{}, error) {
	f.cancelAllCalled = true
	f.cancelAllDataset = datasetID
	f.cancelAllRunStatuses = runStatuses
	if f.stopAllErr != nil {
		return nil, f.stopAllErr
	}
	if f.stopAllResult == nil {
		return map[string]interface{}{"success_count": 0}, nil
	}
	return f.stopAllResult, nil
}
func (f *fakeDocumentService) ListDocuments(ctx context.Context, page, pageSize int) ([]*document.DocumentResponse, int64, error) {
	return nil, 0, nil
}
func (f *fakeDocumentService) ListDocumentsByDatasetID(ctx context.Context, kbID, keywords string, page, pageSize int) ([]*entity.DocumentListItem, int64, error) {
	return nil, 0, nil
}
func (f *fakeDocumentService) ListSourceDirectories(ctx context.Context, kbID, parentPath string, _ *permission.QueryScope) ([]document.SourceDirectory, error) {
	return nil, f.err
}

func (f *fakeDocumentService) ListDocumentsByDatasetIDWithOptions(ctx context.Context, opts dao.DocumentListOptions, page, pageSize int) ([]*entity.DocumentListItem, int64, error) {
	f.listOpts = opts
	return f.documentList, f.documentListTotal, nil
}
func (f *fakeDocumentService) ListDocumentIDsByDatasetIDWithOptions(ctx context.Context, opts dao.DocumentListOptions) ([]string, error) {
	f.listOpts = opts
	return slices.DeleteFunc(slices.Clone(f.listIDs), func(id string) bool {
		return opts.DocIDFilterApplied && !slices.Contains(opts.DocIDs, id)
	}), nil
}
func (f *fakeDocumentService) GetDocumentFiltersByDatasetID(ctx context.Context, opts dao.DocumentListOptions) (map[string]interface{}, int64, error) {
	f.filterOpts = opts
	if f.filterResult != nil {
		return f.filterResult, f.filterTotal, nil
	}
	return map[string]interface{}{}, 0, nil
}
func (f *fakeDocumentService) FilterDocumentIDsByMetadataCondition(ctx context.Context, datasetID string, condition map[string]interface{}) ([]string, common.ErrorCode, error) {
	f.conditionDatasetID, f.condition = datasetID, condition
	return f.conditionIDs, common.CodeSuccess, f.conditionErr
}
func (f *fakeDocumentService) GetMetadataByKBs(ctx context.Context, kbIDs []string) (map[string]interface{}, error) {
	if f.metadataByKBs != nil {
		return f.metadataByKBs, nil
	}
	return map[string]interface{}{}, nil
}
func (f *fakeDocumentService) BatchUpdateDocumentStatus(ctx context.Context, datasetID, status string, documentIDs []string) (map[string]interface{}, common.ErrorCode, error) {
	return map[string]interface{}{}, common.CodeSuccess, nil
}
func (f *fakeDocumentService) GetThumbnails(ctx context.Context, docIDs []string) (map[string]string, error) {
	f.thumbnailUserID = permission.UserIDFromContext(ctx)
	f.thumbnailDocIDs = append([]string(nil), docIDs...)
	return f.thumbnails, f.thumbnailErr
}
func (f *fakeDocumentService) GetDocumentImage(ctx context.Context, imageID string) ([]byte, error) {
	f.imageUserID = permission.UserIDFromContext(ctx)
	f.imageID = imageID
	return f.imageData, f.imageErr
}
func (f *fakeDocumentService) GetDocumentImageForDocument(ctx context.Context, docID, imageID, chunkID string) ([]byte, error) {
	f.imageUserID = permission.UserIDFromContext(ctx)
	f.imageChunkID = chunkID
	f.imageDocumentID = docID
	f.imageID = imageID
	return f.imageData, f.imageErr
}
func (f *fakeDocumentService) GetDocumentThumbnail(ctx context.Context, docID string) ([]byte, error) {
	f.imageDocumentID = docID
	return f.imageData, f.imageErr
}
func (f *fakeDocumentService) GetDocumentsByAuthorID(ctx context.Context, authorID, page, pageSize int) ([]*document.DocumentResponse, int64, error) {
	return nil, 0, nil
}
func (f *fakeDocumentService) GetMetadataSummary(ctx context.Context, kbID string, docIDs []string) (map[string]interface{}, error) {
	f.metadataKBID = kbID
	f.metadataDocIDs = docIDs
	return f.metadataSummary, f.metadataErr
}
func (f *fakeDocumentService) HasActiveIngestionTasks(ctx context.Context, datasetID string) (bool, error) {
	return f.hasActiveTasks, f.hasActiveTasksErr
}

func (f *fakeDocumentService) ResyncDataset(ctx context.Context, datasetID string, req *document.ResyncDatasetRequest) (*document.ResyncDatasetResponse, common.ErrorCode, error) {
	f.resyncCalled = true
	f.resyncDatasetID = datasetID
	return f.resyncResult, f.resyncCode, f.resyncErr
}

func (f *fakeDocumentService) GetDocumentMetadataByID(ctx context.Context, docID string) (map[string]interface{}, error) {
	f.metadataSingleCalls++
	if f.metadataByIDsResult != nil {
		return f.metadataByIDsResult[docID], nil
	}
	return nil, nil
}
func (f *fakeDocumentService) GetDocumentMetadataByIDs(ctx context.Context, kbID string, docIDs []string) (map[string]map[string]interface{}, error) {
	f.metadataByIDsCalls++
	f.metadataByIDsKBID = kbID
	f.metadataByIDsDocIDs = append([]string(nil), docIDs...)
	return f.metadataByIDsResult, f.metadataByIDsErr
}
func (f *fakeDocumentService) UploadLocalDocuments(ctx context.Context, kb *entity.Knowledgebase, files []*multipart.FileHeader, parentPath string, parserConfigOverride map[string]interface{}, status string) ([]map[string]interface{}, []string) {
	f.uploadLocalKB = kb
	f.uploadLocalPath = parentPath
	f.uploadOverride = parserConfigOverride
	f.uploadLocalStatus = status
	return f.uploadLocalData, f.uploadLocalErrs
}
func (f *fakeDocumentService) UploadWebDocument(ctx context.Context, kb *entity.Knowledgebase, name, url string) (map[string]interface{}, common.ErrorCode, error) {
	f.uploadWebCalled = true
	if f.uploadWebData != nil {
		return f.uploadWebData, common.CodeSuccess, nil
	}
	return nil, common.CodeServerError, fmt.Errorf("not implemented")
}
func (f *fakeDocumentService) UploadEmptyDocument(ctx context.Context, kb *entity.Knowledgebase, name string) (map[string]interface{}, common.ErrorCode, error) {
	return nil, common.CodeServerError, fmt.Errorf("not implemented")
}

func (f *fakeDocumentService) ListIngestionTasks(ctx context.Context, datasetID *string, page, pageSize int) ([]*entity.IngestionTask, error) {
	return nil, nil
}
func (f *fakeDocumentService) IngestDocuments(ctx context.Context, datasetID string, docIDs []string) ([]*service.ParseDocumentResponse, error) {
	return nil, nil
}
func (f *fakeDocumentService) StopIngestionTasks(ctx context.Context, tasks []string) ([]*entity.IngestionTask, error) {
	return f.stopIngestionTasks, f.stopIngestionTaskErr
}
func (f *fakeDocumentService) RemoveIngestionTasks(ctx context.Context, tasks []string) ([]map[string]string, error) {
	return f.removeIngestionTasks, f.removeIngestionTaskErr
}

func setupGinContextWithUser(method, path, body string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	setGinContextSubject(c, "user-1", "user-1")
	c.Set("user", &entity.User{ID: "user-1"})
	c.Set("user_id", "user-1")
	return c, w
}

func setupGinContextWithUserInTenant(method, path, body, userID, tenantID string) (*gin.Context, *httptest.ResponseRecorder) {
	c, w := setupGinContextWithUser(method, path, body)
	setGinContextSubject(c, userID, tenantID)
	return c, w
}

func setupHandlerAccessContext(method, path, body string) (*gin.Context, *httptest.ResponseRecorder) {
	c, w := setupGinContextWithUser(method, path, body)
	setGinContextSubject(c, "user-1", "tenant-1")
	return c, w
}

func setGinContextSubject(c *gin.Context, userID, tenantID string) {
	c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(),
		userID, tenantID,
	))
}

func setupDocumentPermissionDB(t *testing.T, accessible bool) {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger:         testutil.NewDBLogger(),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&entity.User{},
		&entity.Knowledgebase{},
		&entity.UserTenant{},
		&entity.Document{},
		&entity.File{},
		&entity.File2Document{},
		&entity.UserCanvas{},
		&entity.IngestionTask{},
	); err != nil {
		t.Fatalf("failed to migrate permission tables: %v", err)
	}
	if err := db.Create(&entity.Knowledgebase{
		ID:         "kb-owner",
		TenantID:   "tenant-owner",
		Name:       "owner-kb",
		EmbdID:     "embd-1",
		CreatedBy:  "owner-user",
		Permission: string(entity.TenantPermissionTeam),
		Status:     sptr(string(entity.StatusValid)),
	}).Error; err != nil {
		t.Fatalf("insert knowledgebase: %v", err)
	}
	if err := db.Create(&entity.Document{
		ID: "doc-1", KbID: "kb-owner", ParserID: "naive", ParserConfig: entity.JSONMap{},
		CreatedBy: "owner-user", Name: sptr("doc-1.pdf"), Type: "pdf", Suffix: "pdf", Status: sptr(string(entity.StatusValid)),
	}).Error; err != nil {
		t.Fatalf("insert document: %v", err)
	}
	if err := db.Create(&entity.File{
		ID: "file-doc-1", TenantID: "tenant-owner", CreatedBy: "owner-user", Name: "doc-1.pdf", Type: "file",
	}).Error; err != nil {
		t.Fatalf("insert document file: %v", err)
	}
	if err := db.Create(&entity.File2Document{
		ID: "link-doc-1", FileID: sptr("file-doc-1"), DocumentID: sptr("doc-1"),
	}).Error; err != nil {
		t.Fatalf("link document file: %v", err)
	}
	if err := db.Create(&entity.UserTenant{
		ID:       "ut-owner",
		UserID:   "owner-user",
		TenantID: "tenant-owner",
		Role:     "owner",
		Status:   sptr(string(entity.StatusValid)),
	}).Error; err != nil {
		t.Fatalf("insert tenant owner: %v", err)
	}
	if accessible {
		if err := db.Create(&entity.UserTenant{
			ID:       "ut-user-1",
			UserID:   "user-1",
			TenantID: "tenant-owner",
			Role:     "normal",
			Status:   sptr(string(entity.StatusValid)),
		}).Error; err != nil {
			t.Fatalf("insert user_tenant: %v", err)
		}
	}
	members := []string{"owner-user"}
	if accessible {
		members = append(members, "user-1")
	} else if err := db.Create(&entity.User{ID: "user-1", Nickname: "user-1", Email: "user-1@test.local"}).Error; err != nil {
		t.Fatalf("insert non-member user: %v", err)
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "tenant-owner", members...); err != nil {
		t.Fatalf("prepare document permission fixture: %v", err)
	}
	if accessible {
		if err := testsupport.GrantTestResourcePermission(db, "tenant-owner", "document", "doc-1", "user-1", "read", "write", "manage"); err != nil {
			t.Fatalf("grant document access: %v", err)
		}
	}

	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })
}

func TestDocumentListOwnershipErrorIgnoresPermissionFilter(t *testing.T) {
	setupDocumentPermissionDB(t, true)
	h := &DocumentHandler{
		documentService: documentDAOListService{&fakeDocumentService{}},
		datasetService:  dataset.NewDatasetService(),
	}
	c, _ := setupGinContextWithUser(http.MethodGet, "/api/v1/datasets/kb-owner/documents", "")
	setGinContextSubject(c, "user-1", "tenant-owner")
	readScope, err := documentReadAccessScope(c.Request.Context(), "kb-owner")
	if err != nil {
		t.Fatalf("documentReadAccessScope() error = %v", err)
	}
	assertDocumentListScopeCount(t, c.Request.Context(), dao.DocumentListOptions{
		KbID: "kb-owner", OrderBy: "create_time", Desc: true, Limit: 1, AccessScope: &readScope,
	}, 1)
	assertDocumentListScopeCount(t, c.Request.Context(), dao.DocumentListOptions{
		KbID: "kb-owner", OrderBy: "create_time", Desc: true, Limit: 1, AccessScope: &permission.QueryScope{},
	}, 0)

	tests := []struct {
		name string
		path string
		opts dao.DocumentListOptions
	}{
		{
			name: "id lookup",
			path: "/api/v1/datasets/kb-owner/documents?id=doc-1",
			opts: dao.DocumentListOptions{KbID: "kb-owner", DocIDs: []string{"doc-1"}, DocIDFilterApplied: true},
		},
		{
			name: "name lookup",
			path: "/api/v1/datasets/kb-owner/documents?name=doc-1.pdf",
			opts: dao.DocumentListOptions{KbID: "kb-owner", Name: "doc-1.pdf"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := setupGinContextWithUser(http.MethodGet, tt.path, "")
			setGinContextSubject(c, "user-1", "tenant-owner")
			deniedScope := permission.QueryScope{}
			tt.opts.AccessScope = &deniedScope

			ownershipError, err := h.documentListOwnershipError(c.Request.Context(), c, tt.opts)
			if err != nil {
				t.Fatalf("documentListOwnershipError() error = %v", err)
			}
			if ownershipError != "" {
				t.Fatalf("documentListOwnershipError() = %q, want empty for readable document excluded by a permission filter", ownershipError)
			}
		})
	}
}

func assertDocumentListScopeCount(t *testing.T, ctx context.Context, opts dao.DocumentListOptions, want int64) {
	t.Helper()
	_, total, err := dao.NewDocumentDAO().ListByKBIDWithOptions(ctx, dao.DB, opts)
	if err != nil {
		t.Fatalf("ListByKBIDWithOptions() error = %v", err)
	}
	if total != want {
		t.Fatalf("ListByKBIDWithOptions() total = %d, want %d", total, want)
	}
}

func TestDocumentReadHandlersForbidden(t *testing.T) {
	setupDocumentPermissionDB(t, false)
	fake := &fakeDocumentService{
		doc: &document.DocumentResponse{ID: "doc-1", KbID: "kb-owner"},
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}
	tests := []struct {
		name    string
		method  string
		path    string
		body    string
		params  gin.Params
		handler gin.HandlerFunc
		status  int
	}{
		{"document detail", http.MethodGet, "/api/v1/documents/doc-1", "", gin.Params{{Key: "id", Value: "doc-1"}}, h.GetDocumentByID, http.StatusOK},
		{"metadata summary", http.MethodGet, "/api/v1/datasets/kb-owner/metadata/summary?doc_ids=doc-1", "", gin.Params{{Key: "dataset_id", Value: "kb-owner"}}, h.MetadataSummaryByDataset, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, w := setupGinContextWithUser(tt.method, tt.path, tt.body)
			c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(),
				"user-1", "tenant-owner",
			))
			c.Params = tt.params
			tt.handler(c)
			if w.Code != tt.status {
				t.Fatalf("status = %d, want %d: %s", w.Code, tt.status, w.Body.String())
			}
			var resp struct {
				Code    common.ErrorCode `json:"code"`
				Message string           `json:"message"`
				Data    interface{}      `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if resp.Code != common.CodeForbidden || resp.Message != "Permission denied" || resp.Data != nil {
				t.Fatalf("unexpected response: %s", w.Body.String())
			}
			var responseFields map[string]json.RawMessage
			if err := json.Unmarshal(w.Body.Bytes(), &responseFields); err != nil {
				t.Fatal(err)
			}
			if _, ok := responseFields["data"]; ok {
				t.Fatalf("permission error response must omit absent data: %s", w.Body.String())
			}
			if fake.metadataKBID != "" {
				t.Fatal("GetMetadataSummary should not be called without dataset access")
			}
		})
	}
}

func TestDeleteDocumentHandler_NotAccessible(t *testing.T) {
	setupDocumentPermissionDB(t, false)

	fake := &fakeDocumentService{
		doc: &document.DocumentResponse{ID: "doc-1", KbID: "kb-owner"},
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupGinContextWithUser("DELETE", "/api/v1/documents/doc-1", "")
	c.Params = gin.Params{{Key: "id", Value: "doc-1"}}
	setGinContextSubject(c, "user-1", "tenant-owner")
	h.DeleteDocument(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["code"] != float64(common.CodeForbidden) {
		t.Fatalf("expected auth error, got %v", resp)
	}
	if resp["message"] != "Permission denied" {
		t.Fatalf("unexpected message: %v", resp["message"])
	}
	if fake.deleteCalled {
		t.Fatal("DeleteDocument should not be called without dataset access")
	}
}

func TestDeleteDocumentHandler_Accessible(t *testing.T) {
	setupDocumentPermissionDB(t, true)

	fake := &fakeDocumentService{
		doc: &document.DocumentResponse{ID: "doc-1", KbID: "kb-owner"},
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupGinContextWithUser("DELETE", "/api/v1/documents/doc-1", "")
	c.Params = gin.Params{{Key: "id", Value: "doc-1"}}
	setGinContextSubject(c, "user-1", "tenant-owner")
	h.DeleteDocument(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if !fake.deleteCalled {
		t.Fatal("DeleteDocument should be called with dataset access")
	}
	if fake.deletedID != "doc-1" {
		t.Fatalf("deleted id = %q, want doc-1", fake.deletedID)
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["message"] != "deleted successfully" {
		t.Fatalf("unexpected response: %v", resp)
	}
}

func TestUpdateDocumentHandler_NotAccessible(t *testing.T) {
	setupDocumentPermissionDB(t, false)

	fake := &fakeDocumentService{
		doc: &document.DocumentResponse{ID: "doc-1", KbID: "kb-owner"},
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupGinContextWithUser("PUT", "/api/v1/documents/doc-1", `{"name":"blocked"}`)
	c.Params = gin.Params{{Key: "id", Value: "doc-1"}}
	setGinContextSubject(c, "user-1", "tenant-owner")
	h.UpdateDocument(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["code"] != float64(common.CodeForbidden) {
		t.Fatalf("expected auth error, got %v", resp)
	}
	if resp["message"] != "Permission denied" {
		t.Fatalf("unexpected message: %v", resp["message"])
	}
	if fake.updateCalled {
		t.Fatal("UpdateDocument should not be called without dataset access")
	}
}

func TestUpdateDocumentHandler_Accessible(t *testing.T) {
	setupDocumentPermissionDB(t, true)

	fake := &fakeDocumentService{
		doc: &document.DocumentResponse{ID: "doc-1", KbID: "kb-owner"},
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupGinContextWithUser("PUT", "/api/v1/documents/doc-1", `{"name":"allowed"}`)
	c.Params = gin.Params{{Key: "id", Value: "doc-1"}}
	setGinContextSubject(c, "user-1", "tenant-owner")
	h.UpdateDocument(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if !fake.updateCalled {
		t.Fatal("UpdateDocument should be called with dataset access")
	}
	if fake.updatedID != "doc-1" {
		t.Fatalf("updated id = %q, want doc-1", fake.updatedID)
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["message"] != "updated successfully" {
		t.Fatalf("unexpected response: %v", resp)
	}
}

func TestUpdateDocumentHandler_ValidationError(t *testing.T) {
	setupDocumentPermissionDB(t, true)

	fake := &fakeDocumentService{
		doc:        &document.DocumentResponse{ID: "doc-1", KbID: "kb-owner"},
		updateCode: common.CodeDataError,
		updateErr:  errors.New("can't change `progress`"),
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupGinContextWithUser("PUT", "/api/v1/documents/doc-1", `{"progress":0.5}`)
	c.Params = gin.Params{{Key: "id", Value: "doc-1"}}
	setGinContextSubject(c, "user-1", "tenant-owner")
	h.UpdateDocument(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["code"] != float64(common.CodeDataError) {
		t.Fatalf("expected data error, got %v", resp)
	}
	if resp["message"] != "can't change `progress`" {
		t.Fatalf("unexpected message: %v", resp["message"])
	}
}

func TestUpdateDocumentHandler_ServerError(t *testing.T) {
	setupDocumentPermissionDB(t, true)

	fake := &fakeDocumentService{
		doc:        &document.DocumentResponse{ID: "doc-1", KbID: "kb-owner"},
		updateCode: common.CodeServerError,
		updateErr:  errors.New("database unavailable"),
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupGinContextWithUser("PUT", "/api/v1/documents/doc-1", `{"name":"new.pdf"}`)
	c.Params = gin.Params{{Key: "id", Value: "doc-1"}}
	setGinContextSubject(c, "user-1", "tenant-owner")
	h.UpdateDocument(c)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["code"] != float64(common.CodeServerError) {
		t.Fatalf("expected server error, got %v", resp)
	}
	if resp["message"] != "database unavailable" {
		t.Fatalf("unexpected message: %v", resp["message"])
	}
}

func setupUploadHandlerDB(t *testing.T, role string) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger:         testutil.NewDBLogger(),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	if err = db.AutoMigrate(
		&entity.User{},
		&entity.Tenant{},
		&entity.UserTenant{},
		&entity.Knowledgebase{},
		&entity.Document{},
	); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}
	if err := db.Create(&entity.User{ID: "user-1", Nickname: "test", Email: "test@test.com", Password: sptr("x")}).Error; err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if err := db.Create(&entity.Tenant{ID: "tenant-1", Status: sptr(string(entity.StatusValid))}).Error; err != nil {
		t.Fatalf("insert tenant: %v", err)
	}
	if err := db.Create(&entity.UserTenant{ID: "ut-1", UserID: "user-1", TenantID: "tenant-1", Role: role, Status: sptr(string(entity.StatusValid))}).Error; err != nil {
		t.Fatalf("insert user_tenant: %v", err)
	}
	if err := db.Create(&entity.UserTenant{ID: "ut-owner", UserID: "owner-1", TenantID: "tenant-1", Role: "owner", Status: sptr(string(entity.StatusValid)), LLMID: "llm-1", EmbdID: "embd-1", ASRID: "asr-1"}).Error; err != nil {
		t.Fatalf("insert tenant owner: %v", err)
	}
	pipelineID := "pipe-1"
	if err := db.Create(&entity.Knowledgebase{
		ID:           "123e4567e89b12d3a456426614174000",
		TenantID:     "tenant-1",
		Name:         "kb-upload",
		EmbdID:       "embd-1",
		CreatedBy:    "user-1",
		Permission:   string(entity.TenantPermissionTeam),
		ParserID:     "naive",
		PipelineID:   &pipelineID,
		ParserConfig: entity.JSONMap{"base": "cfg"},
		Status:       sptr(string(entity.StatusValid)),
	}).Error; err != nil {
		t.Fatalf("insert knowledgebase: %v", err)
	}
	return db
}

func setupUploadContext(t *testing.T, path string, fields map[string]string, fileName string, fileContent []byte) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for k, v := range fields {
		if err := writer.WriteField(k, v); err != nil {
			t.Fatalf("write field %s: %v", k, err)
		}
	}
	part, err := writer.CreateFormFile("file", fileName)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(fileContent); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	setGinContextSubject(c, "user-1", "tenant-1")
	c.Set("user", &entity.User{ID: "user-1"})
	c.Set("user_id", "user-1")
	c.Params = gin.Params{{Key: "dataset_id", Value: uploadTestDatasetID}}
	return c, w
}

func setupDocumentIngestRoute(userID string, svc *fakeDocumentService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	h := &DocumentHandler{
		documentService: svc,
		datasetService:  dataset.NewDatasetService(),
	}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), userID, ""))
		c.Set("user", &entity.User{ID: userID})
		c.Set("user_id", userID)
	})
	r.POST("/api/v1/documents/ingest", h.Ingest)
	return r
}

func TestDeleteDocumentsHandler_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{deleted: 3}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupGinContextWithUser("DELETE", "/api/v1/datasets/ds-1/documents", `{"ids": ["doc-1", "doc-2", "doc-3"]}`)
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.DeleteDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["code"] != float64(common.CodeSuccess) {
		t.Fatalf("expected code 0, got %v", resp["code"])
	}
	data := resp["data"].(map[string]interface{})
	if data["deleted"] != float64(3) {
		t.Fatalf("expected deleted=3, got %v", data["deleted"])
	}
}

func TestUploadDocumentsHandler_LocalUsesFullKBAndIgnoresBadParserConfig(t *testing.T) {
	db := setupUploadHandlerDB(t, "normal")
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "tenant-1", "user-1", "owner-1"); err != nil {
		t.Fatalf("prepare upload permission fixture: %v", err)
	}

	fake := &fakeDocumentService{
		uploadLocalData: []map[string]interface{}{
			{"id": "doc-1", "kb_id": "ds-1", "parser_id": "naive", "chunk_num": int64(0), "token_num": int64(0), "name": "a.txt"},
		},
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupUploadContext(t, "/api/v1/datasets/ds-1/documents?type=local", map[string]string{
		"parent_path":   "nested/path",
		"parser_config": "{bad json",
	}, "a.txt", []byte("abc"))

	h.UploadDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if fake.uploadLocalKB == nil {
		t.Fatalf("UploadLocalDocuments was not called, response=%s", w.Body.String())
	}
	if fake.uploadLocalKB.TenantID != "tenant-1" || fake.uploadLocalKB.Name != "kb-upload" || fake.uploadLocalKB.ParserID != "naive" {
		t.Fatalf("incomplete kb passed to service: %+v", fake.uploadLocalKB)
	}
	if fake.uploadLocalPath != "nested/path" {
		t.Fatalf("parent path=%q, want nested/path", fake.uploadLocalPath)
	}
	if fake.uploadOverride != nil {
		t.Fatalf("bad parser_config should be ignored, got %v", fake.uploadOverride)
	}
}

// TestUploadDocumentsHandler_PassesTheRequestedCreationStatus pins doc/306 §8.2's
// "create it disabled" capability at the only place the request shape exists: the
// staging caller sends `status=0`, the flag reaches the service unchanged, and a
// third value is refused before anything is written. The refusal matters as much as
// the pass-through — the column is read by retrieval as "disabled" only for "0", so
// storing "2" would create a row that looks quarantined and is actually served.
func TestUploadDocumentsHandler_PassesTheRequestedCreationStatus(t *testing.T) {
	db := setupUploadHandlerDB(t, "normal")
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "tenant-1", "user-1", "owner-1"); err != nil {
		t.Fatalf("prepare upload permission fixture: %v", err)
	}

	fake := &fakeDocumentService{
		uploadLocalData: []map[string]interface{}{
			{"id": "doc-1", "kb_id": "ds-1", "parser_id": "naive", "chunk_num": int64(0), "token_num": int64(0), "name": "a.txt"},
		},
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupUploadContext(t, "/api/v1/datasets/ds-1/documents?type=local", map[string]string{
		"status": "0",
	}, "a.txt", []byte("abc"))
	h.UploadDocuments(c)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if fake.uploadLocalStatus != "0" {
		t.Fatalf("status reaching the service = %q, want \"0\"", fake.uploadLocalStatus)
	}

	fake.uploadLocalStatus = ""
	c, w = setupUploadContext(t, "/api/v1/datasets/ds-1/documents?type=local", map[string]string{
		"status": "2",
	}, "a.txt", []byte("abc"))
	h.UploadDocuments(c)
	// This engine answers a bad argument with HTTP 200 and a business code; the
	// refusal is the code, not the transport status (the error-code contract).
	var refused map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &refused); err != nil {
		t.Fatalf("decode refusal: %v", err)
	}
	if refused["code"] != float64(common.CodeArgumentError) {
		t.Fatalf("status=2 must be refused with code %d, got %v: %s", common.CodeArgumentError, refused["code"], w.Body.String())
	}
	if fake.uploadLocalStatus != "" {
		t.Fatalf("a refused status must not reach the service, got %q", fake.uploadLocalStatus)
	}

	// An explicitly blank status is a supplied value, not an omission: the
	// advertised contract enables the default only for requests that omit the
	// field, and promises CodeArgumentError for anything supplied that is not
	// "0" or "1". Whitespace-only is as invalid as "2" — the default must not
	// silently kick in for a caller who went out of their way to send a blank.
	for _, blank := range []string{"", "   "} {
		fake.uploadLocalStatus = ""
		c, w = setupUploadContext(t, "/api/v1/datasets/ds-1/documents?type=local", map[string]string{
			"status": blank,
		}, "a.txt", []byte("abc"))
		h.UploadDocuments(c)
		var refusedBlank map[string]interface{}
		if err := json.Unmarshal(w.Body.Bytes(), &refusedBlank); err != nil {
			t.Fatalf("decode refusal for blank %q: %v", blank, err)
		}
		if refusedBlank["code"] != float64(common.CodeArgumentError) {
			t.Fatalf("explicit blank status %q must be refused with code %d, got %v: %s", blank, common.CodeArgumentError, refusedBlank["code"], w.Body.String())
		}
		if fake.uploadLocalStatus != "" {
			t.Fatalf("a refused blank status %q must not reach the service, got %q", blank, fake.uploadLocalStatus)
		}
	}

	// An omitted status keeps the old default: the request succeeds and the
	// empty status reaches the service, which is where the "enabled" default
	// has always been applied.
	fake.uploadLocalStatus = ""
	c, w = setupUploadContext(t, "/api/v1/datasets/ds-1/documents?type=local", map[string]string{}, "a.txt", []byte("abc"))
	h.UploadDocuments(c)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for omitted status, got %d: %s", w.Code, w.Body.String())
	}
	if fake.uploadLocalStatus != "" {
		t.Fatalf("omitted status must reach the service unchanged, got %q", fake.uploadLocalStatus)
	}
}

func TestUploadDocumentsHandler_LocalPartialFailureReturnsUploadedDocuments(t *testing.T) {
	db := setupUploadHandlerDB(t, "normal")
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "tenant-1", "user-1", "owner-1"); err != nil {
		t.Fatalf("prepare upload permission fixture: %v", err)
	}

	fake := &fakeDocumentService{
		uploadLocalData: []map[string]interface{}{
			{"id": "doc-1", "kb_id": "ds-1", "parser_id": "naive", "chunk_num": int64(0), "token_num": int64(0), "name": "ok.txt"},
		},
		uploadLocalErrs: []string{"bad.exe: This type of file has not been supported yet!"},
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupUploadContext(t, "/api/v1/datasets/ds-1/documents?type=local", nil, "ok.txt", []byte("abc"))
	h.UploadDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp["code"] != float64(common.CodeServerError) {
		t.Fatalf("expected server error code for partial upload, got %v", resp)
	}
	docs, ok := resp["data"].([]interface{})
	if !ok || len(docs) != 1 {
		t.Fatalf("expected the successfully uploaded document, got %v", resp)
	}
	doc, ok := docs[0].(map[string]interface{})
	if !ok || doc["id"] != "doc-1" || doc["dataset_id"] != "ds-1" || doc["ingestion_status"] != "UNSTART" {
		t.Fatalf("expected a mapped document, got %v", docs[0])
	}
	if !strings.Contains(resp["message"].(string), "bad.exe") {
		t.Fatalf("expected failed file in message, got %v", resp["message"])
	}
}

func TestDeleteDocumentsHandler_DeleteAll(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{deleted: 5}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupGinContextWithUser("DELETE", "/api/v1/datasets/ds-1/documents", `{"delete_all": true}`)
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.DeleteDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

func TestDeleteDocumentsHandler_MutuallyExclusive(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupGinContextWithUser("DELETE", "/api/v1/datasets/ds-1/documents", `{"ids": ["doc-1"], "delete_all": true}`)
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.DeleteDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	code, _ := resp["code"].(float64)
	if code == float64(common.CodeSuccess) {
		t.Fatal("expected error for mutually exclusive ids+delete_all")
	}
}

func TestDeleteDocumentsHandler_NoIDsNoDeleteAll(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupGinContextWithUser("DELETE", "/api/v1/datasets/ds-1/documents", `{}`)
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.DeleteDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	code, _ := resp["code"].(float64)
	if code == float64(common.CodeSuccess) {
		t.Fatal("expected error for no ids and no delete_all")
	}
}

func TestDeleteDocumentsHandler_ServiceError(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{err: fmt.Errorf("permission denied")}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupGinContextWithUser("DELETE", "/api/v1/datasets/ds-1/documents", `{"ids": ["doc-1"]}`)
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.DeleteDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	code, _ := resp["code"].(float64)
	if code == float64(common.CodeSuccess) {
		t.Fatal("expected error code")
	}
}

func TestDeleteDocumentsHandler_MissingDatasetID(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupGinContextWithUser("DELETE", "/api/v1/datasets//documents", `{"ids": ["doc-1"]}`)

	h.DeleteDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	code, _ := resp["code"].(float64)
	if code == float64(common.CodeSuccess) {
		t.Fatal("expected error for missing dataset_id")
	}
}

func TestDocumentHandlerIngestMatchesPythonResponseShape(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupGinContextWithUser("POST", "/api/v1/documents/ingest", `{"doc_ids":["doc-1"],"run":"1"}`)
	h.Ingest(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["code"] != float64(common.CodeSuccess) {
		t.Fatalf("expected top-level code 0, got %v", resp["code"])
	}
	if data, exists := resp["data"]; exists {
		t.Fatalf("data must be omitted, got %v", data)
	}
	if fake.ingestUserID != "user-1" {
		t.Fatalf("expected user-1, got %q", fake.ingestUserID)
	}
	if fake.ingestReq == nil || len(fake.ingestReq.DocIDs) != 1 || fake.ingestReq.DocIDs[0] != "doc-1" {
		t.Fatalf("unexpected ingest request: %#v", fake.ingestReq)
	}
}

func TestDocumentIngestRoutePassesPythonBodyToService(t *testing.T) {
	fake := &fakeDocumentService{}
	r := setupDocumentIngestRoute("user-1", fake)

	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/documents/ingest", strings.NewReader(`{"doc_ids":["doc-1","doc-2"],"run":1,"delete":true,"apply_kb":true}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if _, exists := resp["data"]; resp["code"] != float64(common.CodeSuccess) || exists {
		t.Fatalf("unexpected response: %s", w.Body.String())
	}
	if fake.ingestUserID != "user-1" {
		t.Fatalf("userID = %q, want user-1", fake.ingestUserID)
	}
	if fake.ingestReq == nil {
		t.Fatal("service did not receive ingest request")
	}
	if len(fake.ingestReq.DocIDs) != 2 || fake.ingestReq.DocIDs[0] != "doc-1" || fake.ingestReq.DocIDs[1] != "doc-2" {
		t.Fatalf("doc_ids = %#v, want [doc-1 doc-2]", fake.ingestReq.DocIDs)
	}
	if fmt.Sprint(fake.ingestReq.Run) != "1" {
		t.Fatalf("run = %#v, want 1", fake.ingestReq.Run)
	}
	if !fake.ingestReq.Delete {
		t.Fatal("delete = false, want true")
	}
	if !fake.ingestReq.ApplyKB {
		t.Fatal("apply_kb = false, want true")
	}
}

func TestDocumentHandlerIngestPropagatesServiceErrorCode(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{
		ingestCode: common.CodeAuthenticationError,
		ingestErr:  fmt.Errorf("no authorization"),
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupGinContextWithUser("POST", "/api/v1/documents/ingest", `{"doc_ids":["doc-1"],"run":"1"}`)
	h.Ingest(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["code"] != float64(common.CodeAuthenticationError) {
		t.Fatalf("expected auth error code, got %v", resp["code"])
	}
	if resp["message"] != "no authorization" {
		t.Fatalf("unexpected message: %v", resp["message"])
	}
	if resp["data"] != nil {
		t.Fatalf("expected nil data, got %#v", resp["data"])
	}
}

func TestDocumentHandlerIngest_CancelDispatchesToService(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupGinContextWithUser("POST", "/api/v1/documents/ingest", `{"doc_ids":["doc-1"],"run":2}`)
	h.Ingest(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["code"] != float64(common.CodeSuccess) {
		t.Fatalf("expected code 0, got %v", resp["code"])
	}
	if data, exists := resp["data"]; exists {
		t.Fatalf("data must be omitted, got %v", data)
	}
	if fake.ingestReq == nil || len(fake.ingestReq.DocIDs) != 1 || fake.ingestReq.DocIDs[0] != "doc-1" {
		t.Fatalf("unexpected ingestReq: %#v", fake.ingestReq)
	}
	if fmt.Sprint(fake.ingestReq.Run) != "2" {
		t.Fatalf("run = %v, want 2", fake.ingestReq.Run)
	}
}

func TestStopParseDocumentsHandler_EmptyDocIDs(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupGinContextWithUser("POST", "/api/v1/datasets/ds-1/documents/stop", `{"document_ids": []}`)
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.StopParseDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	code, _ := resp["code"].(float64)
	if code == float64(common.CodeSuccess) {
		t.Fatal("expected error for empty document_ids")
	}
}

func TestStopParseDocumentsHandler_BadJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupGinContextWithUser("POST", "/api/v1/datasets/ds-1/documents/stop", `not json`)
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.StopParseDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	code, _ := resp["code"].(float64)
	if code == float64(common.CodeSuccess) {
		t.Fatal("expected error for bad JSON body")
	}
}

// setupHandlerAccessDB sets up SQLite in-memory DB for handler dataset access tests.
func setupHandlerAccessDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger:         testutil.NewDBLogger(),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}

	if err = db.AutoMigrate(
		&entity.User{},
		&entity.Tenant{},
		&entity.UserTenant{},
		&entity.Knowledgebase{},
		&entity.Document{},
	); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	// Insert user
	db.Create(&entity.User{ID: "user-1", Nickname: "test", Email: "test@test.com", Password: sptr("x")})
	// Insert tenant
	db.Create(&entity.Tenant{ID: "tenant-1"})
	// Insert user_tenant mapping
	db.Create(&entity.UserTenant{ID: "ut-owner", UserID: "owner-1", TenantID: "tenant-1", Role: "owner", Status: sptr(string(entity.StatusValid)), LLMID: "llm-1", EmbdID: "embd-1", ASRID: "asr-1"})
	db.Create(&entity.UserTenant{ID: "ut-1", UserID: "user-1", TenantID: "tenant-1", Role: "normal", Status: sptr(string(entity.StatusValid))})
	// Insert knowledgebase and its document for the resource-level access check.
	db.Create(&entity.Knowledgebase{
		ID: "ds-1", TenantID: "tenant-1", Name: "test-kb", EmbdID: "embd-1",
		CreatedBy: "user-1", Permission: string(entity.TenantPermissionTeam),
		Status: sptr(string(entity.StatusValid)),
	})
	db.Create(&entity.Document{
		ID: "doc-1", KbID: "ds-1", ParserID: "naive", ParserConfig: entity.JSONMap{},
		CreatedBy: "user-1", Type: "pdf", Suffix: "pdf", Status: sptr(string(entity.StatusValid)),
	})
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "tenant-1", "user-1", "owner-1"); err != nil {
		t.Fatalf("prepare document handler permission fixture: %v", err)
	}

	return db
}

// sptr returns a pointer to the given string (copy of service test helper).
func sptr(s string) *string { return &s }

func TestListDocumentsHandler_FilterRequestUsesQueryFilters(t *testing.T) {
	db := setupHandlerAccessDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{
		filterResult: map[string]interface{}{
			"suffix":     map[string]int64{"pdf": 2},
			"run_status": map[string]int64{"3": 2},
			"metadata":   map[string]interface{}{},
		},
		filterTotal: 2,
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupHandlerAccessContext("GET", "/api/v1/datasets/ds-1/documents?type=filter&keywords=report&suffix=pdf&run=COMPLETED&types=doc&desc=false", "")
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.ListDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if fake.filterOpts.KbID != "ds-1" {
		t.Fatalf("expected dataset filter ds-1, got %q", fake.filterOpts.KbID)
	}
	if fake.filterOpts.Keywords != "report" {
		t.Fatalf("expected keywords report, got %q", fake.filterOpts.Keywords)
	}
	if len(fake.filterOpts.Suffixes) != 1 || fake.filterOpts.Suffixes[0] != "pdf" {
		t.Fatalf("expected suffix pdf, got %#v", fake.filterOpts.Suffixes)
	}
	if len(fake.filterOpts.RunStatuses) != 1 || fake.filterOpts.RunStatuses[0] != common.COMPLETED {
		t.Fatalf("expected run COMPLETED to map to %q, got %#v", common.COMPLETED, fake.filterOpts.RunStatuses)
	}
	if len(fake.filterOpts.Types) != 1 || fake.filterOpts.Types[0] != "doc" {
		t.Fatalf("expected type doc, got %#v", fake.filterOpts.Types)
	}
	if fake.filterOpts.Desc {
		t.Fatal("expected desc=false to be parsed")
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid json response: %v", err)
	}
	data := resp["data"].(map[string]interface{})
	if data["total"] != float64(2) {
		t.Fatalf("expected total 2, got %v", data["total"])
	}
}

func TestListDocumentsRejectsInvalidRunFilter(t *testing.T) {
	gin.SetMode(gin.TestMode)

	db := setupHandlerAccessDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	fake := &fakeDocumentService{}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	for _, invalid := range []string{"1", "DONE", "CANCEL", "FAIL", "SCHEDULE"} {
		c, w := setupHandlerAccessContext("GET", "/api/v1/datasets/ds-1/documents?run="+invalid, "user-1")
		c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

		h.ListDocuments(c)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200 wrapper, got %d: %s", w.Code, w.Body.String())
		}
		var resp map[string]interface{}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("invalid json response: %v", err)
		}
		if int(resp["code"].(float64)) != int(common.CodeDataError) {
			t.Fatalf("expected code %d for %s, got %v", common.CodeDataError, invalid, resp["code"])
		}
		msg, _ := resp["message"].(string)
		if !strings.Contains(msg, "Invalid filter run status conditions: "+invalid) {
			t.Fatalf("expected error message for %s to contain 'Invalid filter run status conditions: %s', got %q", invalid, invalid, msg)
		}
	}
}

func TestListDocumentsHandlerReturnsScheduledIngestionStatus(t *testing.T) {
	db := setupHandlerAccessDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	fake := &fakeDocumentService{
		documentList: []*entity.DocumentListItem{{
			ID:              "doc-scheduled",
			KbID:            "ds-1",
			ParserID:        "naive",
			ParserConfig:    "{}",
			SourceType:      "local",
			Type:            "document",
			CreatedBy:       "user-1",
			Name:            sptr("scheduled.pdf"),
			Suffix:          "pdf",
			IngestionStatus: sptr(common.SCHEDULED),
		}},
		documentListTotal: 1,
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}
	c, w := setupHandlerAccessContext("GET", "/api/v1/datasets/ds-1/documents", "")
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.ListDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var response struct {
		Data struct {
			Docs []map[string]interface{} `json:"docs"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if len(response.Data.Docs) != 1 {
		t.Fatalf("document count = %d, want 1", len(response.Data.Docs))
	}
	if got := response.Data.Docs[0]["ingestion_status"]; got != common.SCHEDULED {
		t.Fatalf("ingestion_status = %v, want %q", got, common.SCHEDULED)
	}
}

func TestListDocumentsHandlerReturnsUnstartWhenNoIngestionTask(t *testing.T) {
	db := setupHandlerAccessDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	fake := &fakeDocumentService{
		documentList: []*entity.DocumentListItem{{
			ID:           "doc-without-task",
			KbID:         "ds-1",
			ParserID:     "naive",
			ParserConfig: "{}",
			SourceType:   "local",
			Type:         "document",
			CreatedBy:    "user-1",
			Name:         sptr("without-task.pdf"),
			Suffix:       "pdf",
		}},
		documentListTotal: 1,
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}
	c, w := setupHandlerAccessContext("GET", "/api/v1/datasets/ds-1/documents", "")
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.ListDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var response struct {
		Data struct {
			Docs []map[string]interface{} `json:"docs"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if len(response.Data.Docs) != 1 {
		t.Fatalf("document count = %d, want 1", len(response.Data.Docs))
	}
	if got := response.Data.Docs[0]["ingestion_status"]; got != "UNSTART" {
		t.Fatalf("ingestion_status = %v, want UNSTART", got)
	}
	if _, exists := response.Data.Docs[0]["run"]; exists {
		t.Fatalf("run field should not exist in response")
	}
}

func TestListDocumentsHandlerReturnsHasActiveTasks(t *testing.T) {
	db := setupHandlerAccessDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	fake := &fakeDocumentService{
		documentList: []*entity.DocumentListItem{{
			ID:           "doc-1",
			KbID:         "ds-1",
			ParserID:     "naive",
			ParserConfig: "{}",
			SourceType:   "local",
			Type:         "document",
			CreatedBy:    "user-1",
			Name:         sptr("doc.pdf"),
			Suffix:       "pdf",
		}},
		documentListTotal: 1,
		hasActiveTasks:    true,
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}
	c, w := setupHandlerAccessContext("GET", "/api/v1/datasets/ds-1/documents", "")
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.ListDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var response struct {
		Data struct {
			Docs           []map[string]interface{} `json:"docs"`
			HasActiveTasks bool                     `json:"has_active_tasks"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if !response.Data.HasActiveTasks {
		t.Fatalf("has_active_tasks = false, want true")
	}
}

func TestListDocumentsHandlerReturnsHasActiveTasksFalse(t *testing.T) {
	db := setupHandlerAccessDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	fake := &fakeDocumentService{
		documentList: []*entity.DocumentListItem{{
			ID:           "doc-1",
			KbID:         "ds-1",
			ParserID:     "naive",
			ParserConfig: "{}",
			SourceType:   "local",
			Type:         "document",
			CreatedBy:    "user-1",
			Name:         sptr("doc.pdf"),
			Suffix:       "pdf",
		}},
		documentListTotal: 1,
		hasActiveTasks:    false,
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}
	c, w := setupHandlerAccessContext("GET", "/api/v1/datasets/ds-1/documents", "")
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.ListDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var response struct {
		Data struct {
			Docs           []map[string]interface{} `json:"docs"`
			HasActiveTasks bool                     `json:"has_active_tasks"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if response.Data.HasActiveTasks {
		t.Fatalf("has_active_tasks = true, want false")
	}
}

func TestListDocumentsHandlerKeepsPollingWhenActiveTaskCheckFails(t *testing.T) {
	db := setupHandlerAccessDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	fake := &fakeDocumentService{
		documentList: []*entity.DocumentListItem{{
			ID:           "doc-1",
			KbID:         "ds-1",
			ParserID:     "naive",
			ParserConfig: "{}",
			SourceType:   "local",
			Type:         "document",
			CreatedBy:    "user-1",
			Name:         sptr("doc.pdf"),
			Suffix:       "pdf",
		}},
		documentListTotal: 1,
		hasActiveTasksErr: errors.New("temporary task lookup failure"),
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}
	c, w := setupHandlerAccessContext("GET", "/api/v1/datasets/ds-1/documents", "")
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.ListDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var response struct {
		Data struct {
			HasActiveTasks bool `json:"has_active_tasks"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if !response.Data.HasActiveTasks {
		t.Fatal("has_active_tasks = false, want true when active task lookup fails")
	}
}

func TestListDocumentsHandler_MetadataFilterNarrowsDocumentIDs(t *testing.T) {
	db := setupHandlerAccessDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{
		listIDs: []string{"doc-1", "doc-2", "doc-3"},
		metadataByKBs: map[string]interface{}{
			"author": map[string][]string{
				"Alice": {"doc-2", "doc-4"},
			},
		},
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupHandlerAccessContext("GET", "/api/v1/datasets/ds-1/documents?metadata[author][]=Alice", "")
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.ListDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if !fake.listOpts.DocIDFilterApplied {
		t.Fatal("expected metadata filter to apply doc id filter")
	}
	if len(fake.listOpts.DocIDs) != 1 || fake.listOpts.DocIDs[0] != "doc-2" {
		t.Fatalf("expected metadata filter to keep doc-2, got %#v", fake.listOpts.DocIDs)
	}
}

func TestListDocumentsHandlerAppliesMetadataCondition(t *testing.T) {
	previousDB := dao.DB
	t.Cleanup(func() { dao.DB = previousDB })
	dao.DB = setupHandlerAccessDB(t)

	const barByAlice = `{"logic":"and","conditions":[{"name":"tags","comparison_operator":"is","value":"bar"},{"name":"author","comparison_operator":"is","value":"alice"}]}`
	const emptyNote = `{"logic":"and","conditions":[{"name":"note","comparison_operator":"empty"}]}`
	all := []string{"doc-1", "doc-2", "doc-3"}
	tests := []struct {
		name      string
		condition string
		query     string
		// matches is the answer of the service: nil for every document, an empty list for none.
		matches []string
		wantIDs []string
		// skipped marks requests whose condition must not be evaluated.
		skipped bool
	}{
		{name: "matching documents", condition: barByAlice, matches: []string{"doc-2"}, wantIDs: []string{"doc-2"}},
		{name: "no matching document", condition: barByAlice, matches: []string{}, wantIDs: []string{}},
		{name: "with requested IDs", condition: barByAlice, query: "&ids=doc-1&ids=doc-2", matches: []string{"doc-2", "doc-3"}, wantIDs: []string{"doc-2"}},
		{name: "with a metadata filter", condition: barByAlice, query: "&metadata[lang][]=en", matches: []string{"doc-1", "doc-2"}, wantIDs: []string{"doc-2"}},
		{name: "every document matches", condition: emptyNote, matches: nil, wantIDs: nil},
		{name: "every document matches with requested IDs", condition: emptyNote, query: "&ids=doc-1&ids=doc-2", matches: nil, wantIDs: []string{"doc-1", "doc-2"}},
		{name: "every document matches with a metadata filter", condition: emptyNote, query: "&ids=doc-1&ids=doc-2&metadata[lang][]=en", matches: nil, wantIDs: []string{"doc-2"}},
		{name: "empty object", condition: `{}`, matches: []string{}, skipped: true},
		{name: "empty conditions", condition: `{"logic":"and","conditions":[]}`, matches: []string{}, skipped: true},
		{name: "null conditions", condition: `{"logic":"and","conditions":null}`, matches: []string{}, skipped: true},
		{name: "documents without metadata", condition: barByAlice, query: "&return_empty_metadata=true", matches: []string{"doc-2"}, wantIDs: []string{"doc-1"}, skipped: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeDocumentService{
				listIDs:       all,
				conditionIDs:  tt.matches,
				metadataByKBs: map[string]interface{}{"lang": map[string][]string{"en": {"doc-2", "doc-3"}}},
			}
			c, w := setupHandlerAccessContext(http.MethodGet, "/api/v1/datasets/ds-1/documents?metadata_condition="+url.QueryEscape(tt.condition)+tt.query, "")
			c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}
			(&DocumentHandler{documentService: fake}).ListDocuments(c)

			if !strings.Contains(w.Body.String(), `"code":0`) {
				t.Fatalf("response = %s, want code 0", w.Body.String())
			}
			if fake.listOpts.DocIDFilterApplied != (tt.wantIDs != nil) || !slices.Equal(fake.listOpts.DocIDs, tt.wantIDs) {
				t.Fatalf("listed IDs = %#v (filter applied: %t), want %#v", fake.listOpts.DocIDs, fake.listOpts.DocIDFilterApplied, tt.wantIDs)
			}
			if (fake.condition == nil) != tt.skipped || (fake.conditionDatasetID == "ds-1") == tt.skipped {
				t.Fatalf("evaluated condition = %#v in dataset %q, want skipped = %t", fake.condition, fake.conditionDatasetID, tt.skipped)
			}
		})
	}

	rejected := func(condition, message string) func(*testing.T) {
		return func(t *testing.T) {
			fake := &fakeDocumentService{conditionErr: errors.New("unusable condition")}
			c, w := setupHandlerAccessContext(http.MethodGet, "/api/v1/datasets/ds-1/documents?metadata_condition="+url.QueryEscape(condition), "")
			c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}
			(&DocumentHandler{documentService: fake}).ListDocuments(c)
			if body := w.Body.String(); fake.listOpts.KbID != "" || !strings.Contains(body, `"code":102`) || !strings.Contains(body, message) {
				t.Fatalf("listed %#v, response = %s, want code 102, %q and no listing", fake.listOpts, body, message)
			}
		}
	}
	for name, condition := range map[string]string{
		"valid condition":              barByAlice,
		"conditions as an object":      `{"conditions":{"name":"author","comparison_operator":"is","value":"alice"}}`,
		"conditions as a string":       `{"conditions":"author"}`,
		"conditions as a number":       `{"conditions":1}`,
		"condition without conditions": `{"name":"author","comparison_operator":"is","value":"alice"}`,
		"misspelt conditions":          `{"condition":[{"name":"author","comparison_operator":"is","value":"alice"}]}`,
		"only logic":                   `{"logic":"and"}`,
	} {
		t.Run("rejected by the service/"+name, rejected(condition, "unusable condition"))
	}
	for condition, message := range map[string]string{
		`{"conditions":`: "metadata_condition must be valid JSON",
		`[]`:             "metadata_condition must be an object.",
		`null`:           "metadata_condition must be an object.",
	} {
		t.Run("rejected by the handler/"+condition, rejected(condition, message))
	}
}

// documentServiceWithoutEngine is the real service. Only the metadata of the listed
// documents, which needs a document engine, is left out.
type documentServiceWithoutEngine struct{ *document.DocumentService }

func (documentServiceWithoutEngine) GetDocumentMetadataByIDs(context.Context, string, []string) (map[string]map[string]interface{}, error) {
	return nil, nil
}

// No document has the field "note", so every document meets an empty condition on it.
func TestListDocumentsHandlerEmptyConditionOnMissingKey(t *testing.T) {
	isolateKnowledgeCompilePublisher(t)
	previousDB := dao.DB
	t.Cleanup(func() { dao.DB = previousDB })
	dao.DB = setupHandlerAccessDB(t)
	if err := dao.DB.AutoMigrate(&entity.File{}, &entity.File2Document{}, &entity.UserCanvas{}, &entity.IngestionTask{}, &entity.DatasetMetadataField{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	dao.DB.Create(&entity.Document{ID: "doc-2", KbID: "ds-1", ParserConfig: entity.JSONMap{}, CreatedBy: "user-1", Status: sptr("1")})
	for _, id := range []string{"doc-1", "doc-2"} {
		dao.DB.Create(&entity.File{ID: "file-" + id, TenantID: "tenant-1", Name: id})
		dao.DB.Create(&entity.File2Document{ID: "link-" + id, FileID: sptr("file-" + id), DocumentID: sptr(id)})
	}
	h := &DocumentHandler{documentService: documentServiceWithoutEngine{document.NewDocumentService()}}

	const note = `{"name":"note","comparison_operator":"empty"}`
	const noteAndAuthor = note + `,{"name":"author","comparison_operator":"is","value":"alice"}`
	all := []string{"doc-1", "doc-2"}
	for _, tt := range []struct {
		name       string
		logic      string
		conditions string
		query      string
		wantIDs    []string
	}{
		{name: "and", logic: "and", conditions: note, wantIDs: all},
		{name: "or", logic: "or", conditions: note, wantIDs: all},
		{name: "and with a requested ID", logic: "and", conditions: note, query: "&id=doc-2", wantIDs: []string{"doc-2"}},
		{name: "or with requested IDs", logic: "or", conditions: note, query: "&ids=doc-1", wantIDs: []string{"doc-1"}},
		{name: "and with a condition that no document meets", logic: "and", conditions: noteAndAuthor, wantIDs: []string{}},
		{name: "or with a condition that no document meets", logic: "or", conditions: noteAndAuthor, wantIDs: all},
	} {
		t.Run(tt.name, func(t *testing.T) {
			condition := fmt.Sprintf(`{"logic":%q,"conditions":[%s]}`, tt.logic, tt.conditions)
			c, w := setupHandlerAccessContext(http.MethodGet, "/api/v1/datasets/ds-1/documents?metadata_condition="+url.QueryEscape(condition)+tt.query, "")
			c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}
			h.ListDocuments(c)

			gotIDs := []string{}
			for _, doc := range listDocsResponse(t, w) {
				gotIDs = append(gotIDs, fmt.Sprint(doc["id"]))
			}
			slices.Sort(gotIDs)
			if !slices.Equal(gotIDs, tt.wantIDs) || !strings.Contains(w.Body.String(), `"code":0`) {
				t.Fatalf("listed %v, want %v; response = %s", gotIDs, tt.wantIDs, w.Body.String())
			}
		})
	}
}

func TestStopParseDocumentsHandler_Success(t *testing.T) {
	db := setupHandlerAccessDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{
		stopResult: map[string]interface{}{"success_count": 1},
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupHandlerAccessContext("POST", "/api/v1/datasets/ds-1/documents/stop", `{"document_ids": ["doc-1"]}`)
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.StopParseDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["code"] != float64(common.CodeSuccess) {
		t.Fatalf("expected code 0, got %v: %v", resp["code"], resp)
	}
	data := resp["data"].(map[string]interface{})
	if data["success_count"] != float64(1) {
		t.Fatalf("expected success_count=1, got %v", data["success_count"])
	}
}

func TestStopParseDocumentsHandler_ServiceError(t *testing.T) {
	db := setupHandlerAccessDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{
		stopErr: fmt.Errorf("internal failure"),
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupHandlerAccessContext("POST", "/api/v1/datasets/ds-1/documents/stop", `{"document_ids": ["doc-1"]}`)
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.StopParseDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	code, _ := resp["code"].(float64)
	if code == float64(common.CodeSuccess) {
		t.Fatal("expected error code for service error")
	}
}

func TestStopParseDocumentsHandler_NotAccessible(t *testing.T) {
	db := setupHandlerAccessDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{stopErr: permission.ErrPermissionDenied}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupGinContextWithUser("POST", "/api/v1/datasets/ds-1/documents/stop", `{"document_ids": ["doc-1"]}`)
	// Use a user that doesn't have access to ds-1
	c.Set("user_id", "other-user")
	setGinContextSubject(c, "other-user", "tenant-owner")
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.StopParseDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	code, _ := resp["code"].(float64)
	if code == float64(common.CodeSuccess) {
		t.Fatal("expected error for no authorization")
	}
}

func TestStopIngestionTasksHandler_InvalidTransitionReturnsConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{
		stopIngestionTaskErr: &service.InvalidTaskTransitionError{TaskID: "task-1", From: common.CREATED, To: common.COMPLETED},
	}
	h := &DocumentHandler{documentService: fake}

	c, w := setupGinContextWithUser("PUT", "/api/v1/datasets/ds-1/ingestion/tasks", `{"tasks":["task-1"]}`)
	h.StopIngestionTasks(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["code"] != float64(common.CodeConflict) {
		t.Fatalf("expected code %d, got %v", common.CodeConflict, resp["code"])
	}
	if !strings.Contains(resp["message"].(string), "task-1") {
		t.Fatalf("expected task id in message, got %v", resp["message"])
	}
}

func TestStopIngestionTasksHandler_TaskNotFoundReturnsNotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{
		stopIngestionTaskErr: common.ErrTaskNotFound,
	}
	h := &DocumentHandler{documentService: fake}

	c, w := setupGinContextWithUser("PUT", "/api/v1/datasets/ds-1/ingestion/tasks", `{"tasks":["task-1"]}`)
	h.StopIngestionTasks(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["code"] != float64(common.CodeNotFound) {
		t.Fatalf("expected code %d, got %v", common.CodeNotFound, resp["code"])
	}
}

func TestRemoveIngestionTasksHandler_TaskNotFoundReturnsNotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{
		removeIngestionTaskErr: common.ErrTaskNotFound,
	}
	h := &DocumentHandler{documentService: fake}

	c, w := setupGinContextWithUser("DELETE", "/api/v1/datasets/ds-1/ingestion/tasks", `{"tasks":["task-1"]}`)
	h.RemoveIngestionTasks(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["code"] != float64(common.CodeNotFound) {
		t.Fatalf("expected code %d, got %v", common.CodeNotFound, resp["code"])
	}
}

func TestMetadataSummaryByDataset_Success(t *testing.T) {
	db := setupHandlerAccessDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	gin.SetMode(gin.TestMode)

	fake := &fakeDocumentService{
		metadataSummary: map[string]interface{}{
			"author": map[string]interface{}{
				"type": "string",
				"values": []interface{}{
					[]interface{}{"alice", 2},
				},
			},
		},
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupHandlerAccessContext("GET", "/api/v1/datasets/ds-1/metadata/summary?doc_ids=doc-1,doc-2", "")
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.MetadataSummaryByDataset(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if fake.metadataKBID != "ds-1" {
		t.Fatalf("expected kbID ds-1, got %q", fake.metadataKBID)
	}
	if len(fake.metadataDocIDs) != 1 || fake.metadataDocIDs[0] != "doc-1" {
		t.Fatalf("unexpected docIDs: %#v", fake.metadataDocIDs)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to unmarshal response: %v", err)
	}
	if resp["code"] != float64(common.CodeSuccess) {
		t.Fatalf("expected code 0, got %v: %v", resp["code"], resp)
	}
	data := resp["data"].(map[string]interface{})
	summary := data["summary"].(map[string]interface{})
	author := summary["author"].(map[string]interface{})
	if author["type"] != "string" {
		t.Fatalf("expected author type string, got %v", author["type"])
	}
}

func TestGetThumbnail_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := &fakeDocumentService{
		thumbnails: map[string]string{
			"doc-1": "/api/v1/documents/doc-1/thumbnail",
			"doc-2": "",
		},
	}
	h := &DocumentHandler{
		documentService: fake,
	}

	c, w := setupGinContextWithUser("GET", "/api/v1/thumbnails?doc_ids=doc-1&doc_ids=doc-2", "")

	h.GetThumbnail(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if len(fake.thumbnailDocIDs) != 2 || fake.thumbnailDocIDs[0] != "doc-1" || fake.thumbnailDocIDs[1] != "doc-2" {
		t.Fatalf("unexpected docIDs: %#v", fake.thumbnailDocIDs)
	}
	if fake.thumbnailUserID != "user-1" {
		t.Fatalf("unexpected userID: %s", fake.thumbnailUserID)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to unmarshal response: %v", err)
	}
	if resp["code"] != float64(common.CodeSuccess) {
		t.Fatalf("expected code %d, got %v", common.CodeSuccess, resp["code"])
	}
	data := resp["data"].(map[string]interface{})
	if data["doc-1"] != "/api/v1/documents/doc-1/thumbnail" {
		t.Fatalf("unexpected thumbnail for doc-1: %v", data["doc-1"])
	}
	if data["doc-2"] != "" {
		t.Fatalf("unexpected thumbnail for doc-2: %v", data["doc-2"])
	}
}

func TestGetDocumentImagePassesPrincipalAndDisablesCaching(t *testing.T) {
	fake := &fakeDocumentService{imageData: []byte("\x89PNG\r\n\x1a\nimage")}
	h := &DocumentHandler{documentService: fake}
	c, w := setupGinContextWithUser("GET", "/api/v1/documents/doc-1/images/imagetemps-page-1.png", "")
	c.Params = gin.Params{{Key: "id", Value: "doc-1"}, {Key: "image_id", Value: "imagetemps-page-1.png"}}

	h.GetDocumentImageForDocument(c)

	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected response: status=%d content-type=%q cache=%q", w.Code, w.Header().Get("Content-Type"), w.Header().Get("Cache-Control"))
	}
	if fake.imageUserID != "user-1" || fake.imageDocumentID != "doc-1" || fake.imageID != "imagetemps-page-1.png" {
		t.Fatalf("service arguments: user=%q doc=%q image=%q", fake.imageUserID, fake.imageDocumentID, fake.imageID)
	}
}

func TestDocumentImageForwardsChunkID(t *testing.T) {
	fake := &fakeDocumentService{imageData: []byte("\x89PNG\r\n\x1a\nimage")}
	h := &DocumentHandler{documentService: fake}
	c, w := setupGinContextWithUser("GET", "/api/v1/documents/doc/images/kb-figure?chunk_id=parent", "")
	c.Params = gin.Params{{Key: "id", Value: "doc"}, {Key: "image_id", Value: "kb-figure"}}
	h.GetDocumentImageForDocument(c)
	if w.Code != http.StatusOK || fake.imageChunkID != "parent" || fake.imageID != "kb-figure" {
		t.Fatalf("image=%s chunk=%s status=%d", fake.imageID, fake.imageChunkID, w.Code)
	}
}

func TestDocumentImageRejectsInvalidChunkScope(t *testing.T) {
	for _, tc := range []struct {
		query  string
		err    error
		status int
	}{
		{"", nil, http.StatusBadRequest},
		{"parent", document.ErrDocumentImageNotFound, http.StatusNotFound},
		{"parent", nil, http.StatusNotFound},
		{"parent", errors.New("storage detail"), http.StatusInternalServerError},
	} {
		fake := &fakeDocumentService{imageData: []byte("not an image"), imageErr: tc.err}
		h := &DocumentHandler{documentService: fake}
		c, w := setupGinContextWithUser("GET", "/api/v1/documents/doc/images/kb-figure?chunk_id="+tc.query, "")
		c.Params = gin.Params{{Key: "id", Value: "doc"}, {Key: "image_id", Value: "kb-figure"}}
		h.GetDocumentImageForDocument(c)
		if w.Code != tc.status || strings.Contains(w.Body.String(), "storage detail") || tc.query == "" && fake.imageID != "" {
			t.Fatalf("chunk %q, error %v: status %d, response %s", tc.query, tc.err, w.Code, w.Body)
		}
	}
}

func TestGetDocumentImageRequiresPrincipal(t *testing.T) {
	fake := &fakeDocumentService{imageData: []byte("\x89PNG\r\n\x1a\nimage")}
	h := &DocumentHandler{documentService: fake}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/documents/doc-1/images/imagetemps-page-1.png", nil)
	c.Params = gin.Params{{Key: "id", Value: "doc-1"}, {Key: "image_id", Value: "imagetemps-page-1.png"}}

	h.GetDocumentImageForDocument(c)

	var response map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response["code"] == float64(common.CodeSuccess) || fake.imageID != "" {
		t.Fatalf("anonymous request reached image service: response=%s image=%q", w.Body.String(), fake.imageID)
	}
}

func TestGetDocumentImageRejectsNonImagePayload(t *testing.T) {
	fake := &fakeDocumentService{imageData: []byte("%PDF-1.7")}
	h := &DocumentHandler{documentService: fake}
	c, w := setupGinContextWithUser("GET", "/api/v1/documents/images/anything.png", "")
	c.Params = gin.Params{{Key: "image_id", Value: "anything.png"}}

	h.GetDocumentImage(c)

	var response map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response["code"] != float64(common.CodeDataError) {
		t.Fatalf("unexpected response: %s", w.Body.String())
	}
}

func TestDocumentImageContentTypeSupportedFormats(t *testing.T) {
	tests := map[string]struct {
		data []byte
		want string
	}{
		"png":  {[]byte("\x89PNG\r\n\x1a\n"), "image/png"},
		"jpeg": {[]byte{0xff, 0xd8, 0xff}, "image/jpeg"},
		"gif":  {[]byte("GIF89a"), "image/gif"},
		"webp": {[]byte("RIFF\x00\x00\x00\x00WEBP"), "image/webp"},
		"bmp":  {[]byte("BM"), "image/bmp"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if got := documentImageContentType(test.data); got != test.want {
				t.Fatalf("documentImageContentType() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestGetDocumentArtifact_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &DocumentHandler{
		documentService: &fakeDocumentService{},
	}
	c, w := setupGinContextWithUser("GET", "/api/v1/documents/artifact/test.txt", "")
	c.Params = gin.Params{{Key: "filename", Value: "test.txt"}}

	h.GetDocumentArtifact(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if w.Header().Get("Content-Type") != "text/plain" {
		t.Fatalf("unexpected content type: %s", w.Header().Get("Content-Type"))
	}
	if w.Body.String() != "artifact content" {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

func TestGetDocumentArtifact_NotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &DocumentHandler{
		documentService: &fakeDocumentService{},
	}
	c, w := setupGinContextWithUser("GET", "/api/v1/documents/artifact/error.txt", "")
	c.Params = gin.Params{{Key: "filename", Value: "error.txt"}}

	h.GetDocumentArtifact(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["code"] != float64(common.CodeDataError) {
		t.Fatalf("expected code %d, got %v", common.CodeDataError, resp["code"])
	}
}

func TestGetDocumentArtifact_UnexpectedError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &DocumentHandler{
		documentService: &fakeDocumentService{},
	}
	c, w := setupGinContextWithUser("GET", "/api/v1/documents/artifact/unexpected.txt", "")
	c.Params = gin.Params{{Key: "filename", Value: "unexpected.txt"}}

	h.GetDocumentArtifact(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["code"] != float64(common.CodeExceptionError) {
		t.Fatalf("expected code %d, got %v", common.CodeExceptionError, resp["code"])
	}
}

func TestGetDocumentPreview_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &DocumentHandler{
		documentService: &fakeDocumentService{},
	}
	c, w := setupGinContextWithUser("GET", "/api/v1/documents/doc-1/preview", "")
	c.Params = gin.Params{{Key: "id", Value: "doc-1"}}

	h.GetDocumentPreview(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if w.Header().Get("Content-Type") != "text/plain" {
		t.Fatalf("unexpected content type: %s", w.Header().Get("Content-Type"))
	}
	if w.Body.String() != "preview content" {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

func TestGetDocumentPreview_NotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &DocumentHandler{
		documentService: &fakeDocumentService{},
	}
	c, w := setupGinContextWithUser("GET", "/api/v1/documents/not-found/preview", "")
	c.Params = gin.Params{{Key: "id", Value: "not-found"}}

	h.GetDocumentPreview(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["code"] != float64(common.CodeDataError) {
		t.Fatalf("expected code %d, got %v", common.CodeDataError, resp["code"])
	}
	if resp["message"] != "document not found" {
		t.Fatalf("expected message %q, got %v", "document not found", resp["message"])
	}
}

func TestGetDocumentPreview_EmptyFile(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &DocumentHandler{
		documentService: &fakeDocumentService{},
	}
	c, w := setupGinContextWithUser("GET", "/api/v1/documents/empty-file/preview", "")
	c.Params = gin.Params{{Key: "id", Value: "empty-file"}}

	h.GetDocumentPreview(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["code"] != float64(common.CodeDataError) {
		t.Fatalf("expected code %d, got %v", common.CodeDataError, resp["code"])
	}
	if resp["message"] != "This file is empty." {
		t.Fatalf("expected message %q, got %v", "This file is empty.", resp["message"])
	}
}

func TestGetDocumentPreview_ReturnsStorageError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &DocumentHandler{
		documentService: &fakeDocumentService{},
	}
	c, w := setupGinContextWithUser("GET", "/api/v1/documents/storage-error/preview", "")
	c.Params = gin.Params{{Key: "id", Value: "storage-error"}}

	h.GetDocumentPreview(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["code"] != float64(common.CodeServerError) {
		t.Fatalf("expected code %d, got %v", common.CodeServerError, resp["code"])
	}
	msg, _ := resp["message"].(string)
	if !strings.Contains(msg, "Failed to load document preview:") || !strings.Contains(msg, "connection refused") || !strings.Contains(msg, "b/k") {
		t.Fatalf("response missing underlying storage error: %v", resp["message"])
	}
}

// downloadHandlerWithAccessDB wires the real dataset permission check against
// the seeded in-memory DB (ds-1 is owned by tenant-1 / user-1) so the tests
// exercise the tenant gate on the download route.
func downloadHandlerWithAccessDB(t *testing.T) *DocumentHandler {
	t.Helper()
	db := setupHandlerAccessDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })
	return &DocumentHandler{
		documentService: &fakeDocumentService{doc: &document.DocumentResponse{
			ID: "doc-1", KbID: "ds-1", CreatedBy: "user-1", Type: "pdf", Status: sptr(string(entity.StatusValid)),
		}},
		datasetService: dataset.NewDatasetService(),
	}
}

func downloadContextAs(userID, datasetID, docID string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/api/v1/datasets/"+datasetID+"/documents/"+docID, nil)
	c.Set("user", &entity.User{ID: userID})
	c.Set("user_id", userID)
	setGinContextSubject(c, userID, "tenant-1")
	c.Params = gin.Params{{Key: "dataset_id", Value: datasetID}, {Key: "document_id", Value: docID}}
	return c, w
}

func TestDownloadDocument_Success(t *testing.T) {
	h := downloadHandlerWithAccessDB(t)
	c, w := downloadContextAs("user-1", "ds-1", "doc-1")

	h.DownloadDocument(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if w.Header().Get("Content-Type") != "application/pdf" {
		t.Fatalf("unexpected content type: %s", w.Header().Get("Content-Type"))
	}
	if w.Body.String() != "document data" {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

func TestDownloadDocument_NotFound(t *testing.T) {
	h := downloadHandlerWithAccessDB(t)
	c, w := downloadContextAs("user-1", "ds-1", "not-found")

	h.DownloadDocument(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["code"] != float64(common.CodeNotFound) {
		t.Fatalf("expected code %d, got %v", common.CodeNotFound, resp["code"])
	}
	if resp["message"] != "Resource not found" {
		t.Fatalf("unexpected hidden-resource message: %v", resp["message"])
	}
}

func TestDownloadDocument_LookupErrorReturnsServerError(t *testing.T) {
	h := downloadHandlerWithAccessDB(t)
	h.documentService = &fakeDocumentService{docErr: errors.New("database connection failed")}
	c, w := downloadContextAs("user-1", "ds-1", "doc-1")

	h.DownloadDocument(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 response envelope, got %d", w.Code)
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp["code"] != float64(common.CodeServerError) {
		t.Fatalf("expected code %d, got %v", common.CodeServerError, resp["code"])
	}
	if resp["message"] != "Failed to download document" {
		t.Fatalf("unexpected client-visible error: %v", resp["message"])
	}
}

func TestDownloadDocument_ServiceErrorReturnsServerError(t *testing.T) {
	h := downloadHandlerWithAccessDB(t)
	h.documentService = &fakeDocumentService{
		doc: &document.DocumentResponse{
			ID: "doc-1", KbID: "ds-1", CreatedBy: "user-1", Type: "pdf", Status: sptr(string(entity.StatusValid)),
		},
		downloadErr: errors.New("database connection failed"),
	}
	c, w := downloadContextAs("user-1", "ds-1", "doc-1")

	h.DownloadDocument(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 response envelope, got %d", w.Code)
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp["code"] != float64(common.CodeServerError) {
		t.Fatalf("expected code %d, got %v", common.CodeServerError, resp["code"])
	}
	if resp["message"] != "Failed to download document: database connection failed" {
		t.Fatalf("unexpected client-visible error: %v", resp["message"])
	}
}

// A logged-in user who is not a member of the dataset's tenant must not be
// able to download its documents, and must not learn whether they exist.
func TestDownloadDocument_ForeignUserRejected(t *testing.T) {
	h := downloadHandlerWithAccessDB(t)
	c, w := downloadContextAs("user-2", "ds-1", "doc-1")

	h.DownloadDocument(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 envelope, got %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "document data") {
		t.Fatalf("document bytes must not be served to a foreign user")
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["code"] != float64(common.CodeNotFound) {
		t.Fatalf("expected code %d, got %v", common.CodeNotFound, resp["code"])
	}
	if resp["message"] != "Resource not found" {
		t.Fatalf("unexpected hidden-resource message: %v", resp["message"])
	}
}

// TestMapDocumentListItemIncludesPipelineVersionID guards the document list
// wire format: the reopened change-parser dialog reads record.pipeline_version_id
// to show the saved pin, so mapDocumentListItem MUST emit it. An earlier fix added
// the field to the entity struct and asserted on the service-layer struct, but
// never on this serialization step, so the field was silently dropped from the
// HTTP response (file-level pin always reverted to latest). This test covers that
// exact gap.
func TestMapDocumentListItemIncludesPipelineVersionID(t *testing.T) {
	pinned := "v-pinned-123"
	pipelineID := "canvas-1"
	doc := &entity.DocumentListItem{
		ID:                "doc-1",
		KbID:              "kb-1",
		PipelineID:        &pipelineID,
		PipelineVersionID: &pinned,
	}
	item := mapDocumentListItem(doc, map[string]interface{}{}, nil)

	got, ok := item["pipeline_version_id"]
	if !ok {
		t.Fatalf("mapDocumentListItem must emit pipeline_version_id; got keys without it")
	}
	if got != pinned {
		t.Fatalf("pipeline_version_id value mismatch: got %v want %v", got, pinned)
	}
	if item["pipeline_id"] != pipelineID {
		t.Fatalf("pipeline_id mapping regressed: %v", item["pipeline_id"])
	}
}

func TestMapDocumentListItemEmitsProcessBeginTime(t *testing.T) {
	begin := time.Date(2026, 12, 24, 5, 48, 56, 0, time.UTC)
	doc := &entity.DocumentListItem{
		ID:             "doc-1",
		KbID:           "kb-1",
		ProcessBeginAt: &begin,
	}
	item := mapDocumentListItem(doc, map[string]interface{}{}, nil)

	if got, ok := item["process_begin_time"].(int64); !ok || got != begin.UnixMilli() {
		t.Fatalf("process_begin_time = %v, want %d", item["process_begin_time"], begin.UnixMilli())
	}
	unstarted := mapDocumentListItem(&entity.DocumentListItem{ID: "doc-2", KbID: "kb-1"}, map[string]interface{}{}, nil)
	if got := unstarted["process_begin_time"]; got != int64(0) {
		t.Fatalf("unstarted process_begin_time = %v, want 0", got)
	}
}

type featureDeniedPreviewService struct{ *fakeDocumentService }

func (*featureDeniedPreviewService) GetDocumentPreview(context.Context, string) (*document.DocumentPreview, error) {
	return nil, fmt.Errorf("extract preview: %w", license.ErrFeatureDisabled)
}

func TestGetDocumentPreviewFeatureDisabled(t *testing.T) {
	h := &DocumentHandler{documentService: &featureDeniedPreviewService{&fakeDocumentService{}}}
	c, w := setupGinContextWithUser(http.MethodGet, "/api/v1/documents/doc-1/preview", "")
	c.Params = gin.Params{{Key: "id", Value: "doc-1"}}
	h.GetDocumentPreview(c)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var body struct {
		Code    common.ErrorCode `json:"code"`
		Message string           `json:"message"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != common.CodeForbidden || !strings.Contains(body.Message, license.ErrFeatureDisabled.Error()) {
		t.Fatalf("body=%+v", body)
	}
}

// TestResyncDatasetHandler pins the route contract: the dataset id reaches the
// service and the response carries its counts.
func TestResyncDatasetHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := &fakeDocumentService{
		resyncResult: &document.ResyncDatasetResponse{
			DatasetID: "kb-1", Total: 7, Authorized: 6, Started: 6, Batches: []document.ResyncBatch{{Offset: 0, Started: 6}},
		},
	}
	h := NewDocumentHandler(fake, nil, nil)
	r := gin.New()
	r.POST("/api/v1/datasets/:dataset_id/documents/resync", func(c *gin.Context) {
		c.Set("user", &entity.User{ID: "user-1"})
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user-1", "tenant-1"))
		h.ResyncDataset(c)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/datasets/kb-1/documents/resync", strings.NewReader(`{"delete":true}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	var body struct {
		Code int                             `json:"code"`
		Data *document.ResyncDatasetResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != 0 || body.Data == nil {
		t.Fatalf("response = %s", rec.Body.String())
	}
	if !fake.resyncCalled || fake.resyncDatasetID != "kb-1" {
		t.Fatalf("service called=%t dataset=%q", fake.resyncCalled, fake.resyncDatasetID)
	}
	if body.Data.Started != 6 || body.Data.Total != 7 {
		t.Fatalf("data = %#v", body.Data)
	}
}

type fakeFileUploadService struct {
	called bool
	infos  []map[string]interface{}
	code   common.ErrorCode
	err    error
}

func (f *fakeFileUploadService) UploadDocumentInfos(ctx context.Context, files []*multipart.FileHeader) ([]map[string]interface{}, common.ErrorCode, error) {
	f.called = true
	return f.infos, f.code, f.err
}

func (f *fakeFileUploadService) UploadDocumentInfoByURL(ctx context.Context, rawURL string) (map[string]interface{}, common.ErrorCode, error) {
	return nil, common.CodeSuccess, nil
}

func getTempFilePath(f multipart.File) string {
	if n, ok := f.(interface{ Name() string }); ok {
		return n.Name()
	}
	v := reflect.ValueOf(f)
	if v.Kind() == reflect.Struct {
		closerField := v.FieldByName("Closer")
		if closerField.IsValid() && !closerField.IsNil() {
			if n, ok := closerField.Interface().(interface{ Name() string }); ok {
				return n.Name()
			}
		}
	}
	return ""
}

func useUploadDB(t *testing.T) {
	t.Helper()
	previous := dao.DB
	dao.DB = setupUploadHandlerDB(t, "normal")
	t.Cleanup(func() { dao.DB = previous })
	if err := testsupport.PrepareEnterprisePermissionFixture(dao.DB, "tenant-1", "user-1", "owner-1"); err != nil {
		t.Fatalf("prepare upload permission fixture: %v", err)
	}
}

func spooledTempPath(t *testing.T, c *gin.Context, field string) string {
	t.Helper()
	if err := c.Request.ParseMultipartForm(1); err != nil {
		t.Fatalf("parse multipart form: %v", err)
	}
	f, err := c.Request.MultipartForm.File[field][0].Open()
	if err != nil {
		t.Fatalf("open multipart part %q: %v", field, err)
	}
	defer f.Close()
	tempPath := getTempFilePath(f)
	if tempPath == "" {
		t.Fatal("spooled multipart file does not expose a temp path")
	}
	if _, err := os.Stat(tempPath); err != nil {
		t.Fatalf("spooled temp file missing before handler: %v", err)
	}
	return tempPath
}

func requireTempFileGone(t *testing.T, tempPath string) {
	t.Helper()
	if _, err := os.Stat(tempPath); !os.IsNotExist(err) {
		t.Fatalf("spooled temp file still present after handler, stat err: %v", err)
	}
}

func requireUploadSuccess(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, `"code":0`) {
		t.Fatalf("upload did not succeed: status=%d body=%s", w.Code, body)
	}
}

// TestUploadDocumentsHandler_LocalCleansUpMultipartTempFiles verifies that
// temporary files spooled to disk during local document upload are removed.
func TestUploadDocumentsHandler_LocalCleansUpMultipartTempFiles(t *testing.T) {
	useUploadDB(t)
	fake := &fakeDocumentService{
		uploadLocalData: []map[string]interface{}{{"id": "cleanup-local"}},
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}
	c, w := setupUploadContext(t, "/api/v1/datasets/ds-1/documents?type=local", nil, "local.txt", []byte("local upload spooled to disk"))
	tempPath := spooledTempPath(t, c, "file")

	h.UploadDocuments(c)

	requireUploadSuccess(t, w)
	if fake.uploadLocalKB == nil {
		t.Fatal("local upload service was not called")
	}
	requireTempFileGone(t, tempPath)
}

// TestUploadInfoHandler_CleansUpMultipartTempFiles verifies that temporary files
// spooled to disk during document info uploads are removed.
func TestUploadInfoHandler_CleansUpMultipartTempFiles(t *testing.T) {
	fakeUpload := &fakeFileUploadService{
		infos: []map[string]interface{}{{"id": "cleanup-info"}},
		code:  common.CodeSuccess,
	}
	h := &DocumentHandler{fileService: fakeUpload}
	c, w := setupUploadContext(t, "/api/v1/documents/upload", nil, "info.txt", []byte("info upload spooled to disk"))
	tempPath := spooledTempPath(t, c, "file")

	h.UploadInfo(c)

	requireUploadSuccess(t, w)
	if !fakeUpload.called {
		t.Fatal("UploadDocumentInfos was not called")
	}
	requireTempFileGone(t, tempPath)
}

// TestUploadDocumentsHandler_WebCleansUpMultipartTempFiles verifies that
// temporary files spooled to disk during web document uploads are removed.
func TestUploadDocumentsHandler_WebCleansUpMultipartTempFiles(t *testing.T) {
	useUploadDB(t)
	fake := &fakeDocumentService{
		uploadWebData: map[string]interface{}{"id": "cleanup-web"},
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}
	c, w := setupUploadContext(t, "/api/v1/datasets/ds-1/documents?type=web", map[string]string{
		"name": "cleanup_web",
		"url":  "https://example.com/page",
	}, "attachment.bin", []byte("web upload attachment spooled to disk"))
	tempPath := spooledTempPath(t, c, "file")

	h.UploadDocuments(c)

	requireUploadSuccess(t, w)
	if !fake.uploadWebCalled {
		t.Fatal("web upload service was not called")
	}
	requireTempFileGone(t, tempPath)
}
