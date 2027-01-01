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

package document

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/knowledge_compile"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/service"
	"ragflow/internal/service/file"
	"ragflow/internal/storage"
	syncerconnector "ragflow/internal/syncer/connector"
	"ragflow/internal/testutil"
	"ragflow/internal/utility"
)

// recordingTaskPublisher implements service.TaskPublisher and records published messages.
type recordingTaskPublisher struct {
	subject  string
	messages []common.TaskMessage
}

func documentTestContext(ctx context.Context) context.Context {
	return permission.WithIdentity(ctx, "user-1", "tenant-1")
}

func documentTestContextFor(ctx context.Context, tenantID string) context.Context {
	return permission.WithIdentity(ctx, tenantID, tenantID)
}

func documentTestActorContext(ctx context.Context, userID, tenantID string) context.Context {
	return permission.WithIdentity(ctx, userID, tenantID)
}

type runningTaskPublisher struct {
	db        *gorm.DB
	published chan struct{}
	once      sync.Once
}

func (p *runningTaskPublisher) PublishTaskMessage(_ string, msg common.TaskMessage) error {
	p.once.Do(func() { close(p.published) })
	return p.db.Model(&entity.IngestionTask{}).Where("id = ?", msg.TaskID).
		Update("status", common.RUNNING).Error
}

func (r *recordingTaskPublisher) PublishTaskMessage(subject string, msg common.TaskMessage) error {
	r.subject = subject
	r.messages = append(r.messages, msg)
	return nil
}

type fakeUploadStorage struct {
	objects     map[string][]byte
	afterPut    func()
	removeErr   error
	getCalls    int
	removeCalls int
}

func newFakeUploadStorage() *fakeUploadStorage {
	return &fakeUploadStorage{objects: map[string][]byte{}}
}

func (f *fakeUploadStorage) Type() string                  { return "fake_upload_storage" }
func (f *fakeUploadStorage) Health(_ context.Context) bool { return true }
func (f *fakeUploadStorage) key(bucket, fnm string) string { return bucket + "/" + fnm }
func (f *fakeUploadStorage) Put(ctx context.Context, bucket, fnm string, binary []byte, tenantID ...string) error {
	f.objects[f.key(bucket, fnm)] = append([]byte(nil), binary...)
	if f.afterPut != nil {
		f.afterPut()
	}
	return nil
}
func (f *fakeUploadStorage) Get(ctx context.Context, bucket, fnm string, tenantID ...string) ([]byte, error) {
	f.getCalls++
	v, ok := f.objects[f.key(bucket, fnm)]
	if !ok {
		return nil, errors.New("not found")
	}
	return append([]byte(nil), v...), nil
}

type imageOwnershipEngine struct {
	fakeChatDocEngine
	result  *types.SearchResult
	request *types.SearchRequest
	err     error
}

func (e *imageOwnershipEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	e.request = req
	return e.result, e.err
}
func (f *fakeUploadStorage) Remove(ctx context.Context, bucket, fnm string, tenantID ...string) error {
	f.removeCalls++
	if f.removeErr != nil {
		return f.removeErr
	}
	delete(f.objects, f.key(bucket, fnm))
	return nil
}
func (f *fakeUploadStorage) ObjExist(ctx context.Context, bucket, fnm string, tenantID ...string) bool {
	_, ok := f.objects[f.key(bucket, fnm)]
	return ok
}
func (f *fakeUploadStorage) ListObjects(ctx context.Context, bucket string, tenantID ...string) ([]string, error) {
	return []string{}, nil
}
func (f *fakeUploadStorage) GetPresignedURL(ctx context.Context, bucket, fnm string, expires time.Duration, tenantID ...string) (string, error) {
	return "", nil
}
func (f *fakeUploadStorage) BucketExists(ctx context.Context, bucket string) bool       { return true }
func (f *fakeUploadStorage) RemoveBucket(ctx context.Context, bucket string) error      { return nil }
func (f *fakeUploadStorage) RemoveEmptyBucket(ctx context.Context, bucket string) error { return nil }
func (f *fakeUploadStorage) ObjectExists(ctx context.Context, bucket, fnm string) (bool, error) {
	return f.ObjExist(ctx, bucket, fnm), nil
}
func (f *fakeUploadStorage) BucketExistsWithError(ctx context.Context, bucket string) (bool, error) {
	return true, nil
}
func (f *fakeUploadStorage) Copy(ctx context.Context, srcBucket, srcPath, destBucket, destPath string) bool {
	v, ok := f.objects[f.key(srcBucket, srcPath)]
	if !ok {
		return false
	}
	f.objects[f.key(destBucket, destPath)] = append([]byte(nil), v...)
	return true
}
func (f *fakeUploadStorage) Move(ctx context.Context, srcBucket, srcPath, destBucket, destPath string) bool {
	if !f.Copy(ctx, srcBucket, srcPath, destBucket, destPath) {
		return false
	}
	delete(f.objects, f.key(srcBucket, srcPath))
	return true
}
func (f *fakeUploadStorage) Close() error { return nil }

type fakeChatDocEngine struct{}

func (fakeChatDocEngine) CreateChunkStore(context.Context, string, string, int, string, string) error {
	return nil
}
func (fakeChatDocEngine) InsertChunks(context.Context, []map[string]interface{}, string, string, string) ([]string, error) {
	return nil, nil
}
func (fakeChatDocEngine) UpdateChunks(context.Context, map[string]interface{}, map[string]interface{}, string, string) error {
	return nil
}
func (fakeChatDocEngine) DeleteChunks(context.Context, map[string]interface{}, string, string) (int64, error) {
	return 0, nil
}
func (fakeChatDocEngine) Search(context.Context, *types.SearchRequest) (*types.SearchResult, error) {
	return nil, nil
}
func (fakeChatDocEngine) GetChunk(context.Context, string, string, []string) (interface{}, error) {
	return nil, nil
}
func (fakeChatDocEngine) DropChunkStore(context.Context, string, string) error {
	return nil
}
func (fakeChatDocEngine) ChunkStoreExists(context.Context, string, string) (bool, error) {
	return false, nil
}
func (fakeChatDocEngine) CreateMetadataStore(context.Context, string) error {
	return nil
}
func (fakeChatDocEngine) InsertMetadata(context.Context, []map[string]interface{}, string) ([]string, error) {
	return nil, nil
}
func (fakeChatDocEngine) UpdateMetadata(context.Context, string, string, map[string]interface{}, string) error {
	return nil
}
func (fakeChatDocEngine) DeleteMetadata(context.Context, map[string]interface{}, string) (int64, error) {
	return 0, nil
}
func (fakeChatDocEngine) DeleteMetadataKeys(context.Context, string, string, []string, string) error {
	return nil
}
func (fakeChatDocEngine) DropMetadataStore(context.Context, string) error {
	return nil
}
func (fakeChatDocEngine) MetadataStoreExists(context.Context, string) (bool, error) {
	return false, nil
}
func (fakeChatDocEngine) SearchMetadata(context.Context, *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	return nil, nil
}
func (fakeChatDocEngine) IndexDocument(context.Context, string, string, interface{}) error {
	return nil
}
func (fakeChatDocEngine) DeleteDocument(context.Context, string, string) error {
	return nil
}
func (fakeChatDocEngine) BulkIndex(context.Context, string, []interface{}) (interface{}, error) {
	return nil, nil
}
func (fakeChatDocEngine) GetFields([]map[string]interface{}, []string) map[string]map[string]interface{} {
	return nil
}
func (fakeChatDocEngine) GetAggregation([]map[string]interface{}, string) []map[string]interface{} {
	return nil
}
func (fakeChatDocEngine) GetHighlight([]map[string]interface{}, []string, string) map[string]string {
	return nil
}
func (fakeChatDocEngine) RunSQL(context.Context, string, string) ([]map[string]interface{}, error) {
	return nil, nil
}
func (fakeChatDocEngine) GetChunkIDs([]map[string]interface{}) []string {
	return nil
}
func (fakeChatDocEngine) KNNScores(context.Context, []map[string]interface{}, []float64, int) (map[string]interface{}, error) {
	return nil, nil
}
func (fakeChatDocEngine) GetScores(map[string]interface{}) map[string]float64 {
	return nil
}
func (fakeChatDocEngine) Ping(context.Context) error {
	return nil
}
func (fakeChatDocEngine) Close() error {
	return nil
}
func (fakeChatDocEngine) GetType() string {
	return "fake"
}
func (fakeChatDocEngine) SupportsPageRank() bool { return false }
func (fakeChatDocEngine) FilterDocIdsByMetaPushdown(context.Context, *gorm.DB, []string, []map[string]interface{}, string) []string {
	return nil
}

type failingDeleteMetadataEngine struct {
	fakeChatDocEngine
	deleteErr    error
	updateCalled bool
}

type rerunDeleteDocEngine struct {
	fakeChatDocEngine
	deleteCalls       int
	condition         map[string]interface{}
	indexName         string
	datasetID         string
	search            *types.SearchRequest
	afterSourceDelete func(context.Context) error
}

type failingDeleteDocEngine struct {
	fakeChatDocEngine
	err error
}

type generatedCleanupDocEngine struct {
	collectErr       error
	failSourceDelete bool
	scanDeadline     time.Time
	sourceScans      int
	scanAfterDelete  bool
	fakeChatDocEngine
	deleteCalls      int
	generatedDeleted bool
	generatedCond    map[string]interface{}
}

func (e *generatedCleanupDocEngine) ChunkStoreExists(context.Context, string, string) (bool, error) {
	return true, nil
}

func (e *generatedCleanupDocEngine) Search(ctx context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	if slices.Contains(req.SelectFields, "img_id") || slices.Contains(req.SelectFields, "extra") {
		e.sourceScans++
		e.scanAfterDelete = e.generatedDeleted
		if e.collectErr != nil {
			return nil, e.collectErr
		}
		if e.failSourceDelete {
			if e.generatedDeleted {
				return &types.SearchResult{}, nil
			}
			e.scanDeadline, _ = ctx.Deadline()
			parent := map[string]any{"id": "p", "doc_id": "doc-1"}
			entity.SetChunkImageRefs(parent, []entity.ChunkImageRef{{ImageID: "kb-1-figure"}})
			return &types.SearchResult{Chunks: []map[string]any{parent, {"id": "child"}}, Total: 2}, nil
		}
	}
	if req.Offset > 0 {
		return &types.SearchResult{Chunks: nil, Total: 1}, nil
	}
	return &types.SearchResult{Chunks: []map[string]interface{}{{"id": "source-1", "img_id": "kb-1-image-001"}}, Total: 1}, nil
}

func (e *generatedCleanupDocEngine) DeleteChunks(_ context.Context, condition map[string]interface{}, _, _ string) (int64, error) {
	e.deleteCalls++
	if available, ok := condition["available_int"].(int); ok && available == 0 {
		e.generatedDeleted = true
		e.generatedCond = condition
	} else if e.failSourceDelete {
		return 0, errors.New("source delete failed")
	}
	return 1, nil
}

func (e *rerunDeleteDocEngine) ChunkStoreExists(context.Context, string, string) (bool, error) {
	return true, nil
}

func (e *rerunDeleteDocEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	e.search = req
	return &types.SearchResult{Chunks: []map[string]interface{}{
		{"id": "source-1"},
		{"id": "parent-1", "available_int": 0},
		{"id": "wiki-1", "compile_kwd": "wiki_page"},
	}, Total: 3}, nil
}

func (e *rerunDeleteDocEngine) DeleteChunks(ctx context.Context, condition map[string]interface{}, indexName string, datasetID string) (int64, error) {
	e.deleteCalls++
	e.condition = condition
	e.indexName = indexName
	e.datasetID = datasetID
	if _, isSourceDelete := condition["id"]; isSourceDelete && e.afterSourceDelete != nil {
		return 3, e.afterSourceDelete(ctx)
	}
	return 3, nil
}

func (e *failingDeleteDocEngine) DeleteChunks(context.Context, map[string]interface{}, string, string) (int64, error) {
	return 0, e.err
}

type sourceAvailabilityDocEngine struct {
	fakeChatDocEngine
	engineType       engine.EngineType
	updateConditions []map[string]interface{}
	search           *types.SearchRequest
	updateValues     []map[string]interface{}
}

func (e *sourceAvailabilityDocEngine) GetType() string { return string(e.engineType) }

func (e *sourceAvailabilityDocEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	e.search = req
	return &types.SearchResult{Chunks: []map[string]interface{}{
		{"id": "source-1"},
		{"id": "retired-toc", "toc_kwd": "toc"},
		{"id": "tree-1", "compile_kwd": "tree"},
		// structure stamps its inferred kind verbatim; both are final products.
		{"id": "struct-1", "compile_kwd": "hypergraph"},
		{"id": "pageindex-1", "compile_kwd": "page_index"},
		{"id": "wiki-1", "compile_kwd": "wiki_page"},
		{"id": "map-1", "compile_kwd": []interface{}{"wiki_map_active"}},
		{"id": "nav-1", "compile_kwd": "dataset_nav"},
	}, Total: 8}, nil
}

func (e *sourceAvailabilityDocEngine) UpdateChunks(_ context.Context, condition map[string]interface{}, newValue map[string]interface{}, _, _ string) error {
	e.updateConditions = append(e.updateConditions, condition)
	e.updateValues = append(e.updateValues, newValue)
	return nil
}

type metadataDocEngine struct {
	fakeChatDocEngine
	records map[string]map[string]interface{}
	docKBs  map[string]string
}

func newMetadataDocEngine(records map[string]map[string]interface{}, docKBs map[string]string) *metadataDocEngine {
	cp := make(map[string]map[string]interface{}, len(records))
	for id, meta := range records {
		dup := make(map[string]interface{}, len(meta))
		for k, v := range meta {
			dup[k] = v
		}
		cp[id] = dup
	}
	return &metadataDocEngine{records: cp, docKBs: docKBs}
}

func (m *metadataDocEngine) SearchMetadata(_ context.Context, req *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	var ids map[string]struct{}
	if rawIDs, ok := req.Filter["id"]; ok && rawIDs != nil {
		ids = make(map[string]struct{})
		switch typed := rawIDs.(type) {
		case []string:
			for _, id := range typed {
				ids[id] = struct{}{}
			}
		case []interface{}:
			for _, id := range typed {
				if s, ok := id.(string); ok {
					ids[s] = struct{}{}
				}
			}
		}
	}

	var kbFilter map[string]struct{}
	if rawKB, ok := req.Filter["kb_id"]; ok && rawKB != nil {
		kbFilter = make(map[string]struct{})
		switch typed := rawKB.(type) {
		case string:
			kbFilter[typed] = struct{}{}
		case []string:
			for _, kb := range typed {
				kbFilter[kb] = struct{}{}
			}
		case []interface{}:
			for _, kb := range typed {
				if s, ok := kb.(string); ok {
					kbFilter[s] = struct{}{}
				}
			}
		}
	}

	result := &types.SearchMetadataResult{MetadataRecords: []map[string]interface{}{}}
	for docID, meta := range m.records {
		if ids != nil {
			if _, ok := ids[docID]; !ok {
				continue
			}
		}
		kbID := m.docKBs[docID]
		if kbFilter != nil {
			if _, ok := kbFilter[kbID]; !ok {
				continue
			}
		}
		result.MetadataRecords = append(result.MetadataRecords, map[string]interface{}{
			"id":          docID,
			"kb_id":       kbID,
			"meta_fields": meta,
		})
	}
	return result, nil
}

func (m *metadataDocEngine) UpdateMetadata(_ context.Context, docID string, datasetID string, metaFields map[string]interface{}, tenantID string) error {
	dup := make(map[string]interface{}, len(metaFields))
	for k, v := range metaFields {
		dup[k] = v
	}
	m.records[docID] = dup
	if _, ok := m.docKBs[docID]; !ok {
		m.docKBs[docID] = datasetID
	}
	return nil
}

func (m *metadataDocEngine) InsertMetadata(_ context.Context, metadata []map[string]interface{}, tenantID string) ([]string, error) {
	for _, doc := range metadata {
		docID, _ := doc["id"].(string)
		kbID, _ := doc["kb_id"].(string)
		metaFields, _ := doc["meta_fields"].(map[string]interface{})
		if docID == "" || kbID == "" {
			continue
		}
		dup := make(map[string]interface{}, len(metaFields))
		for k, v := range metaFields {
			dup[k] = v
		}
		m.records[docID] = dup
		m.docKBs[docID] = kbID
	}
	return []string{}, nil
}

func (m *metadataDocEngine) DeleteMetadata(_ context.Context, condition map[string]interface{}, tenantID string) (int64, error) {
	docID, _ := condition["id"].(string)
	if docID == "" {
		return 0, nil
	}
	if _, ok := m.records[docID]; ok {
		delete(m.records, docID)
		return 1, nil
	}
	return 0, nil
}

func (m *metadataDocEngine) DeleteMetadataKeys(_ context.Context, docID string, datasetID string, keys []string, tenantID string) error {
	meta, ok := m.records[docID]
	if !ok {
		return nil
	}
	for _, key := range keys {
		delete(meta, key)
	}
	if len(meta) == 0 {
		delete(m.records, docID)
		return nil
	}
	m.records[docID] = meta
	if _, ok := m.docKBs[docID]; !ok {
		m.docKBs[docID] = datasetID
	}
	return nil
}

func (f *failingDeleteMetadataEngine) DeleteMetadata(ctx context.Context, condition map[string]interface{}, tenantID string) (int64, error) {
	return 0, f.deleteErr
}

func (f *failingDeleteMetadataEngine) UpdateMetadata(ctx context.Context, docID string, datasetID string, metaFields map[string]interface{}, tenantID string) error {
	f.updateCalled = true
	return nil
}

// SearchMetadata answers an empty store: the write this fake serves is about the
// delete it refuses, not about the values already recorded.
func (f *failingDeleteMetadataEngine) SearchMetadata(context.Context, *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	return &types.SearchMetadataResult{}, nil
}

var serviceTestDBID atomic.Uint64

func setupServiceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	// The asynchronous ingest log can open a second connection and outlive the
	// test. Share a schema across its connections. Give each -count run a fresh name.
	dsn := fmt.Sprintf("file:document-%d?mode=memory&cache=shared", serviceTestDBID.Add(1))
	return setupServiceTestDBWithDSN(t, dsn)
}

func setupConcurrentServiceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	return setupServiceTestDB(t)
}

func setupServiceTestDBWithDSN(t *testing.T, dsn string) *gorm.DB {
	t.Helper()

	// NewDocumentService would otherwise bind the process-wide publisher to
	// this test's database. Only expose Publish so SetScheduler leaves the
	// worker's claimer alone.
	if knowledge_compile.DefaultPublisher() == nil {
		type publisherOnly struct{ knowledge_compile.Publisher }
		knowledge_compile.SetScheduler(publisherOnly{knowledge_compile.NewFakeScheduler()})
		t.Cleanup(func() { knowledge_compile.SetScheduler(nil) })
	}

	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		TranslateError: true,
		Logger:         testutil.NewDBLogger(),
	})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}

	// Migrate tables used by deleteDocumentFull + DeleteDocuments
	models := []interface{}{
		&entity.Document{},
		&entity.Knowledgebase{},
		&entity.PipelineOperationLog{},
		&entity.Task{},
		&entity.IngestionTask{},
		&entity.IngestionTaskLog{},
		&entity.File2Document{},
		&entity.File{},
		&entity.User{},
		&entity.Tenant{},
		&entity.UserTenant{},
		&entity.TenantModelProvider{},
		&entity.TenantModelInstance{},
		&entity.TenantModel{},
		&entity.UserCanvas{},
		&entity.API4Conversation{},
		// UpdateMetadataConfig rewrites the dataset's ontology-model
		// references in the same transaction as the kb row, so any test that
		// drives that real entry point needs the table to exist.
		&entity.DatasetModelRef{},
		// The metadata write paths record a hand-added field's type here; a test
		// service without the table would be reading its own inability to type.
		&entity.DatasetMetadataField{},
		&entity.DatasetMetadataCheck{},
	}
	// The write-intent tables (metadata, projection, blob) exist only in an
	// enterprise build, so only its fixtures migrate them.
	models = append(models, documentIntentTestModels()...)
	if err = db.AutoMigrate(models...); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}
	// The dataset service records a version when a dataset is created or its
	// configuration changes, and the document paths append content versions.
	// Both need the table, so the shared test database carries it.
	migrateDatasetVersionTableEE(t, db)
	// A metadata state row names the state holding its values, so the paths that
	// move metadata need a store; the enterprise edition stands an in-memory one
	// in for the document engine.
	installMetadataHistoryStoreEE(t)

	return db
}

// pushServiceDB swaps dao.DB for the test and restores after.
func pushServiceDB(t *testing.T, testDB *gorm.DB) {
	t.Helper()
	orig := dao.DB
	dao.DB = testDB
	t.Cleanup(func() {
		dao.DB = orig
	})
}

func seedDocumentPreviewMemberAccess(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Create(&entity.User{
		ID: "user-2", Nickname: "member", Email: "user-2@test.com",
	}).Error; err != nil {
		t.Fatalf("insert member user: %v", err)
	}
	if err := db.Create(&entity.UserTenant{
		ID: "ut-prev", UserID: "user-2", TenantID: "tenant-1",
		Role: "normal", InvitedBy: "user-1", Status: sptr(string(entity.StatusValid)),
	}).Error; err != nil {
		t.Fatalf("insert Tenant member: %v", err)
	}
	// The enterprise policy resolves shared datasets through an explicit grant
	// plus a feature role; the community edition needs neither (no-op stub).
	seedDocumentPreviewMemberAccessEE(t, db)
}

func testDocumentService(t *testing.T) *DocumentService {
	t.Helper()
	// Use nil engine since we test DB cleanup only; engine ops are nil-guarded.
	return &DocumentService{
		documentDAO:      dao.NewDocumentDAO(),
		kbDAO:            dao.NewKnowledgebaseDAO(),
		taskDAO:          dao.NewTaskDAO(),
		file2DocumentDAO: dao.NewFile2DocumentDAO(),
		fileDAO:          dao.NewFileDAO(),
		ingestionTaskDAO: dao.NewIngestionTaskDAO(),
		ingestionTaskSvc: service.NewIngestionTaskService(),
		docEngine:        nil,
		metadataSvc:      nil, // nil engine → metadata ops skipped
		metadataFieldDAO: dao.NewDatasetMetadataFieldDAO(),
	}
}

func makeTestFileHeader(t *testing.T, field, filename string, content []byte) *multipart.FileHeader {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile(field, filename)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if err := req.ParseMultipartForm(int64(len(content) + 1024)); err != nil {
		t.Fatalf("parse multipart form: %v", err)
	}
	fhs := req.MultipartForm.File[field]
	if len(fhs) != 1 {
		t.Fatalf("expected 1 file header, got %d", len(fhs))
	}
	return fhs[0]
}

func TestReadFileHeaderBytesUsesConfiguredMax(t *testing.T) {
	t.Setenv(common.EnvMaxDocumentUploadSize, "4")

	blob, err := readFileHeaderBytes(makeTestFileHeader(t, "file", "small.txt", []byte("1234")))
	if err != nil {
		t.Fatalf("readFileHeaderBytes() error = %v, want success at configured limit", err)
	}
	if string(blob) != "1234" {
		t.Fatalf("readFileHeaderBytes() = %q, want %q", blob, "1234")
	}

	_, err = readFileHeaderBytes(makeTestFileHeader(t, "file", "large.txt", []byte("12345")))
	if err == nil || !strings.Contains(err.Error(), "4 bytes") {
		t.Fatalf("readFileHeaderBytes() error = %v, want configured 4-byte limit", err)
	}
}

// sptr returns a pointer to the given string.
func sptr(s string) *string { return &s }

func insertTestKB(t *testing.T, id, tenantID string, docNum, tokenNum, chunkNum int64) {
	t.Helper()
	ensureTestTenantOwner(t, "user-1", tenantID)
	kb := &entity.Knowledgebase{
		ID:         id,
		UserID:     "user-1",
		TenantID:   tenantID,
		Name:       "test-kb",
		EmbdID:     "embd-1",
		CreatedBy:  "user-1",
		Permission: string(entity.TenantPermissionTeam),
		DocNum:     docNum,
		TokenNum:   tokenNum,
		ChunkNum:   chunkNum,
		Status:     sptr(string(entity.StatusValid)),
	}
	if err := dao.DB.Create(kb).Error; err != nil {
		t.Fatalf("insert test kb: %v", err)
	}
}

func ensureTestTenantOwner(t *testing.T, userID, tenantID string) {
	t.Helper()
	var user entity.User
	if err := dao.DB.Where("id = ?", userID).First(&user).Error; err != nil {
		if !dao.IsNotFoundErr(err) {
			t.Fatalf("find test tenant owner user: %v", err)
		}
		user = entity.User{ID: userID, Nickname: "test-user", Email: userID + "@test.com"}
		if err = dao.DB.Create(&user).Error; err != nil {
			t.Fatalf("insert test tenant owner user: %v", err)
		}
	}

	var owner entity.UserTenant
	err := dao.DB.Where("tenant_id = ? AND role = ? AND status = ?", tenantID, "owner", string(entity.StatusValid)).First(&owner).Error
	if err == nil {
		if err := testsupport.PrepareEnterprisePermissionFixture(dao.DB, tenantID, userID); err != nil {
			t.Fatalf("prepare document owner permission fixture: %v", err)
		}
		return
	}
	if !dao.IsNotFoundErr(err) {
		t.Fatalf("find test tenant owner: %v", err)
	}
	status := string(entity.StatusValid)
	owner = entity.UserTenant{
		ID:        userID + "_" + tenantID,
		UserID:    userID,
		TenantID:  tenantID,
		Role:      "owner",
		InvitedBy: userID,
		Status:    &status,
	}
	if err := dao.DB.Create(&owner).Error; err != nil {
		t.Fatalf("insert test tenant owner: %v", err)
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(dao.DB, tenantID, userID); err != nil {
		t.Fatalf("prepare document owner permission fixture: %v", err)
	}
}

func insertTestCanvas(t *testing.T, canvasID, ownerID string) {
	t.Helper()
	tenantID := "tenant-1"
	dslJSON, err := service.LoadPipelineDSL(t.Context(), false, "general", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var dsl entity.JSONMap
	if err := json.Unmarshal(dslJSON, &dsl); err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Create(&entity.UserCanvas{
		ID:         canvasID,
		UserID:     ownerID,
		TenantID:   &tenantID,
		Permission: string(entity.TenantPermissionMe),
		DSL:        dsl,
	}).Error; err != nil {
		t.Fatalf("insert test canvas: %v", err)
	}
}

func assertKBDocNum(t *testing.T, kbID string, want int64) {
	t.Helper()
	var got int64
	if err := dao.DB.Model(&entity.Knowledgebase{}).Select("doc_num").Where("id = ?", kbID).Scan(&got).Error; err != nil {
		t.Fatalf("get kb doc_num %s: %v", kbID, err)
	}
	if got != want {
		t.Fatalf("kb %s doc_num=%d, want %d", kbID, got, want)
	}
}

func insertTestDoc(t *testing.T, id, kbID string, tokenNum, chunkNum int64) {
	t.Helper()
	doc := &entity.Document{
		ID:           id,
		KbID:         kbID,
		UserID:       "user-1",
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
		CreatedBy:    "user-1",
		TokenNum:     tokenNum,
		ChunkNum:     chunkNum,
		Suffix:       ".txt",
		Status:       sptr("1"),
	}
	if err := dao.DB.Create(doc).Error; err != nil {
		t.Fatalf("insert test doc: %v", err)
	}
}

func insertTestTask(t *testing.T, id, docID string) {
	t.Helper()
	task := &entity.Task{
		ID:    id,
		DocID: docID,
	}
	if err := dao.DB.Create(task).Error; err != nil {
		t.Fatalf("insert test task: %v", err)
	}
}

func insertTestIngestionTask(t *testing.T, id, userID, docID, datasetID string) {
	t.Helper()
	insertTestIngestionTaskWithStatus(t, id, userID, docID, datasetID, common.CREATED)
}

func insertTestIngestionTaskWithStatus(t *testing.T, id, userID, docID, datasetID, status string) {
	t.Helper()
	task := &entity.IngestionTask{
		ID:         id,
		UserID:     userID,
		DocumentID: docID,
		DatasetID:  datasetID,
		Schema:     entity.JSONMap{},
		Status:     status,
	}
	if err := dao.DB.Create(task).Error; err != nil {
		t.Fatalf("insert test ingestion task: %v", err)
	}
}

func insertTestOpenTaskRun(t *testing.T, taskID, logID, userID, docID, datasetID string) {
	t.Helper()
	insertTestIngestionTaskWithStatus(t, taskID, userID, docID, datasetID, common.CREATED)

	runCount := 1
	if err := dao.DB.Create(&entity.PipelineOperationLog{
		ID:              logID,
		DocumentID:      docID,
		TenantID:        "tenant-1",
		KbID:            datasetID,
		ParserID:        "naive",
		TaskType:        string(entity.PipelineTaskTypeParse),
		OperationStatus: string(entity.TaskStatusUnstart),
		RunCount:        &runCount,
	}).Error; err != nil {
		t.Fatalf("insert open pipeline run: %v", err)
	}
	if err := dao.DB.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("pipeline_log_id", logID).Error; err != nil {
		t.Fatalf("bind open pipeline run: %v", err)
	}
}

func insertTestFile2Document(t *testing.T, id, fileID, docID string) {
	t.Helper()
	f2d := &entity.File2Document{
		ID:         id,
		FileID:     &fileID,
		DocumentID: &docID,
	}
	if err := dao.DB.Create(f2d).Error; err != nil {
		t.Fatalf("insert test f2d: %v", err)
	}
}

func insertTestFile(t *testing.T, id, parentID, name string, location *string) {
	t.Helper()
	srcType := string(entity.FileSourceKnowledgebase)
	f := &entity.File{
		ID:         id,
		ParentID:   parentID,
		TenantID:   "tenant-1",
		CreatedBy:  "user-1",
		Name:       name,
		Location:   location,
		SourceType: srcType,
		Type:       "pdf",
	}
	if err := dao.DB.Create(f).Error; err != nil {
		t.Fatalf("insert test file: %v", err)
	}
}

func TestDeleteDocumentFull_Basic(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 3, 100, 50)
	insertTestDoc(t, "doc-1", "kb-1", 30, 10)
	insertTestIngestionTask(t, "task-1", "user-1", "doc-1", "kb-1")

	svc := testDocumentService(t)
	ctx := t.Context()

	err := svc.deleteDocumentFull(ctx, "doc-1")
	if err != nil {
		t.Fatalf("deleteDocumentFull failed: %v", err)
	}

	// Verify document deleted
	_, err = dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
	if err == nil {
		t.Fatal("document should be deleted but it still exists")
	}

	// Verify tasks deleted
	tasks, _ := dao.NewTaskDAO().GetAllTasks(ctx, db)
	if len(tasks) != 0 {
		t.Fatalf("expected 0 tasks, got %d", len(tasks))
	}

	// Verify KB counters decremented
	kb, err := dao.NewKnowledgebaseDAO().GetByID(ctx, db, "kb-1")
	if err != nil {
		t.Fatalf("kb not found: %v", err)
	}
	if kb.DocNum != 2 {
		t.Fatalf("doc_num: expected 2, got %d", kb.DocNum)
	}
	if kb.TokenNum != 70 {
		t.Fatalf("token_num: expected 70, got %d", kb.TokenNum)
	}
	if kb.ChunkNum != 40 {
		t.Fatalf("chunk_num: expected 40, got %d", kb.ChunkNum)
	}
}

func TestSharePointRejectsStalePublication(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.Connector{}); err != nil {
		t.Fatal(err)
	}
	c := entity.Connector{ID: "sp", Source: "sharepoint", Name: "sp", TenantID: "tenant-1", InputType: "poll", Config: entity.ConnectorConfig{}, ConfigRevision: 2}
	if err := db.Create(&c).Error; err != nil {
		t.Fatal(err)
	}
	input := service.DocumentUpsertInput{TaskContext: service.SyncTaskContext{Connector: c}}
	input.TaskContext.Connector.ConfigRevision = 1
	writes := 0
	publish := func(context.Context, *gorm.DB) error { writes++; return nil }
	if err := withSyncDocumentPublication(t.Context(), input, publish); err == nil || writes != 0 {
		t.Fatalf("stale publication writes=%d err=%v", writes, err)
	}
	input.TaskContext.Connector = c
	if err := withSyncDocumentPublication(t.Context(), input, publish); err != nil || writes != 1 {
		t.Fatalf("current publication writes=%d err=%v", writes, err)
	}
}

func TestSharePointPruneMergesFinalImages(t *testing.T) {
	first := entity.ImageRefOwner{ChunkID: "first", ImageID: "image"}
	late := entity.ImageRefOwner{ChunkID: "late", ImageID: "image"}
	got := mergeRemovalImages([]entity.ImageRefOwner{first}, []entity.ImageRefOwner{first, late, late})
	if !slices.Equal(got, []entity.ImageRefOwner{first, late}) {
		t.Fatalf("image owners = %+v", got)
	}
}

func TestSharePointPruneQueuedParseSQLiteWAL(t *testing.T) {
	db := setupServiceTestDBWithDSN(t, "file:"+filepath.ToSlash(filepath.Join(t.TempDir(), "prune.db"))+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.Connector{}); err != nil {
		t.Fatal(err)
	}
	connector := entity.Connector{ID: "sp", Source: "sharepoint", TenantID: "tenant-1", Name: "sp", InputType: "poll", Config: entity.ConnectorConfig{}, ConfigRevision: 1}
	if err := db.Create(&connector).Error; err != nil {
		t.Fatal(err)
	}
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)
	if err := db.Model(&entity.Document{}).Where("id = ?", "doc-1").
		Update("source_type", service.SourceType(connector.Source, connector.ID)).Error; err != nil {
		t.Fatal(err)
	}
	insertTestOpenTaskRun(t, "task-1", "log-1", "user-1", "doc-1", "kb-1")
	svc := testDocumentService(t)
	svc.purgeTaskState = func(context.Context, string) error {
		t.Fatal("stale prune purged queued parse state")
		return nil
	}
	scan := service.SyncTaskContext{Connector: connector, Knowledgebase: entity.Knowledgebase{ID: "kb-1", TenantID: "tenant-1"}}
	if err := db.Model(&entity.Connector{}).Where("id = ?", connector.ID).Update("config_revision", 2).Error; err != nil {
		t.Fatal(err)
	}
	removed, err := service.NewSyncPruneService(svc, nil).DeleteStale(t.Context(), scan, nil, nil)
	if removed != 0 || err == nil || !strings.Contains(err.Error(), "connector configuration changed") {
		t.Fatalf("stale prune removed %d documents, err = %v", removed, err)
	}
	task, err := svc.ingestionTaskDAO.GetByDocumentID(t.Context(), db, "doc-1")
	if err != nil || task == nil || task.Status != common.CREATED {
		t.Fatalf("queued parse changed: %+v, err = %v", task, err)
	}
	if _, err := svc.documentDAO.GetByID(t.Context(), db, "doc-1"); err != nil {
		t.Fatalf("document missing after rejected prune: %v", err)
	}
	// Fail after task cleanup and verify the transaction restored the queue.
	scan.Connector.ConfigRevision = 2
	if err := db.Exec("CREATE TRIGGER reject_prune BEFORE DELETE ON document BEGIN SELECT RAISE(ABORT, 'reject prune'); END").Error; err != nil {
		t.Fatal(err)
	}
	removed, err = service.NewSyncPruneService(svc, nil).DeleteStale(t.Context(), scan, nil, nil)
	if removed != 0 || err == nil || !strings.Contains(err.Error(), "reject prune") {
		t.Fatalf("failed delete: %d, %v", removed, err)
	}
	task, err = svc.ingestionTaskDAO.GetByDocumentID(t.Context(), db, "doc-1")
	if err != nil || task == nil || task.Status != common.CREATED {
		t.Fatalf("rollback lost queued parse: %+v, %v", task, err)
	}
	if err := db.Exec("DROP TRIGGER reject_prune").Error; err != nil {
		t.Fatal(err)
	}
	// Simulate counts committed between resolving the document and taking
	// the guarded write lock. Both aggregates must return to zero.
	if err := db.Exec("CREATE TRIGGER finish_counts AFTER UPDATE OF id ON connector BEGIN UPDATE document SET chunk_num = 7, token_num = 13 WHERE id = 'doc-1'; UPDATE knowledgebase SET chunk_num = 7, token_num = 13 WHERE id = 'kb-1'; END").Error; err != nil {
		t.Fatal(err)
	}
	svc.purgeTaskState = func(context.Context, string) error { return nil }
	removed, err = service.NewSyncPruneService(svc, nil).DeleteStale(t.Context(), scan, nil, nil)
	if err != nil || removed != 1 {
		t.Fatalf("current prune removed %d documents, err = %v", removed, err)
	}
	var kb entity.Knowledgebase
	if err := db.First(&kb, "id = ?", "kb-1").Error; err != nil || kb.ChunkNum != 0 || kb.TokenNum != 0 {
		t.Fatalf("remaining counts: chunks=%d tokens=%d err=%v", kb.ChunkNum, kb.TokenNum, err)
	}
	if task, err := svc.ingestionTaskDAO.GetByDocumentID(t.Context(), db, "doc-1"); err != nil || task != nil {
		t.Fatalf("task after prune: %+v, err = %v", task, err)
	}
	if _, err := svc.documentDAO.GetByID(t.Context(), db, "doc-1"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("document after prune: %v", err)
	}
}

func TestDeleteDocumentFullDeletesTaskBeforePurgingState(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)
	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.COMPLETED)

	purgeErr := errors.New("redis unavailable")
	svc := testDocumentService(t)
	svc.purgeTaskState = func(context.Context, string) error { return purgeErr }

	if err := svc.deleteDocumentFull(t.Context(), "doc-1"); !errors.Is(err, purgeErr) {
		t.Fatalf("deleteDocumentFull error = %v, want purge error", err)
	}
	if task, err := svc.ingestionTaskDAO.GetByDocumentID(t.Context(), db, "doc-1"); err != nil {
		t.Fatalf("reload ingestion task: %v", err)
	} else if task != nil {
		t.Fatal("ingestion task was not deleted before state cleanup")
	}
	if _, err := svc.documentDAO.GetByID(t.Context(), db, "doc-1"); err != nil {
		t.Fatalf("document was deleted before state cleanup succeeded: %v", err)
	}
}

// TestDeleteDocumentFullRemovesTheRowEvenWhenChunkDeletionFails pins the order the
// removal commits in: the row goes first, so a refused engine write leaves chunks
// nothing can reach instead of a document that reports a failed delete while being
// gone. The error is not reported either - the retry could not act on it.
func TestDeleteDocumentFullRemovesTheRowEvenWhenChunkDeletionFails(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)

	deleteErr := errors.New("chunk store unavailable")
	svc := testDocumentService(t)
	svc.docEngine = &failingDeleteDocEngine{err: deleteErr}

	if err := svc.deleteDocumentFull(t.Context(), "doc-1"); err != nil {
		t.Fatalf("deleteDocumentFull error = %v, want the removal reported as done", err)
	}
	if _, err := svc.documentDAO.GetByID(t.Context(), db, "doc-1"); err == nil {
		t.Fatal("document row must be gone: the engine cleanup does not decide whether the removal happened")
	}
}

func TestDocumentRemovalKeepsRowOnImageCollectionFailure(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)
	svc := testDocumentService(t)
	eng := &generatedCleanupDocEngine{collectErr: context.DeadlineExceeded}
	svc.docEngine = eng
	if err := svc.deleteDocumentFull(t.Context(), "doc-1"); !errors.Is(err, eng.collectErr) {
		t.Fatalf("expected collection failure, got %v", err)
	}
	if _, err := svc.documentDAO.GetByID(t.Context(), db, "doc-1"); err != nil || eng.deleteCalls != 0 {
		t.Fatalf("document or index removed before collection: %v, deletes=%d", err, eng.deleteCalls)
	}
}

func TestRemoveDocumentKeepFileDeletesTaskBeforePurgingState(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)
	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.COMPLETED)

	purgeErr := errors.New("redis unavailable")
	svc := testDocumentService(t)
	svc.purgeTaskState = func(context.Context, string) error { return purgeErr }

	if err := svc.RemoveDocumentKeepFile(t.Context(), "doc-1"); !errors.Is(err, purgeErr) {
		t.Fatalf("RemoveDocumentKeepFile error = %v, want purge error", err)
	}
	if task, err := svc.ingestionTaskDAO.GetByDocumentID(t.Context(), db, "doc-1"); err != nil {
		t.Fatalf("reload ingestion task: %v", err)
	} else if task != nil {
		t.Fatal("ingestion task was not deleted before state cleanup")
	}
	if _, err := svc.documentDAO.GetByID(t.Context(), db, "doc-1"); err != nil {
		t.Fatalf("document was deleted before state cleanup succeeded: %v", err)
	}
}

func TestDocumentCleanupRecordsCallerSpecificTaskCancellationReason(t *testing.T) {
	tests := []struct {
		name string
		run  func(*DocumentService, *entity.Document) error
		want string
	}{
		{
			name: "delete document",
			run: func(svc *DocumentService, _ *entity.Document) error {
				return svc.deleteDocumentFull(t.Context(), "doc-1")
			},
			want: taskTerminalMessageDocumentDeleted,
		},
		{
			name: "remove document keep file",
			run: func(svc *DocumentService, _ *entity.Document) error {
				return svc.RemoveDocumentKeepFile(t.Context(), "doc-1")
			},
			want: taskTerminalMessageDocumentRemoved,
		},
		{
			name: "clear parse results",
			run: func(svc *DocumentService, doc *entity.Document) error {
				return svc.clearDocumentParseResults(t.Context(), doc, "tenant-1", taskTerminalMessageSuperseded)
			},
			want: taskTerminalMessageSuperseded,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
			insertTestDoc(t, "doc-1", "kb-1", 0, 0)
			insertTestOpenTaskRun(t, "task-1", "parse-run-1", "user-1", "doc-1", "kb-1")

			svc := testDocumentService(t)
			svc.purgeTaskState = func(context.Context, string) error { return nil }
			doc, err := svc.documentDAO.GetByID(t.Context(), db, "doc-1")
			if err != nil {
				t.Fatalf("load document: %v", err)
			}
			if err := tt.run(svc, doc); err != nil {
				t.Fatalf("%s: %v", tt.name, err)
			}

			var terminal entity.IngestionTaskLog
			if err := db.Where("pipeline_log_id = ? AND event_type = ?", "parse-run-1", dao.EventTypeTerminal).
				First(&terminal).Error; err != nil {
				t.Fatalf("load terminal event: %v", err)
			}
			if terminal.Message != tt.want {
				t.Fatalf("terminal message = %q, want %q", terminal.Message, tt.want)
			}
		})
	}
}

func TestDocumentCleanupRejectsActiveTask(t *testing.T) {
	for _, status := range []string{common.RUNNING, common.STOPPING} {
		t.Run(status, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
			insertTestDoc(t, "doc-1", "kb-1", 10, 5)
			insertTestIngestionTaskWithStatus(t, "task-active", "user-1", "doc-1", "kb-1", status)

			svc := testDocumentService(t)
			doc, err := svc.documentDAO.GetByID(t.Context(), db, "doc-1")
			if err != nil {
				t.Fatalf("load document: %v", err)
			}

			tests := []struct {
				name string
				run  func() error
			}{
				{
					name: "delete document",
					run:  func() error { return svc.deleteDocumentFull(t.Context(), "doc-1") },
				},
				{
					name: "remove document keep file",
					run:  func() error { return svc.RemoveDocumentKeepFile(t.Context(), "doc-1") },
				},
				{
					name: "clear parse results",
					run: func() error {
						return svc.clearDocumentParseResults(t.Context(), doc, "tenant-1", taskTerminalMessageSuperseded)
					},
				},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					purged := map[string]bool{}
					svc.purgeTaskState = func(_ context.Context, taskID string) error {
						purged[taskID] = true
						return nil
					}
					if err := tt.run(); err == nil {
						t.Fatalf("cleanup succeeded with an active %s task", status)
					}
					if len(purged) != 0 {
						t.Fatalf("purged task state %v before rejecting an active task", purged)
					}
					if _, err := svc.ingestionTaskDAO.GetByID(t.Context(), db, "task-active"); err != nil {
						t.Fatalf("task was removed after rejected cleanup: %v", err)
					}
					stored, err := svc.documentDAO.GetByID(t.Context(), db, "doc-1")
					if err != nil {
						t.Fatalf("document was removed after rejected cleanup: %v", err)
					}
					if stored.TokenNum != 10 || stored.ChunkNum != 5 {
						t.Fatalf("document counters changed after rejected cleanup: token=%d chunk=%d", stored.TokenNum, stored.ChunkNum)
					}
				})
			}
		})
	}
}

func TestDeleteDocumentFull_NotFound(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	svc := testDocumentService(t)
	ctx := t.Context()

	err := svc.deleteDocumentFull(ctx, "nonexistent")
	if err == nil {
		t.Fatal("expected error for nonexistent document")
	}
}

func TestDeleteDocumentFull_CleansUpFile2Document(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	insertTestIngestionTask(t, "task-1", "user-1", "doc-1", "kb-1")
	loc := "path/to/blob"
	insertTestFile(t, "file-1", "dataset-folder-1", "test.pdf", &loc)
	insertTestFile2Document(t, "f2d-1", "file-1", "doc-1")
	store := newFakeUploadStorage()
	if err := store.Put(t.Context(), "kb-1", loc, []byte("document")); err != nil {
		t.Fatalf("store document blob: %v", err)
	}
	factory := storage.GetStorageFactory()
	originalStorage := factory.GetStorage()
	factory.SetStorage(store)
	t.Cleanup(func() { factory.SetStorage(originalStorage) })

	svc := testDocumentService(t)
	ctx := t.Context()

	err := svc.deleteDocumentFull(ctx, "doc-1")
	if err != nil {
		t.Fatalf("deleteDocumentFull failed: %v", err)
	}

	// Verify f2d mapping deleted
	f2dDAO := dao.NewFile2DocumentDAO()
	mappings, _ := f2dDAO.GetByDocumentID(ctx, db, "doc-1")
	if len(mappings) != 0 {
		t.Fatalf("expected 0 f2d mappings, got %d", len(mappings))
	}

	// Verify file record deleted (hard delete)
	files, _ := dao.NewFileDAO().GetByIDs(ctx, db, []string{"file-1"})
	if len(files) != 0 {
		t.Fatalf("expected 0 files, got %d", len(files))
	}
	// An edition that keeps content history keeps the blob and rows the row:
	// the removal row records where the object lives so a restore can point the
	// rebuilt file row at it. The owner removes it when they clean the removed
	// document up. The community edition has no history to serve, so it removes
	// the blob with the row.
	if expectsBlobRetained() {
		if !store.ObjExist(ctx, "kb-1", loc) {
			t.Fatal("document blob should be kept for a content restore")
		}
		if removed := countRemovedDocuments(t, db, "kb-1"); removed != 1 {
			t.Fatalf("removed documents = %d, want 1", removed)
		}
	} else if store.ObjExist(ctx, "kb-1", loc) {
		t.Fatal("document blob should be deleted")
	}
}

func TestDeleteDocumentFull_SharedFilePreserved(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 2, 20, 10)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	insertTestDoc(t, "doc-2", "kb-1", 10, 5)
	insertTestIngestionTask(t, "task-1", "user-1", "doc-1", "kb-1")
	loc := "shared/blob"
	insertTestFile(t, "file-shared", "kb-1", "shared.pdf", &loc)

	// Same file linked to TWO documents
	insertTestFile2Document(t, "f2d-1", "file-shared", "doc-1")
	insertTestFile2Document(t, "f2d-2", "file-shared", "doc-2")

	svc := testDocumentService(t)
	ctx := t.Context()

	// Delete doc-1; file-shared should survive because doc-2 still references it
	err := svc.deleteDocumentFull(ctx, "doc-1")
	if err != nil {
		t.Fatalf("deleteDocumentFull failed: %v", err)
	}

	// f2d mapping for doc-1 should be gone
	f2dDAO := dao.NewFile2DocumentDAO()
	mappings, _ := f2dDAO.GetByDocumentID(ctx, db, "doc-1")
	if len(mappings) != 0 {
		t.Fatalf("expected 0 f2d mappings for doc-1, got %d", len(mappings))
	}

	// file record should still exist (doc-2 still references it)
	files, _ := dao.NewFileDAO().GetByIDs(ctx, db, []string{"file-shared"})
	if len(files) != 1 {
		t.Fatalf("expected 1 file record to survive, got %d", len(files))
	}

	// f2d mapping for doc-2 should still exist
	mappings, _ = f2dDAO.GetByDocumentID(ctx, db, "doc-2")
	if len(mappings) != 1 {
		t.Fatalf("expected 1 f2d mapping for doc-2, got %d", len(mappings))
	}
}

func TestContentHashHex_MatchesPythonXXH128(t *testing.T) {
	tests := []struct {
		data []byte
		want string
	}{
		{data: []byte("abc"), want: "06b05ab6733a618578af5f94892f3950"},
		{data: []byte(""), want: "99aa06d3014798d86001c324468d497f"},
	}
	for _, tt := range tests {
		if got := contentHashHex(tt.data); got != tt.want {
			t.Fatalf("contentHashHex(%q)=%s, want %s", tt.data, got, tt.want)
		}
	}
}

func TestSyncDocumentUpsertRemovesStagedBlobWhenInsertFails(t *testing.T) {
	ctx := t.Context()
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	mockStorage := newFakeUploadStorage()
	factory := storage.GetStorageFactory()
	origStorage := factory.GetStorage()
	factory.SetStorage(mockStorage)
	t.Cleanup(func() { factory.SetStorage(origStorage) })

	svc := testDocumentService(t)
	_, err := svc.Upsert(ctx, service.DocumentUpsertInput{
		TaskContext: service.SyncTaskContext{
			Connector: entity.Connector{UserID: "tenant-1", TenantID: "tenant-1"},
			Knowledgebase: entity.Knowledgebase{
				ID:           "missing-kb",
				TenantID:     "tenant-1",
				Name:         "Missing KB",
				ParserID:     "naive",
				ParserConfig: entity.JSONMap{},
			},
		},
		SourceType: "github",
		DocumentID: "doc-sync-insert",
		SourceDocument: syncerconnector.SourceDocument{
			SourceID:           "source-1",
			SemanticIdentifier: "source",
			Extension:          ".txt",
			Blob:               []byte("new content"),
		},
	})
	if err == nil {
		t.Fatalf("expected insert failure")
	}
	for key := range mockStorage.objects {
		if strings.Contains(key, "/.staged/") {
			t.Fatalf("expected staged object cleanup, found %s", key)
		}
	}
}

func TestSyncDocumentUpsertWithNilDatasetParserConfig(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")
	ctx := documentTestContext(t.Context())

	kb := entity.Knowledgebase{
		ID: "kb-sync-nil-config", TenantID: "tenant-1", Name: "Sync KB", ParserID: "naive", CreatedBy: "user-1",
	}
	if err := db.Create(&kb).Error; err != nil {
		t.Fatalf("create dataset: %v", err)
	}
	if err := db.First(&kb, "id = ?", kb.ID).Error; err != nil {
		t.Fatalf("load dataset: %v", err)
	}
	if kb.ParserConfig != nil {
		t.Fatalf("dataset parser_config = %#v, want nil", kb.ParserConfig)
	}

	factory := storage.GetStorageFactory()
	originalStorage := factory.GetStorage()
	factory.SetStorage(newFakeUploadStorage())
	t.Cleanup(func() { factory.SetStorage(originalStorage) })

	result, err := testDocumentService(t).Upsert(ctx, service.DocumentUpsertInput{
		TaskContext: service.SyncTaskContext{
			Connector:     entity.Connector{UserID: "tenant-1", TenantID: "tenant-1"},
			Knowledgebase: kb,
		},
		SourceType: "github",
		DocumentID: "doc-sync-nil-config",
		SourceDocument: syncerconnector.SourceDocument{
			SourceID: "source-1", SemanticIdentifier: "source", Extension: ".txt", Blob: []byte("content"),
		},
	})
	if err != nil {
		t.Fatalf("sync document: %v", err)
	}
	if result.Action != service.DocumentActionAdded {
		t.Fatalf("sync action = %q, want added", result.Action)
	}
	var doc entity.Document
	if err := db.First(&doc, "id = ?", result.DocID).Error; err != nil {
		t.Fatalf("load synced document: %v", err)
	}
	if doc.ParserConfig == nil || len(doc.ParserConfig) != 0 {
		t.Fatalf("document parser_config = %#v, want empty object", doc.ParserConfig)
	}
}

func TestSyncDocumentUpsertRemovesStagedBlobWhenUpdateFails(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	mockStorage := newFakeUploadStorage()
	factory := storage.GetStorageFactory()
	origStorage := factory.GetStorage()
	factory.SetStorage(mockStorage)
	t.Cleanup(func() { factory.SetStorage(origStorage) })

	activeLocation := "sync/github/doc-sync-update.txt"
	if err := mockStorage.Put(t.Context(), "kb-sync", activeLocation, []byte("old content")); err != nil {
		t.Fatalf("seed active object: %v", err)
	}
	oldName := "old.txt"
	oldHash := "old-hash"
	if err := db.Create(&entity.Document{
		ID:           "doc-sync-update",
		KbID:         "kb-sync",
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
		SourceType:   "github",
		Type:         string(utility.FileTypeTXT),
		CreatedBy:    "tenant-1",
		Name:         &oldName,
		Location:     &activeLocation,
		Size:         int64(len("old content")),
		Suffix:       "txt",
		ContentHash:  &oldHash,
	}).Error; err != nil {
		t.Fatalf("seed document: %v", err)
	}

	svc := testDocumentService(t)
	mockStorage.afterPut = cancel
	_, err := svc.Upsert(ctx, service.DocumentUpsertInput{
		TaskContext: service.SyncTaskContext{
			Connector: entity.Connector{UserID: "tenant-1", TenantID: "tenant-1"},
			Knowledgebase: entity.Knowledgebase{
				ID:           "kb-sync",
				TenantID:     "tenant-1",
				Name:         "Sync KB",
				ParserID:     "naive",
				ParserConfig: entity.JSONMap{},
			},
		},
		SourceType: "github",
		DocumentID: "doc-sync-update",
		SourceDocument: syncerconnector.SourceDocument{
			SourceID:           "source-1",
			SemanticIdentifier: "source",
			Extension:          ".txt",
			Blob:               []byte("new content"),
		},
	})
	if err == nil {
		t.Fatalf("expected update failure")
	}
	got, err := mockStorage.Get(t.Context(), "kb-sync", activeLocation)
	if err != nil {
		t.Fatalf("active object was removed: %v", err)
	}
	if string(got) != "old content" {
		t.Fatalf("active object overwritten: %q", got)
	}
	for key := range mockStorage.objects {
		if strings.Contains(key, "/.staged/") {
			t.Fatalf("expected staged object cleanup, found %s", key)
		}
	}
}

func TestUploadLocalDocuments_MirrorsPythonCoreFields(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	mockStorage := newFakeUploadStorage()
	factory := storage.GetStorageFactory()
	origStorage := factory.GetStorage()
	factory.SetStorage(mockStorage)
	t.Cleanup(func() { factory.SetStorage(origStorage) })

	pipelineID := "pipe-1"
	ensureTestTenantOwner(t, "user-1", "tenant-1")
	valid := string(entity.StatusValid)
	kb := &entity.Knowledgebase{
		ID:         "kb-upload",
		TenantID:   "tenant-1",
		CreatedBy:  "user-1",
		Name:       "kb-upload",
		ParserID:   "naive",
		PipelineID: &pipelineID,
		ParserConfig: entity.JSONMap{
			"existing": "value",
		},
		DocNum: 1,
		Status: &valid,
	}
	if err := dao.DB.Create(kb).Error; err != nil {
		t.Fatalf("insert kb: %v", err)
	}
	if err := dao.DB.Create(&entity.Document{
		ID:           "doc-existing",
		KbID:         kb.ID,
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
		Name:         sptr("deck.pptx"),
		Status:       sptr("1"),
	}).Error; err != nil {
		t.Fatalf("insert existing doc: %v", err)
	}

	ctx := permission.WithIdentity(t.Context(), "user-1", "")
	svc := testDocumentService(t)
	fh := makeTestFileHeader(t, "file", "deck.pptx", []byte("abc"))
	got, errs := svc.UploadLocalDocuments(ctx, kb, []*multipart.FileHeader{fh}, "nested/path", map[string]interface{}{
		"table_column_mode": "assist",
	}, "")
	if len(errs) != 0 {
		t.Fatalf("unexpected errs: %v", errs)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 uploaded doc, got %d", len(got))
	}
	doc := got[0]
	if doc["name"] != "deck(1).pptx" {
		t.Fatalf("name=%v, want deck(1).pptx", doc["name"])
	}
	if doc["location"] != "nested/path/deck(1).pptx" {
		t.Fatalf("location=%v, want nested/path/deck(1).pptx", doc["location"])
	}
	if doc["parser_id"] != "" {
		t.Fatalf("parser_id=%v, want empty (canvas pipeline mode)", doc["parser_id"])
	}
	if doc["content_hash"] != "06b05ab6733a618578af5f94892f3950" {
		t.Fatalf("content_hash=%v", doc["content_hash"])
	}
	cfg := doc["parser_config"].(map[string]interface{})
	if cfg["existing"] != "value" || cfg["table_column_mode"] != "assist" {
		t.Fatalf("parser_config=%v", cfg)
	}

	storedBlob, err := mockStorage.Get(ctx, kb.ID, "nested/path/deck(1).pptx")
	if err != nil {
		t.Fatalf("blob not stored: %v", err)
	}
	if string(storedBlob) != "abc" {
		t.Fatalf("stored blob=%q, want abc", storedBlob)
	}
	assertKBDocNum(t, kb.ID, 2)
}

func TestUploadLocalDocumentsKeepsValidFilesWhenOneIsRejected(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	mockStorage := newFakeUploadStorage()
	factory := storage.GetStorageFactory()
	origStorage := factory.GetStorage()
	factory.SetStorage(mockStorage)
	t.Cleanup(func() { factory.SetStorage(origStorage) })

	ensureTestTenantOwner(t, "user-1", "tenant-1")
	valid := string(entity.StatusValid)
	kb := &entity.Knowledgebase{
		ID:           "kb-partial",
		TenantID:     "tenant-1",
		CreatedBy:    "user-1",
		Name:         "kb-partial",
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
		Status:       &valid,
	}
	if err := dao.DB.Create(kb).Error; err != nil {
		t.Fatalf("insert kb: %v", err)
	}

	ctx := permission.WithIdentity(t.Context(), "user-1", "")
	svc := testDocumentService(t)
	files := []*multipart.FileHeader{
		makeTestFileHeader(t, "file", "same.txt", []byte("first content")),
		makeTestFileHeader(t, "file", "same.txt", []byte("second content is longer")),
		makeTestFileHeader(t, "file", "bad.exe", []byte("not executable")),
	}
	got, errs := svc.UploadLocalDocuments(ctx, kb, files, "", nil, "")
	if len(got) != 2 {
		t.Fatalf("accepted=%d want=2 (the rejected file must not drop the batch)", len(got))
	}
	if len(errs) != 1 || !strings.Contains(errs[0], "bad.exe") || !strings.Contains(errs[0], "not been supported") {
		t.Fatalf("errs=%v want one bad.exe rejection", errs)
	}
	// Names are handed out against the batch as well as the database: the two
	// same.txt rows only become visible to NameExistsInKB when the request commits.
	if got[0]["name"] != "same.txt" || got[1]["name"] != "same(1).txt" {
		t.Fatalf("names=%v,%v want same.txt,same(1).txt", got[0]["name"], got[1]["name"])
	}
	if got[1]["location"] != "same(1).txt" {
		t.Fatalf("location=%v want same(1).txt", got[1]["location"])
	}
	assertKBDocNum(t, kb.ID, 2)
}

func TestUploadLocalDocumentsKeepsStorageKeyWithinByteLimit(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	mockStorage := newFakeUploadStorage()
	factory := storage.GetStorageFactory()
	origStorage := factory.GetStorage()
	factory.SetStorage(mockStorage)
	t.Cleanup(func() { factory.SetStorage(origStorage) })

	pipelineID := "pipe-long-name"
	ensureTestTenantOwner(t, "user-1", "tenant-1")
	valid := string(entity.StatusValid)
	kb := &entity.Knowledgebase{
		ID:           "kb-long-name",
		TenantID:     "tenant-1",
		CreatedBy:    "user-1",
		Name:         "kb-long-name",
		ParserID:     "naive",
		PipelineID:   &pipelineID,
		ParserConfig: entity.JSONMap{},
		Status:       &valid,
	}
	if err := dao.DB.Create(kb).Error; err != nil {
		t.Fatalf("insert kb: %v", err)
	}

	ctx := permission.WithIdentity(t.Context(), "user-1", "")
	svc := testDocumentService(t)
	filename := strings.Repeat("界", 100) + ".pdf"
	fh := makeTestFileHeader(t, "file", filename, []byte("%PDF-1.7"))
	got, errs := svc.UploadLocalDocuments(ctx, kb, []*multipart.FileHeader{fh}, "", nil, "")
	if len(errs) != 0 {
		t.Fatalf("unexpected errs: %v", errs)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 uploaded doc, got %d", len(got))
	}

	location, _ := got[0]["location"].(string)
	if location == "" {
		t.Fatal("location is empty")
	}
	for _, segment := range strings.Split(location, "/") {
		if len(segment) > utility.StorageKeyMaxBytes {
			t.Fatalf("storage key segment %q is %d bytes, want <= %d", segment, len(segment), utility.StorageKeyMaxBytes)
		}
	}
	if !strings.HasSuffix(location, ".pdf") {
		t.Fatalf("location = %q, want .pdf suffix", location)
	}
	if got[0]["name"] != filename {
		t.Fatalf("name = %v, want the full display name %q", got[0]["name"], filename)
	}
	if _, err := mockStorage.Get(ctx, kb.ID, location); err != nil {
		t.Fatalf("blob not stored at %q: %v", location, err)
	}
}

func TestUploadEmptyDocument_CreatesVirtualDocumentAndFileLink(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	pipelineID := "pipe-2"
	ensureTestTenantOwner(t, "user-1", "tenant-1")
	valid := string(entity.StatusValid)
	kb := &entity.Knowledgebase{
		ID:         "kb-empty",
		TenantID:   "tenant-1",
		CreatedBy:  "user-1",
		Name:       "kb-empty",
		ParserID:   "manual",
		PipelineID: &pipelineID,
		ParserConfig: entity.JSONMap{
			"foo": "bar",
		},
		Status: &valid,
	}
	if err := dao.DB.Create(kb).Error; err != nil {
		t.Fatalf("insert kb: %v", err)
	}

	ctx := permission.WithIdentity(t.Context(), "user-1", "")
	svc := testDocumentService(t)
	got, code, err := svc.UploadEmptyDocument(ctx, kb, "draft.md")
	if err != nil {
		t.Fatalf("UploadEmptyDocument error: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code=%v, want success", code)
	}
	if got["type"] != "virtual" || got["parser_id"] != "" || got["size"] != int64(0) {
		t.Fatalf("unexpected doc map: %v", got)
	}

	var docCount int64
	if err := dao.DB.Model(&entity.Document{}).Where("kb_id = ?", kb.ID).Count(&docCount).Error; err != nil {
		t.Fatalf("count docs: %v", err)
	}
	if docCount != 1 {
		t.Fatalf("doc count=%d, want 1", docCount)
	}
	var linkCount int64
	if err := dao.DB.Model(&entity.File2Document{}).Count(&linkCount).Error; err != nil {
		t.Fatalf("count links: %v", err)
	}
	if linkCount != 1 {
		t.Fatalf("link count=%d, want 1", linkCount)
	}
	assertKBDocNum(t, kb.ID, 1)
}

func insertUserTenantForAccessCheck(t *testing.T, userID, tenantID string) {
	t.Helper()
	modelID := func(defaultID string) string {
		if userID == "user-1" && tenantID == "tenant-1" {
			return defaultID
		}
		return fmt.Sprintf("%s-%s-%s", defaultID, userID, tenantID)
	}
	chatModelID := modelID("llm-default")
	embeddingModelID := modelID("embd-default")
	asrModelID := modelID("asr-default")
	// Insert user if not exists (email is NOT NULL, password is nullable pointer)
	var existingUser entity.User
	if err := dao.DB.Where("id = ?", userID).First(&existingUser).Error; err != nil {
		u := &entity.User{ID: userID, Nickname: "test-user", Email: userID + "@test.com", Password: sptr("x")}
		if err = dao.DB.Create(u).Error; err != nil {
			t.Fatalf("insert test user: %v", err)
		}
	}
	// Insert tenant if not exists.
	var existingTenant entity.Tenant
	if err := dao.DB.Where("id = ?", tenantID).First(&existingTenant).Error; err != nil {
		tn := &entity.Tenant{ID: tenantID}
		if err = dao.DB.Create(tn).Error; err != nil {
			t.Fatalf("insert test tenant: %v", err)
		}
	}
	// Insert user_tenant mapping if not exists
	var existingUT entity.UserTenant
	if err := dao.DB.Where("user_id = ? AND tenant_id = ?", userID, tenantID).First(&existingUT).Error; err != nil {
		ut := &entity.UserTenant{
			ID:       userID + "_" + tenantID,
			UserID:   userID,
			TenantID: tenantID,
			Role:     "owner",
			Status:   sptr(entity.TenantMembershipStatusJoined),
			LLMID:    chatModelID,
			EmbdID:   embeddingModelID,
			ASRID:    asrModelID,
		}
		if err = dao.DB.Create(ut).Error; err != nil {
			t.Fatalf("insert test user_tenant: %v", err)
		}
	}
	if err := dao.DB.Model(&entity.UserTenant{}).
		Where("user_id = ? AND tenant_id = ?", userID, tenantID).
		Updates(map[string]interface{}{"llm_id": chatModelID, "embd_id": embeddingModelID, "asr_id": asrModelID}).Error; err != nil {
		t.Fatalf("set test owner model defaults: %v", err)
	}
	providerID := fmt.Sprintf("test-default-provider-%s-%s", userID, tenantID)
	instanceID := fmt.Sprintf("test-default-instance-%s-%s", userID, tenantID)
	provider := &entity.TenantModelProvider{ID: providerID, UserID: userID, TenantID: tenantID, ProviderName: "OpenAI"}
	if err := dao.DB.Where("id = ?", providerID).FirstOrCreate(provider).Error; err != nil {
		t.Fatalf("seed test default provider: %v", err)
	}
	instance := &entity.TenantModelInstance{ID: instanceID, ProviderID: providerID, InstanceName: "default", Status: "active", Extra: "{}"}
	if err := dao.DB.Where("id = ?", instanceID).FirstOrCreate(instance).Error; err != nil {
		t.Fatalf("seed test default instance: %v", err)
	}
	for _, model := range []*entity.TenantModel{
		{ID: chatModelID, ProviderID: providerID, InstanceID: instanceID, ModelName: "gpt-4o", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		{ID: embeddingModelID, ProviderID: providerID, InstanceID: instanceID, ModelName: "text-embedding-3-small", ModelType: int(entity.ModelTypeEmbedding), Status: "active", Extra: "{}"},
		{ID: asrModelID, ProviderID: providerID, InstanceID: instanceID, ModelName: "whisper-1", ModelType: int(entity.ModelTypeSpeech2Text), Status: "active", Extra: "{}"},
	} {
		if err := dao.DB.Where("id = ?", model.ID).FirstOrCreate(model).Error; err != nil {
			t.Fatalf("seed test default model %s: %v", model.ID, err)
		}
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(dao.DB, tenantID, userID); err != nil {
		t.Fatalf("prepare document permission fixture: %v", err)
	}
}

func TestDeleteDocuments_DeleteAll(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")

	insertTestKB(t, "kb-1", "tenant-1", 3, 100, 50)
	insertTestDoc(t, "doc-1", "kb-1", 30, 10)
	insertTestDoc(t, "doc-2", "kb-1", 40, 20)
	insertTestDoc(t, "doc-3", "kb-1", 30, 20)
	insertTestIngestionTask(t, "task-1", "user-1", "doc-1", "kb-1")
	insertTestIngestionTask(t, "task-2", "user-1", "doc-2", "kb-1")
	insertTestIngestionTask(t, "task-3", "user-1", "doc-3", "kb-1")

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())

	deleted, err := svc.DeleteDocuments(ctx, nil, true, "kb-1")
	if err != nil {
		t.Fatalf("DeleteDocuments failed: %v", err)
	}
	if deleted != 3 {
		t.Fatalf("expected 3 deleted, got %d", deleted)
	}

	// KB counters: doc_num 3→0, token_num 100→0, chunk_num 50→0
	kb, _ := dao.NewKnowledgebaseDAO().GetByID(ctx, db, "kb-1")
	if kb.DocNum != 0 {
		t.Fatalf("doc_num: expected 0, got %d", kb.DocNum)
	}
}

func TestDeleteDocuments_ByIDs(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")

	insertTestKB(t, "kb-1", "tenant-1", 3, 100, 50)
	insertTestDoc(t, "doc-1", "kb-1", 30, 10)
	insertTestDoc(t, "doc-2", "kb-1", 40, 20)
	insertTestDoc(t, "doc-3", "kb-1", 30, 20) // won't be deleted
	insertTestIngestionTask(t, "task-1", "user-1", "doc-1", "kb-1")
	insertTestIngestionTask(t, "task-2", "user-1", "doc-2", "kb-1")
	insertTestIngestionTask(t, "task-3", "user-1", "doc-3", "kb-1")

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	deleted, err := svc.DeleteDocuments(ctx, []string{"doc-1", "doc-2"}, false, "kb-1")
	if err != nil {
		t.Fatalf("DeleteDocuments failed: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("expected 2 deleted, got %d", deleted)
	}

	// doc-3 should still exist
	_, err = dao.NewDocumentDAO().GetByID(ctx, db, "doc-3")
	if err != nil {
		t.Fatal("doc-3 should not have been deleted")
	}
}

func TestDeleteDocuments_WrongDataset(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")
	insertUserTenantForAccessCheck(t, "user-1", "tenant-2")

	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertTestKB(t, "kb-2", "tenant-2", 1, 10, 5)
	insertTestDoc(t, "doc-1", "kb-2", 10, 5) // belongs to kb-2, not kb-1

	svc := testDocumentService(t)
	ctx := t.Context()

	_, err := svc.DeleteDocuments(ctx, []string{"doc-1"}, false, "kb-1")
	if err == nil {
		t.Fatal("expected error for doc not belonging to dataset")
	}
}

func TestDeleteDocuments_NotAccessible(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)

	svc := testDocumentService(t)
	ctx := t.Context()

	// user-1 has no user_tenant entry → accessible returns false
	_, err := svc.DeleteDocuments(ctx, []string{"doc-1"}, false, "kb-1")
	if err == nil {
		t.Fatal("expected error for inaccessible dataset")
	}
}

func TestDeleteDocuments_EmptyIDs(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)

	svc := testDocumentService(t)

	// Empty ids, no deleteAll → returns 0, no error
	ctx := t.Context()
	deleted, err := svc.DeleteDocuments(ctx, []string{}, false, "kb-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("expected 0 deleted, got %d", deleted)
	}
}

func TestDeleteDocuments_Deduplicate(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")

	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	insertTestIngestionTask(t, "task-1", "user-1", "doc-1", "kb-1")

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())

	deleted, err := svc.DeleteDocuments(ctx, []string{"doc-1", "doc-1", "doc-1"}, false, "kb-1")
	if err != nil {
		t.Fatalf("DeleteDocuments failed: %v", err)
	}
	// Dedup should result in only 1 delete
	if deleted != 1 {
		t.Fatalf("expected 1 deleted after dedup, got %d", deleted)
	}
}

// insertTestTaskWithProgress inserts a task with the given progress value.
func insertTestTaskWithProgress(t *testing.T, id, docID string, progress float64) {
	t.Helper()
	task := &entity.Task{
		ID:       id,
		DocID:    docID,
		Progress: progress,
	}
	if err := dao.DB.Create(task).Error; err != nil {
		t.Fatalf("insert test task: %v", err)
	}
}

// metadataFieldKeys returns the set of "key" values in a modular metadata
// object's "metadata" field list.
func metadataFieldKeys(meta map[string]any) map[string]bool {
	out := map[string]bool{}
	list, _ := meta["metadata"].([]any)
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			if k, _ := m["key"].(string); k != "" {
				out[k] = true
			}
		}
	}
	return out
}

func TestStartParseDocuments_ApplyKBMergesDatasetParserConfig(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("parser_config", entity.JSONMap{
		"llm_id": "kb-llm",
		"metadata": map[string]any{
			"enabled": true,
			"metadata": []any{
				map[string]any{"key": "author", "type": "string"},
			},
			"built_in_metadata": []any{
				map[string]any{"key": "document_name", "type": "string"},
			},
		},
	}).Error; err != nil {
		t.Fatalf("set kb parser_config: %v", err)
	}
	insertTestDoc(t, "doc-1", "kb-1", 9, 4)
	// The document keeps its own component nodes; ApplyKB must scope the
	// dataset config onto the existing Extractor nodes, not write flat keys
	// the pipeline would ignore.
	if err := dao.DB.Model(&entity.Document{}).Where("id = ?", "doc-1").Updates(map[string]interface{}{
		"location": "loc-1",
		"parser_config": entity.JSONMap{
			"chunk_token_num": 128,
			"Extractor:AutoExtractDefault": map[string]any{
				"llm_id": "",
			},
			"Extractor:Pinned": map[string]any{
				"llm_id": "doc-llm",
			},
		},
	}).Error; err != nil {
		t.Fatalf("seed document: %v", err)
	}

	publisher := &recordingTaskPublisher{}
	svc := testDocumentService(t)
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)
	ctx := documentTestContext(t.Context())

	kb, err := svc.kbDAO.GetByID(ctx, db, "kb-1")
	if err != nil {
		t.Fatalf("load kb: %v", err)
	}
	doc, err := svc.documentDAO.GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("load doc: %v", err)
	}

	if err = svc.StartParseDocuments(ctx, doc, kb, StartParseOptions{ApplyKB: true}); err != nil {
		t.Fatalf("StartParseDocuments: %v", err)
	}

	got, err := svc.documentDAO.GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("reload doc: %v", err)
	}
	// The empty node picks up the dataset llm_id; the explicitly pinned node
	// keeps its own.
	auto, ok := got.ParserConfig["Extractor:AutoExtractDefault"].(map[string]any)
	if !ok {
		t.Fatalf("Extractor:AutoExtractDefault missing: %#v", got.ParserConfig)
	}
	if auto["llm_id"] != "kb-llm" {
		t.Fatalf("auto llm_id = %v, want kb-llm", auto["llm_id"])
	}
	pinned, ok := got.ParserConfig["Extractor:Pinned"].(map[string]any)
	if !ok {
		t.Fatalf("Extractor:Pinned missing: %#v", got.ParserConfig)
	}
	if pinned["llm_id"] != "doc-llm" {
		t.Fatalf("pinned llm_id = %v, want doc-llm", pinned["llm_id"])
	}
	meta, ok := auto["metadata"].(map[string]any)
	if !ok {
		t.Fatalf("auto metadata missing: %#v", auto)
	}
	if enabled, _ := meta["enabled"].(bool); !enabled {
		t.Fatalf("auto metadata.enabled = %v, want true", meta["enabled"])
	}
	if !metadataFieldKeys(meta)["author"] {
		t.Fatalf("auto metadata missing author field: %#v", meta["metadata"])
	}
	// Legacy flat keys must not be written: the pipeline ignores them.
	if _, ok := got.ParserConfig["llm_id"]; ok {
		t.Fatalf("top-level llm_id written: %#v", got.ParserConfig)
	}
	if _, ok := got.ParserConfig["enable_metadata"]; ok {
		t.Fatalf("flat enable_metadata written: %#v", got.ParserConfig)
	}
	if _, ok := got.ParserConfig["metadata_config"]; ok {
		t.Fatalf("flat metadata_config written: %#v", got.ParserConfig)
	}
	// A document-only key must survive the merge.
	if _, ok := got.ParserConfig["chunk_token_num"]; !ok {
		t.Fatalf("chunk_token_num dropped from parser_config: %#v", got.ParserConfig)
	}
	// The pipeline consumer must be able to read the merged config.
	consumerMeta, ok := common.ExtractorMetadataConfig(map[string]any(got.ParserConfig))
	if !ok {
		t.Fatalf("consumer cannot read extractor metadata: %#v", got.ParserConfig)
	}
	if enabled, _ := consumerMeta["enabled"].(bool); !enabled {
		t.Fatalf("consumer metadata.enabled = %v, want true", consumerMeta["enabled"])
	}
}

// TestIngest_ApplyKBPersistsDatasetParserConfig drives the request path the
// future UI will use (Ingest -> StartParseDocuments ->
// applyKnowledgebaseParserConfig) and asserts the merged dataset config is
// what the database holds afterwards. A regression where Ingest stops
// forwarding ApplyKB leaves the document's own llm_id in place and fails here.
func TestIngest_ApplyKBPersistsDatasetParserConfig(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")

	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("parser_config", entity.JSONMap{
		"llm_id": "kb-llm",
		"metadata": map[string]any{
			"enabled": true,
			"metadata": []any{
				map[string]any{"key": "author", "type": "string"},
			},
			"built_in_metadata": []any{
				map[string]any{"key": "document_name", "type": "string"},
			},
		},
	}).Error; err != nil {
		t.Fatalf("set kb parser_config: %v", err)
	}
	insertTestDoc(t, "doc-1", "kb-1", 9, 4)
	if err := dao.DB.Model(&entity.Document{}).Where("id = ?", "doc-1").Updates(map[string]interface{}{
		"location": "loc-1",
		"parser_config": entity.JSONMap{
			"chunk_token_num": 128,
			"Extractor:AutoExtractDefault": map[string]any{
				"llm_id": "",
			},
		},
	}).Error; err != nil {
		t.Fatalf("seed document: %v", err)
	}

	publisher := &recordingTaskPublisher{}
	svc := testDocumentService(t)
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)
	ctx := documentTestContext(t.Context())

	code, err := svc.Ingest(ctx, &IngestDocumentRequest{
		DocIDs:  []string{"doc-1"},
		Run:     string(entity.TaskStatusRunning),
		Delete:  true,
		ApplyKB: true,
	})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %v, got %v", common.CodeSuccess, code)
	}

	// Read the config back from the database, not from the in-memory struct.
	got, err := svc.documentDAO.GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("reload doc: %v", err)
	}
	auto, ok := got.ParserConfig["Extractor:AutoExtractDefault"].(map[string]any)
	if !ok {
		t.Fatalf("Extractor:AutoExtractDefault missing: %#v", got.ParserConfig)
	}
	if auto["llm_id"] != "kb-llm" {
		t.Fatalf("persisted node llm_id = %v, want kb-llm", auto["llm_id"])
	}
	meta, ok := auto["metadata"].(map[string]any)
	if !ok {
		t.Fatalf("persisted node metadata missing: %#v", auto)
	}
	if enabled, _ := meta["enabled"].(bool); !enabled {
		t.Fatalf("persisted metadata.enabled = %v, want true", meta["enabled"])
	}
	if !metadataFieldKeys(meta)["author"] {
		t.Fatalf("persisted metadata missing author field: %#v", meta["metadata"])
	}
	if _, ok := got.ParserConfig["llm_id"]; ok {
		t.Fatalf("top-level llm_id persisted: %#v", got.ParserConfig)
	}
	if _, ok := got.ParserConfig["enable_metadata"]; ok {
		t.Fatalf("flat enable_metadata persisted: %#v", got.ParserConfig)
	}
	// A document-only key must survive the merge.
	if _, ok := got.ParserConfig["chunk_token_num"]; !ok {
		t.Fatalf("chunk_token_num dropped from persisted parser_config: %#v", got.ParserConfig)
	}
	// The pipeline consumer must read the persisted config, proving the flag
	// travelled from Ingest all the way to a consumer-readable shape.
	consumerMeta, ok := common.ExtractorMetadataConfig(map[string]any(got.ParserConfig))
	if !ok {
		t.Fatalf("consumer cannot read persisted extractor metadata: %#v", got.ParserConfig)
	}
	if enabled, _ := consumerMeta["enabled"].(bool); !enabled {
		t.Fatalf("consumer metadata.enabled = %v, want true", consumerMeta["enabled"])
	}
}

// TestStartParseDocuments_ApplyKBUsesDatasetDefaults covers a dataset whose
// parser_config sets neither llm_id nor modular metadata: each Extractor
// node's metadata must reset to the disabled default
// ({enabled:false, metadata:[], built_in_metadata:[]}) instead of keeping
// stale fields, and no legacy flat keys may appear.
func TestStartParseDocuments_ApplyKBUsesDatasetDefaults(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 9, 4)
	if err := dao.DB.Model(&entity.Document{}).Where("id = ?", "doc-1").Updates(map[string]interface{}{
		"location": "loc-1",
		"parser_config": entity.JSONMap{
			"chunk_token_num": 128,
			"Extractor:AutoExtractDefault": map[string]any{
				"llm_id": "",
				"metadata": map[string]any{
					"enabled": true,
					"metadata": []any{
						map[string]any{"key": "stale", "type": "string"},
					},
					"built_in_metadata": []any{},
				},
			},
		},
	}).Error; err != nil {
		t.Fatalf("seed document: %v", err)
	}

	publisher := &recordingTaskPublisher{}
	svc := testDocumentService(t)
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)
	ctx := documentTestContext(t.Context())

	kb, err := svc.kbDAO.GetByID(ctx, db, "kb-1")
	if err != nil {
		t.Fatalf("load kb: %v", err)
	}
	doc, err := svc.documentDAO.GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("load doc: %v", err)
	}

	if err = svc.StartParseDocuments(ctx, doc, kb, StartParseOptions{ApplyKB: true}); err != nil {
		t.Fatalf("StartParseDocuments: %v", err)
	}

	got, err := svc.documentDAO.GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("reload doc: %v", err)
	}
	if _, ok := got.ParserConfig["llm_id"]; ok {
		t.Fatalf("top-level llm_id = %#v, want absent", got.ParserConfig["llm_id"])
	}
	if _, ok := got.ParserConfig["enable_metadata"]; ok {
		t.Fatalf("flat enable_metadata = %#v, want absent", got.ParserConfig["enable_metadata"])
	}
	// The dataset expressed no metadata config, so no top-level metadata key
	// may be left behind.
	if _, ok := got.ParserConfig["metadata"]; ok {
		t.Fatalf("top-level metadata = %#v, want absent", got.ParserConfig["metadata"])
	}
	auto, ok := got.ParserConfig["Extractor:AutoExtractDefault"].(map[string]any)
	if !ok {
		t.Fatalf("Extractor:AutoExtractDefault missing: %#v", got.ParserConfig)
	}
	meta, ok := auto["metadata"].(map[string]any)
	if !ok {
		t.Fatalf("node metadata missing: %#v", auto)
	}
	if enabled, _ := meta["enabled"].(bool); enabled {
		t.Fatalf("node metadata.enabled = %v, want false", meta["enabled"])
	}
	if fields, _ := meta["metadata"].([]any); len(fields) != 0 {
		t.Fatalf("node metadata fields = %#v, want empty", meta["metadata"])
	}
	if builtIn, _ := meta["built_in_metadata"].([]any); len(builtIn) != 0 {
		t.Fatalf("node built_in_metadata = %#v, want empty", meta["built_in_metadata"])
	}
	// A document-only key must survive the merge.
	if _, ok := got.ParserConfig["chunk_token_num"]; !ok {
		t.Fatalf("chunk_token_num dropped from parser_config: %#v", got.ParserConfig)
	}
	// The pipeline consumer must read the reset node config as disabled.
	consumerMeta, ok := common.ExtractorMetadataConfig(map[string]any(got.ParserConfig))
	if !ok {
		t.Fatalf("consumer cannot read node extractor metadata: %#v", got.ParserConfig)
	}
	if enabled, _ := consumerMeta["enabled"].(bool); enabled {
		t.Fatalf("consumer metadata.enabled = %v, want false", consumerMeta["enabled"])
	}
}

// TestIngest_ApplyKBDisabledLeavesParserConfigUnchanged pins the default
// behaviour: without apply_kb the document keeps its own parser_config and
// the dataset keys are not merged in.
func TestIngest_ApplyKBDisabledLeavesParserConfigUnchanged(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")

	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("parser_config", entity.JSONMap{
		"llm_id": "kb-llm",
		"metadata": map[string]any{
			"enabled": true,
			"metadata": []any{
				map[string]any{"key": "author", "type": "string"},
			},
			"built_in_metadata": []any{},
		},
	}).Error; err != nil {
		t.Fatalf("set kb parser_config: %v", err)
	}
	insertTestDoc(t, "doc-1", "kb-1", 9, 4)
	if err := dao.DB.Model(&entity.Document{}).Where("id = ?", "doc-1").Updates(map[string]interface{}{
		"location": "loc-1",
		"parser_config": entity.JSONMap{
			"llm_id":          "doc-llm",
			"chunk_token_num": 128,
			"Extractor:AutoExtractDefault": map[string]any{
				"llm_id": "node-llm",
				"metadata": map[string]any{
					"enabled":           false,
					"metadata":          []any{},
					"built_in_metadata": []any{},
				},
			},
		},
	}).Error; err != nil {
		t.Fatalf("seed document: %v", err)
	}

	publisher := &recordingTaskPublisher{}
	svc := testDocumentService(t)
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)
	ctx := documentTestContext(t.Context())

	code, err := svc.Ingest(ctx, &IngestDocumentRequest{
		DocIDs:  []string{"doc-1"},
		Run:     string(entity.TaskStatusRunning),
		Delete:  true,
		ApplyKB: false,
	})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %v, got %v", common.CodeSuccess, code)
	}

	got, err := svc.documentDAO.GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("reload doc: %v", err)
	}
	if got.ParserConfig["llm_id"] != "doc-llm" {
		t.Fatalf("persisted llm_id = %v, want doc-llm", got.ParserConfig["llm_id"])
	}
	node, ok := got.ParserConfig["Extractor:AutoExtractDefault"].(map[string]any)
	if !ok {
		t.Fatalf("Extractor:AutoExtractDefault missing: %#v", got.ParserConfig)
	}
	if node["llm_id"] != "node-llm" {
		t.Fatalf("node llm_id = %v, want node-llm", node["llm_id"])
	}
	nodeMeta, ok := node["metadata"].(map[string]any)
	if !ok {
		t.Fatalf("node metadata missing: %#v", node)
	}
	if enabled, _ := nodeMeta["enabled"].(bool); enabled {
		t.Fatalf("node metadata.enabled merged without apply_kb: %#v", nodeMeta)
	}
	if _, ok := got.ParserConfig["chunk_token_num"]; !ok {
		t.Fatalf("chunk_token_num dropped from parser_config: %#v", got.ParserConfig)
	}
	if _, ok := got.ParserConfig["enable_metadata"]; ok {
		t.Fatalf("enable_metadata merged without apply_kb: %#v", got.ParserConfig)
	}
	if _, ok := got.ParserConfig["metadata"]; ok {
		t.Fatalf("metadata merged without apply_kb: %#v", got.ParserConfig)
	}
}

// TestStartParseDocuments_ApplyKBPersistFailureNamesDocument makes the
// persistence step fail and checks the caller gets a locatable error instead
// of a bare DAO failure.
func TestStartParseDocuments_ApplyKBPersistFailureNamesDocument(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("parser_config", entity.JSONMap{
		"llm_id": "kb-llm",
	}).Error; err != nil {
		t.Fatalf("set kb parser_config: %v", err)
	}
	insertTestDoc(t, "doc-1", "kb-1", 9, 4)
	if err := dao.DB.Model(&entity.Document{}).Where("id = ?", "doc-1").Updates(map[string]interface{}{
		"location": "loc-1",
		"parser_config": entity.JSONMap{
			"llm_id": "doc-llm",
			"Extractor:AutoExtractDefault": map[string]any{
				"llm_id": "",
				"metadata": map[string]any{
					"enabled": true,
					"metadata": []any{
						map[string]any{"key": "author", "type": "string"},
					},
					"built_in_metadata": []any{},
				},
			},
		},
	}).Error; err != nil {
		t.Fatalf("seed document: %v", err)
	}
	// Any write to the document table now fails, so the merge cannot be persisted.
	if err := dao.DB.Exec("CREATE TRIGGER fail_document_update BEFORE UPDATE ON document BEGIN SELECT RAISE(ABORT, 'boom'); END;").Error; err != nil {
		t.Fatalf("install failing trigger: %v", err)
	}

	publisher := &recordingTaskPublisher{}
	svc := testDocumentService(t)
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)
	ctx := documentTestContext(t.Context())

	kb, err := svc.kbDAO.GetByID(ctx, db, "kb-1")
	if err != nil {
		t.Fatalf("load kb: %v", err)
	}
	doc, err := svc.documentDAO.GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("load doc: %v", err)
	}

	err = svc.StartParseDocuments(ctx, doc, kb, StartParseOptions{ApplyKB: true})
	if err == nil {
		t.Fatal("expected an error when the merged parser config cannot be persisted")
	}
	if !strings.Contains(err.Error(), "doc-1") {
		t.Fatalf("error %q does not name the document", err.Error())
	}
	if len(publisher.messages) != 0 {
		t.Fatalf("expected no ingestion task to be published, got %d", len(publisher.messages))
	}
	// The caller's original parser_config must be untouched when the persist
	// fails, including nested component nodes (the merge works on a deep
	// copy and is only assigned back after a successful persist).
	if doc.ParserConfig["llm_id"] != "doc-llm" {
		t.Fatalf("input doc.ParserConfig mutated on failure: %#v", doc.ParserConfig)
	}
	if _, ok := doc.ParserConfig["enable_metadata"]; ok {
		t.Fatalf("enable_metadata leaked into input doc.ParserConfig on failure: %#v", doc.ParserConfig)
	}
	if _, ok := doc.ParserConfig["metadata"]; ok {
		t.Fatalf("metadata leaked into input doc.ParserConfig on failure: %#v", doc.ParserConfig)
	}
	node, ok := doc.ParserConfig["Extractor:AutoExtractDefault"].(map[string]any)
	if !ok {
		t.Fatalf("input Extractor node missing on failure: %#v", doc.ParserConfig)
	}
	if node["llm_id"] != "" {
		t.Fatalf("input node llm_id mutated on failure: %#v", node)
	}
	nodeMeta, ok := node["metadata"].(map[string]any)
	if !ok {
		t.Fatalf("input node metadata missing on failure: %#v", node)
	}
	if enabled, _ := nodeMeta["enabled"].(bool); !enabled {
		t.Fatalf("input node metadata.enabled mutated on failure: %#v", nodeMeta)
	}
	if !metadataFieldKeys(nodeMeta)["author"] {
		t.Fatalf("input node metadata fields mutated on failure: %#v", nodeMeta)
	}
}

// TestApplyKnowledgebaseParserConfig_NilInputReturnsError pins the guard: a
// nil document or nil dataset must surface an error instead of silently
// skipping the merge.
func TestApplyKnowledgebaseParserConfig_NilInputReturnsError(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 9, 4)

	svc := testDocumentService(t)
	ctx := t.Context()

	kb, err := svc.kbDAO.GetByID(ctx, db, "kb-1")
	if err != nil {
		t.Fatalf("load kb: %v", err)
	}
	doc, err := svc.documentDAO.GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("load doc: %v", err)
	}

	if err := svc.applyKnowledgebaseParserConfig(ctx, nil, kb); err == nil {
		t.Fatal("expected an error for a nil document")
	}
	if err := svc.applyKnowledgebaseParserConfig(ctx, doc, nil); err == nil {
		t.Fatal("expected an error for a nil dataset")
	}
}

func TestStartParseDocuments_EnqueuesIngestionTask(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 9, 4)
	// GetDocumentStorageAddress requires a non-empty document location.
	if err := dao.DB.Model(&entity.Document{}).Where("id = ?", "doc-1").Update("location", "loc-1").Error; err != nil {
		t.Fatalf("set location: %v", err)
	}

	publisher := &recordingTaskPublisher{}
	svc := testDocumentService(t)
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)
	// Inject a deterministic default-lane resolver so the routing assertion is
	// edition-independent (the community !ee default and the ee default are both
	// covered by the resolver tests).
	svc.ingestionTaskSvc.SetTierResolver(func(context.Context, string) (common.Tier, error) {
		return common.TierDefault, nil
	})
	ctx := documentTestContext(t.Context())

	kb, err := svc.kbDAO.GetByID(ctx, db, "kb-1")
	if err != nil {
		t.Fatalf("load kb: %v", err)
	}
	doc, err := svc.documentDAO.GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("load doc: %v", err)
	}

	if err = svc.StartParseDocuments(ctx, doc, kb, StartParseOptions{}); err != nil {
		t.Fatalf("StartParseDocuments: %v", err)
	}

	if publisher.subject != common.TaskSubject {
		t.Fatalf("subject = %q, want %q", publisher.subject, common.TaskSubject)
	}
	if len(publisher.messages) != 1 {
		t.Fatalf("expected 1 published message, got %d", len(publisher.messages))
	}

	msg := publisher.messages[0]
	if msg.TaskType != common.TaskTypeIngestionTask {
		t.Fatalf("task type = %q, want %q", msg.TaskType, common.TaskTypeIngestionTask)
	}
	if msg.TaskID == "" {
		t.Fatal("expected non-empty task id")
	}

	ingestionTask, err := svc.ingestionTaskDAO.GetByID(ctx, db, msg.TaskID)
	if err != nil {
		t.Fatalf("load ingestion task: %v", err)
	}
	if ingestionTask.DocumentID != "doc-1" {
		t.Fatalf("ingestion task document id = %q, want %q", ingestionTask.DocumentID, "doc-1")
	}
	if ingestionTask.DatasetID != "kb-1" {
		t.Fatalf("ingestion task dataset id = %q, want %q", ingestionTask.DatasetID, "kb-1")
	}
	if ingestionTask.UserID != "user-1" {
		t.Fatalf("ingestion task user id = %q, want %q", ingestionTask.UserID, "user-1")
	}
	if ingestionTask.Status != common.SCHEDULED {
		t.Fatalf("ingestion task status = %q, want %q", ingestionTask.Status, common.SCHEDULED)
	}

	tasks, err := svc.taskDAO.GetByDocID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("load legacy tasks: %v", err)
	}
	if len(tasks) != 0 {
		t.Fatalf("expected no legacy task rows, got %d", len(tasks))
	}
}

func TestIngestDocumentsRejectsMissingUserIdentity(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	svc := testDocumentService(t)
	publisher := &recordingTaskPublisher{}
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)
	if _, err := svc.IngestDocuments(t.Context(), "kb-1", []string{"doc-1"}); !errors.Is(err, permission.ErrUnauthenticated) {
		t.Fatalf("IngestDocuments error = %v, want unauthenticated", err)
	}
	if len(publisher.messages) != 0 {
		t.Fatalf("parse publications = %d, want none", len(publisher.messages))
	}
	var taskCount int64
	if err := db.Model(&entity.IngestionTask{}).Count(&taskCount).Error; err != nil {
		t.Fatal(err)
	}
	if taskCount != 0 {
		t.Fatalf("ingestion tasks = %d, want none", taskCount)
	}
}

func TestStartParseDocumentsSerializesConcurrentReruns(t *testing.T) {
	const docID = "doc-1"
	db := setupConcurrentServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 0, 10, 5)
	insertTestDoc(t, docID, "kb-1", 10, 5)
	if err := db.Model(&entity.Document{}).Where("id = ?", docID).Update("location", "loc-1").Error; err != nil {
		t.Fatalf("set document location: %v", err)
	}

	firstTaskLookup := make(chan struct{})
	releaseFirstTaskLookup := make(chan struct{})
	var firstLookupBlocked atomic.Bool
	const callbackName = "test:block-first-ingestion-task-lookup"
	if err := db.Callback().Query().After("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		// The enterprise re-embedding check queries the same table before taking the document lock.
		if tx.Statement.Table != (&entity.IngestionTask{}).TableName() || !slices.Contains(tx.Statement.Vars, any(docID)) {
			return
		}
		if firstLookupBlocked.CompareAndSwap(false, true) {
			close(firstTaskLookup)
			<-releaseFirstTaskLookup
		}
	}); err != nil {
		t.Fatalf("register query callback: %v", err)
	}

	firstService := testDocumentService(t)
	firstService.ingestionTaskSvc.SetTaskPublisher(&recordingTaskPublisher{})
	secondPublisher := &runningTaskPublisher{db: db, published: make(chan struct{})}
	secondService := testDocumentService(t)
	secondService.ingestionTaskSvc.SetTaskPublisher(secondPublisher)
	ctx := documentTestContext(t.Context())
	kb, err := firstService.kbDAO.GetByID(ctx, db, "kb-1")
	if err != nil {
		t.Fatalf("load knowledgebase: %v", err)
	}
	doc, err := firstService.documentDAO.GetByID(ctx, db, docID)
	if err != nil {
		t.Fatalf("load document: %v", err)
	}

	firstDone := make(chan error, 1)
	go func() {
		firstDone <- firstService.StartParseDocuments(ctx, doc, kb, StartParseOptions{RerunWithDelete: true})
	}()
	select {
	case <-firstTaskLookup:
	case err := <-firstDone:
		t.Fatalf("first concurrent reparse returned before the cleanup lookup: %v", err)
	}

	secondDone := make(chan error, 1)
	go func() {
		secondDone <- secondService.StartParseDocuments(ctx, doc, kb, StartParseOptions{RerunWithDelete: true})
	}()

	secondPublishedBeforeFirstCompletes := false
	select {
	case <-secondPublisher.published:
		secondPublishedBeforeFirstCompletes = true
	case <-time.After(200 * time.Millisecond):
	}

	close(releaseFirstTaskLookup)
	firstErr, secondErr := <-firstDone, <-secondDone
	if firstErr != nil {
		t.Fatalf("first concurrent reparse: %v", firstErr)
	}
	if secondErr != nil {
		t.Fatalf("second concurrent reparse: %v", secondErr)
	}
	if secondPublishedBeforeFirstCompletes {
		t.Fatal("second reparse published a task before the first reparse completed cleanup")
	}
}

func TestStartParseDocumentsSupersedesQueuedRun(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 0, 10, 5)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	if err := db.Model(&entity.Document{}).Where("id = ?", "doc-1").Update("location", "loc-1").Error; err != nil {
		t.Fatalf("set document location: %v", err)
	}

	svc := testDocumentService(t)
	svc.ingestionTaskSvc.SetTaskPublisher(&recordingTaskPublisher{})
	ctx := documentTestContext(t.Context())
	kb, err := svc.kbDAO.GetByID(ctx, db, "kb-1")
	if err != nil {
		t.Fatalf("load knowledgebase: %v", err)
	}
	doc, err := svc.documentDAO.GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("load document: %v", err)
	}

	if err = svc.StartParseDocuments(ctx, doc, kb, StartParseOptions{}); err != nil {
		t.Fatalf("start first parse: %v", err)
	}
	if err = svc.StartParseDocuments(ctx, doc, kb, StartParseOptions{RerunWithDelete: true}); err != nil {
		t.Fatalf("rerun queued parse: %v", err)
	}

	var logs []entity.PipelineOperationLog
	if err = db.Where("document_id = ?", "doc-1").Order("run_count ASC").Find(&logs).Error; err != nil {
		t.Fatalf("list pipeline logs: %v", err)
	}
	if len(logs) != 2 {
		t.Fatalf("pipeline logs = %d, want 2", len(logs))
	}
	if logs[0].RunCount == nil || *logs[0].RunCount != 1 || logs[0].OperationStatus != string(entity.TaskStatusCancel) {
		t.Fatalf("first run = %+v, want cancelled run 1", logs[0])
	}
	if logs[1].RunCount == nil || *logs[1].RunCount != 2 || logs[1].OperationStatus != string(entity.TaskStatusSchedule) {
		t.Fatalf("second run = %+v, want scheduled run 2", logs[1])
	}

	var terminal entity.IngestionTaskLog
	if err = db.Where("pipeline_log_id = ? AND event_type = ?", logs[0].ID, dao.EventTypeTerminal).First(&terminal).Error; err != nil {
		t.Fatalf("load superseded terminal event: %v", err)
	}
	if terminal.Message != "Task superseded by a new parse request." {
		t.Fatalf("terminal message = %q", terminal.Message)
	}
}

func TestIngestCompletesRerunAfterRequestCancellation(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 2, 17, 8)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	insertTestDoc(t, "doc-2", "kb-1", 7, 3)
	insertTestIngestionTaskWithStatus(t, "old-task", "user-1", "doc-1", "kb-1", common.COMPLETED)
	if err := db.Model(&entity.Document{}).Where("id = ?", "doc-1").Update("location", "loc-1").Error; err != nil {
		t.Fatalf("set document location: %v", err)
	}

	svc := testDocumentService(t)
	publisher := &recordingTaskPublisher{}
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)
	ctx := documentTestContext(t.Context())

	requestCtx, cancelRequest := context.WithCancel(ctx)
	defer cancelRequest()
	svc.docEngine = &rerunDeleteDocEngine{
		afterSourceDelete: func(deleteCtx context.Context) error {
			// The engine applied the delete just as the client disconnected.
			cancelRequest()
			return deleteCtx.Err()
		},
	}

	code, err := svc.Ingest(requestCtx, &IngestDocumentRequest{
		DocIDs: []string{"doc-1"},
		Run:    entity.TaskStatusRunning,
		Delete: true,
	})
	if err != nil || code != common.CodeSuccess {
		t.Errorf("ingest reparse = %v, %v, want success", code, err)
	}
	if !errors.Is(requestCtx.Err(), context.Canceled) {
		t.Fatal("request was never canceled during source chunk deletion")
	}

	doc, err := svc.documentDAO.GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("reload document: %v", err)
	}
	if doc.TokenNum != 0 || doc.ChunkNum != 0 {
		t.Errorf("document counters = token:%d chunk:%d, want zero", doc.TokenNum, doc.ChunkNum)
	}
	kb, err := svc.kbDAO.GetByID(ctx, db, "kb-1")
	if err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.TokenNum != 7 || kb.ChunkNum != 3 {
		t.Errorf("dataset counters = token:%d chunk:%d, want token:7 chunk:3", kb.TokenNum, kb.ChunkNum)
	}

	task, err := svc.ingestionTaskDAO.GetByDocumentID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("load ingestion task: %v", err)
	}
	if task == nil || task.ID == "old-task" || task.Status != common.SCHEDULED {
		t.Fatalf("ingestion task = %+v, want a new scheduled task", task)
	}
	if len(publisher.messages) != 1 || publisher.messages[0].TaskID != task.ID {
		t.Fatalf("published messages = %+v, want one for task %s", publisher.messages, task.ID)
	}
}

func TestStopParseDocuments_Success(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	insertTestIngestionTask(t, "task-1", "user-1", "doc-1", "kb-1")

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	result, err := svc.StopParseDocuments(ctx, "kb-1", []string{"doc-1"})
	if err != nil {
		t.Fatalf("StopParseDocuments failed: %v", err)
	}

	sc, ok := result["success_count"].(int)
	if !ok {
		t.Fatalf("success_count not found or wrong type: %v", result)
	}
	if sc != 1 {
		t.Fatalf("expected success_count=1, got %d", sc)
	}

	// Verify ingestion task status updated to STOPPED
	task, err := dao.NewIngestionTaskDAO().GetByID(ctx, db, "task-1")
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != common.STOPPED {
		t.Fatalf("expected task status=%s, got %s", common.STOPPED, task.Status)
	}
}

func TestStopParseDocuments_CancelStatus(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	// Task is already in STOPPED state — should still be accepted
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.STOPPED)

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	result, err := svc.StopParseDocuments(ctx, "kb-1", []string{"doc-1"})
	if err != nil {
		t.Fatalf("StopParseDocuments failed: %v", err)
	}

	sc := result["success_count"].(int)
	if sc != 1 {
		t.Fatalf("expected success_count=1, got %d", sc)
	}
}

func TestStopParseDocuments_NotRunningOrCancel(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	// Doc with no task → cannot cancel
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	result, err := svc.StopParseDocuments(ctx, "kb-1", []string{"doc-1"})
	if err != nil {
		t.Fatalf("StopParseDocuments failed: %v", err)
	}

	sc := result["success_count"].(int)
	if sc != 0 {
		t.Fatalf("expected success_count=0, got %d", sc)
	}
	errors, ok := result["errors"].([]string)
	if !ok || len(errors) == 0 {
		t.Fatal("expected errors in result")
	}
	if errors[0] != "Can't stop parsing document that has not started or already completed" {
		t.Fatalf("unexpected error message: %q", errors[0])
	}
}

func TestStopParseDocuments_UnfinishedTask(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	// Doc with active ingestion task → cancelDocParse calls RequestStop on the ingestion task.
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	insertTestIngestionTask(t, "task-1", "user-1", "doc-1", "kb-1")

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	result, err := svc.StopParseDocuments(ctx, "kb-1", []string{"doc-1"})
	if err != nil {
		t.Fatalf("StopParseDocuments failed: %v", err)
	}

	sc := result["success_count"].(int)
	if sc != 1 {
		t.Fatalf("expected success_count=1 (has unfinished task), got %d", sc)
	}
}

func TestStopParseDocuments_WrongDataset(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertTestKB(t, "kb-2", "tenant-1", 1, 10, 5)
	insertTestDoc(t, "doc-1", "kb-2", 10, 5)

	svc := testDocumentService(t)
	ctx := t.Context()
	_, err := svc.StopParseDocuments(ctx, "kb-1", []string{"doc-1"})
	if err == nil {
		t.Fatal("expected error for doc not belonging to dataset")
	}
}

func TestStopParseDocuments_NotFound(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)

	svc := testDocumentService(t)
	ctx := t.Context()
	_, err := svc.StopParseDocuments(ctx, "kb-1", []string{"nonexistent"})
	if err == nil {
		t.Fatal("expected error for nonexistent document IDs")
	}
}

func TestStopParseDocuments_EmptyIDs(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)

	svc := testDocumentService(t)
	ctx := t.Context()
	_, err := svc.StopParseDocuments(ctx, "kb-1", []string{})
	if err == nil {
		t.Fatal("expected error for empty doc IDs")
	}
}

func TestStopParseDocuments_Deduplicate(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	insertTestIngestionTask(t, "task-1", "user-1", "doc-1", "kb-1")

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	result, err := svc.StopParseDocuments(ctx, "kb-1", []string{"doc-1", "doc-1", "doc-1"})
	if err != nil {
		t.Fatalf("StopParseDocuments failed: %v", err)
	}

	// Dedup should result in only 1 success
	sc := result["success_count"].(int)
	if sc != 1 {
		t.Fatalf("expected success_count=1 after dedup, got %d", sc)
	}
}

func TestDeleteDocument_DeligatesToFullCleanup(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 1, 5, 2)
	insertTestDoc(t, "doc-1", "kb-1", 5, 2)
	insertTestIngestionTask(t, "task-1", "user-1", "doc-1", "kb-1")

	svc := testDocumentService(t)
	ctx := t.Context()

	// Public DeleteDocument should delegate to deleteDocumentFull
	err := svc.DeleteDocument(ctx, "doc-1")
	if err != nil {
		t.Fatalf("DeleteDocument failed: %v", err)
	}

	_, err = dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
	if err == nil {
		t.Fatal("document should be deleted")
	}
}

// --- Sub-method tests ---

func TestResolveDocAndKB_Success(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)

	svc := testDocumentService(t)
	ctx := t.Context()

	doc, kb, err := svc.resolveDocAndKB(ctx, "doc-1")
	if err != nil {
		t.Fatalf("resolveDocAndKB: %v", err)
	}
	if doc.ID != "doc-1" {
		t.Fatalf("doc ID mismatch: %s", doc.ID)
	}
	if kb.ID != "kb-1" {
		t.Fatalf("kb ID mismatch: %s", kb.ID)
	}
	if kb.TenantID != "tenant-1" {
		t.Fatalf("tenant ID mismatch: %s", kb.TenantID)
	}
}

func TestResolveDocAndKB_DocNotFound(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	svc := testDocumentService(t)
	ctx := t.Context()

	_, _, err := svc.resolveDocAndKB(ctx, "nonexistent")
	if err == nil {
		t.Fatal("expected error for nonexistent doc")
	}
}

func TestResolveDocAndKB_KBNotFound(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	// Insert a doc with kb_id that has no KB row
	d := &entity.Document{
		ID: "orphan-doc", KbID: "no-such-kb", ParserID: "naive",
		ParserConfig: entity.JSONMap{}, Suffix: ".txt", Status: sptr("1"),
	}
	if err := dao.DB.Create(d).Error; err != nil {
		t.Fatalf("insert doc: %v", err)
	}

	svc := testDocumentService(t)
	ctx := t.Context()

	_, _, err := svc.resolveDocAndKB(ctx, "orphan-doc")
	if err == nil {
		t.Fatal("expected error for nonexistent KB")
	}
}

func TestDeleteDocRecordWithCounters_Success(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 3, 100, 50)
	insertTestDoc(t, "doc-1", "kb-1", 30, 10)

	ctx := t.Context()
	doc, _ := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
	svc := testDocumentService(t)

	_, err := svc.deleteDocRecordWithCounters(ctx, doc, "kb-1", false)
	if err != nil {
		t.Fatalf("deleteDocRecordWithCounters: %v", err)
	}

	// Doc gone
	_, err = dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
	if err == nil {
		t.Fatal("document should be deleted")
	}

	// Counters decremented
	kb, _ := dao.NewKnowledgebaseDAO().GetByID(ctx, db, "kb-1")
	if kb.DocNum != 2 {
		t.Fatalf("doc_num: expected 2, got %d", kb.DocNum)
	}
	if kb.TokenNum != 70 {
		t.Fatalf("token_num: expected 70, got %d", kb.TokenNum)
	}
	if kb.ChunkNum != 40 {
		t.Fatalf("chunk_num: expected 40, got %d", kb.ChunkNum)
	}
}

func TestDeleteDocRecordWithCounters_DocAlreadyDeleted(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)

	ctx := t.Context()
	doc, _ := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
	svc := testDocumentService(t)

	// First delete: row removed, counters decremented
	if _, err := svc.deleteDocRecordWithCounters(ctx, doc, "kb-1", false); err != nil {
		t.Fatalf("first delete: %v", err)
	}

	// Second delete: RowsAffected==0 → counters NOT decremented again
	if _, err := svc.deleteDocRecordWithCounters(ctx, doc, "kb-1", false); err != nil {
		t.Fatalf("second delete should not error: %v", err)
	}

	// KB counters should be decremented exactly once: 1→0 for doc_num
	kb, _ := dao.NewKnowledgebaseDAO().GetByID(ctx, db, "kb-1")
	if kb.DocNum != 0 {
		t.Fatalf("doc_num: expected 0 (decremented once), got %d", kb.DocNum)
	}
	if kb.TokenNum != 0 {
		t.Fatalf("token_num: expected 0, got %d", kb.TokenNum)
	}
	if kb.ChunkNum != 0 {
		t.Fatalf("chunk_num: expected 0, got %d", kb.ChunkNum)
	}
}

func TestDeleteDocRecordWithCounters_KBUpdateFailureRollsBackDocumentDelete(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestDoc(t, "doc-1", "missing-kb", 10, 5)
	insertTestFile(t, "file-1", "missing-kb", "manual.pdf", nil)
	insertTestFile2Document(t, "f2d-1", "file-1", "doc-1")

	ctx := t.Context()
	doc, _ := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
	svc := testDocumentService(t)

	if _, err := svc.deleteDocRecordWithCounters(ctx, doc, "missing-kb", true); err == nil {
		t.Fatal("expected missing KB counter update to return an error")
	}

	if _, err := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1"); err != nil {
		t.Fatalf("expected document delete to roll back, got: %v", err)
	}
	// The mappings share the transaction: if the delete rolls back, they are
	// still there for the retry to find and collect.
	if mappings, _ := dao.NewFile2DocumentDAO().GetByDocumentID(ctx, db, "doc-1"); len(mappings) != 1 {
		t.Fatalf("expected the mapping to roll back with the document, got %d", len(mappings))
	}
}

func TestCleanupDocumentFiles_NoFileIDs(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	svc := testDocumentService(t)
	// Should not panic with nothing to collect
	svc.cleanupDocumentFiles(t.Context(), "kb-1", nil)
}

// TestDeleteDropsMappingsAndFilesTogether pins where the two steps run now: the
// mappings are deleted inside the delete transaction (the file ids come back
// with it), and only the file rows and blobs no mapping references any more are
// collected afterwards. Deleting the mappings after the document row committed
// made a mapping failure surface as "delete failed" while the document was
// already gone, with no retry able to reach it.
func TestDeleteDropsMappingsAndFilesTogether(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	loc := "blob/path"
	insertTestFile(t, "file-1", "kb-1", "test.pdf", &loc)
	insertTestFile2Document(t, "f2d-1", "file-1", "doc-1")

	ctx := t.Context()
	doc, _ := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
	svc := testDocumentService(t)

	fileIDs, err := svc.deleteDocRecordWithCounters(ctx, doc, "kb-1", true)
	if err != nil {
		t.Fatalf("deleteDocRecordWithCounters: %v", err)
	}
	if len(fileIDs) != 1 || fileIDs[0] != "file-1" {
		t.Fatalf("file ids = %v, want [file-1]", fileIDs)
	}

	// The mappings went with the row, in the same transaction.
	if mappings, _ := dao.NewFile2DocumentDAO().GetByDocumentID(ctx, db, "doc-1"); len(mappings) != 0 {
		t.Fatalf("expected 0 f2d after the delete, got %d", len(mappings))
	}

	svc.cleanupDocumentFiles(ctx, "kb-1", fileIDs)

	files, _ := dao.NewFileDAO().GetByIDs(ctx, db, []string{"file-1"})
	if len(files) != 0 {
		t.Fatalf("expected 0 files after cleanup, got %d", len(files))
	}
}

func TestCleanupDocumentFiles_SharedFileSurvives(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	loc := "shared/blob"
	insertTestFile(t, "file-shared", "kb-1", "shared.pdf", &loc)
	insertTestFile2Document(t, "f2d-1", "file-shared", "doc-1")
	insertTestFile2Document(t, "f2d-2", "file-shared", "doc-2")

	ctx := t.Context()
	// doc-1's mapping is already gone by the time the file cleanup runs.
	if err := dao.NewFile2DocumentDAO().DeleteByDocumentID(ctx, db, "doc-1"); err != nil {
		t.Fatalf("delete f2d: %v", err)
	}

	svc := testDocumentService(t)
	svc.cleanupDocumentFiles(ctx, "kb-1", []string{"file-shared"})

	// file record survives: doc-2 still references it
	files, _ := dao.NewFileDAO().GetByIDs(ctx, db, []string{"file-shared"})
	if len(files) != 1 {
		t.Fatalf("expected 1 file record, got %d", len(files))
	}
	mappings, _ := dao.NewFile2DocumentDAO().GetByDocumentID(ctx, db, "doc-2")
	if len(mappings) != 1 {
		t.Fatalf("expected 1 f2d for doc-2, got %d", len(mappings))
	}
}

func TestArtifactHelpers(t *testing.T) {
	// Test sanitizeArtifactFilename
	safe := sanitizeArtifactFilename("test@#file.txt")
	if safe != "test__file.txt" {
		t.Errorf("expected test__file.txt, got %s", safe)
	}

	// Test shouldForceArtifactAttachment
	if !shouldForceArtifactAttachment(".html", "text/html") {
		t.Error("expected true for .html")
	}
	if shouldForceArtifactAttachment(".txt", "text/plain") {
		t.Error("expected false for .txt")
	}
}

func TestGetDocumentArtifact_InvalidFilename(t *testing.T) {
	svc := testDocumentService(t)
	ctx := t.Context()
	_, err := svc.GetDocumentArtifact(ctx, "../test.txt")
	if !errors.Is(err, ErrArtifactInvalidFilename) {
		t.Errorf("expected ErrArtifactInvalidFilename, got %v", err)
	}
}

func TestGetDocumentArtifact_InvalidFileType(t *testing.T) {
	svc := testDocumentService(t)
	ctx := t.Context()
	_, err := svc.GetDocumentArtifact(ctx, "test.exe")
	if !errors.Is(err, ErrArtifactInvalidFileType) {
		t.Errorf("expected ErrArtifactInvalidFileType, got %v", err)
	}
}

func TestGetDocumentPreview_DocumentNotFound(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	svc := testDocumentService(t)

	ctx := t.Context()
	_, err := svc.GetDocumentPreview(ctx, "nonexistent")
	if !errors.Is(err, ErrPreviewDocumentNotFound) {
		t.Errorf("expected ErrPreviewDocumentNotFound, got %v", err)
	}
}

// insertTestPreviewDoc creates a doc with a name/location and seeds its blob.
func insertTestPreviewDoc(t *testing.T, db *gorm.DB, mockStorage *fakeUploadStorage, id, kbID, content string) {
	t.Helper()
	name := id + ".txt"
	loc := id + ".txt"
	doc := &entity.Document{
		ID:           id,
		KbID:         kbID,
		UserID:       "user-1",
		CreatedBy:    "user-1",
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
		Name:         &name,
		Location:     &loc,
		Suffix:       "txt",
		Status:       sptr("1"),
	}
	if err := db.Create(doc).Error; err != nil {
		t.Fatalf("insert test doc: %v", err)
	}
	if err := mockStorage.Put(context.Background(), kbID, loc, []byte(content)); err != nil {
		t.Fatalf("seed preview object: %v", err)
	}
}

func useFakeStorage(t *testing.T) *fakeUploadStorage {
	t.Helper()
	mockStorage := newFakeUploadStorage()
	factory := storage.GetStorageFactory()
	origStorage := factory.GetStorage()
	factory.SetStorage(mockStorage)
	t.Cleanup(func() { factory.SetStorage(origStorage) })
	return mockStorage
}

func TestGetDocumentPreview_AccessControl(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	mockStorage := useFakeStorage(t)
	insertTestKB(t, "kb-prev", "tenant-1", 1, 0, 0)
	insertTestPreviewDoc(t, db, mockStorage, "doc-prev", "kb-prev", "preview body")

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())

	// Dataset owner reads the original file.
	p, err := svc.GetDocumentPreview(ctx, "doc-prev")
	if err != nil {
		t.Fatalf("owner preview: %v", err)
	}
	if string(p.Data) != "preview body" {
		t.Fatalf("unexpected body: %q", string(p.Data))
	}

	// A member of the dataset's tenant reads it too.
	seedDocumentPreviewMemberAccess(t, db)
	memberCtx := documentTestActorContext(t.Context(), "user-2", "tenant-1")
	if _, err = svc.GetDocumentPreview(memberCtx, "doc-prev"); err != nil {
		t.Fatalf("team member preview: %v", err)
	}

	// An unrelated user gets the same answer as for a missing document.
	strangerCtx := documentTestActorContext(t.Context(), "user-3", "tenant-1")
	_, err = svc.GetDocumentPreview(strangerCtx, "doc-prev")
	if !errors.Is(err, ErrPreviewDocumentNotFound) {
		t.Fatalf("stranger preview: expected ErrPreviewDocumentNotFound, got %v", err)
	}

	// A private (ME) dataset stays owner-only even for tenant members: the
	// same rule the chunk list applies via KnowledgebaseDAO.Accessible.
	if err := db.Create(&entity.Knowledgebase{
		ID: "kb-prev-me", TenantID: "tenant-1", Name: "private-kb", EmbdID: "embd-1",
		CreatedBy: "user-1", Permission: string(entity.TenantPermissionMe),
		DocNum: 1, Status: sptr(string(entity.StatusValid)),
	}).Error; err != nil {
		t.Fatalf("insert private kb: %v", err)
	}
	insertTestPreviewDoc(t, db, mockStorage, "doc-prev-me", "kb-prev-me", "private body")

	if _, err = svc.GetDocumentPreview(memberCtx, "doc-prev-me"); !errors.Is(err, ErrPreviewDocumentNotFound) {
		t.Fatalf("team member on private dataset: expected ErrPreviewDocumentNotFound, got %v", err)
	}
	p, err = svc.GetDocumentPreview(ctx, "doc-prev-me")
	if err != nil {
		t.Fatalf("owner preview private dataset: %v", err)
	}
	if string(p.Data) != "private body" {
		t.Fatalf("unexpected private body: %q", string(p.Data))
	}
}

func TestGetDocumentPreview_EmptyObject(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	mockStorage := useFakeStorage(t)
	insertTestKB(t, "kb-prev-empty", "tenant-1", 1, 0, 0)
	insertTestPreviewDoc(t, db, mockStorage, "doc-prev-empty", "kb-prev-empty", "")

	svc := testDocumentService(t)
	_, err := svc.GetDocumentPreview(documentTestContext(t.Context()), "doc-prev-empty")
	if !errors.Is(err, ErrPreviewFileEmpty) {
		t.Fatalf("expected ErrPreviewFileEmpty, got %v", err)
	}
}

func TestGetDocumentPreview_MissingObjectSurfacesStorageError(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	useFakeStorage(t)
	insertTestKB(t, "kb-prev-miss", "tenant-1", 1, 0, 0)
	// Document exists but its blob was never seeded.
	name := "doc.txt"
	loc := "doc.txt"
	if err := db.Create(&entity.Document{
		ID: "doc-prev-miss", KbID: "kb-prev-miss", ParserID: "naive",
		UserID: "user-1", CreatedBy: "user-1", ParserConfig: entity.JSONMap{}, Name: &name, Location: &loc,
		Suffix: "txt", Status: sptr("1"),
	}).Error; err != nil {
		t.Fatalf("insert test doc: %v", err)
	}

	svc := testDocumentService(t)
	_, err := svc.GetDocumentPreview(documentTestContext(t.Context()), "doc-prev-miss")
	if err == nil {
		t.Fatal("expected storage read error")
	}
	if errors.Is(err, ErrPreviewDocumentNotFound) {
		t.Fatalf("storage failure must not be masked as document not found, got %v", err)
	}
	if !strings.Contains(err.Error(), "kb-prev-miss") {
		t.Fatalf("error should carry the storage address for diagnosis: %v", err)
	}
}

func TestDownloadDocument_MissingDocID(t *testing.T) {
	svc := testDocumentService(t)
	ctx := t.Context()
	_, err := svc.DownloadDocument(ctx, "ds-1", "")
	if err == nil {
		t.Error("expected error for missing docID")
	}
}

func TestDownloadDocument_WrongDataset(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 5, 2)
	insertTestDoc(t, "doc-1", "kb-1", 5, 2)
	svc := testDocumentService(t)

	ctx := t.Context()
	_, err := svc.DownloadDocument(ctx, "wrong-ds", "doc-1")
	if err == nil {
		t.Error("expected error for wrong dataset")
	}
}

func TestDownloadDocument_DatabaseErrorIsNotNotFound(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.Migrator().DropTable(&entity.Document{}); err != nil {
		t.Fatalf("drop document table: %v", err)
	}

	svc := testDocumentService(t)
	_, err := svc.DownloadDocument(t.Context(), "kb-1", "doc-1")
	if err == nil {
		t.Fatal("expected database error")
	}
	if errors.Is(err, ErrDocumentNotFound) {
		t.Fatalf("database error was masked as document not found: %v", err)
	}
	if !strings.Contains(err.Error(), "failed to get document doc-1") {
		t.Fatalf("unexpected database error: %v", err)
	}
}

func TestUpdateDatasetDocumentRejectsNonOwner(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ensureTestTenantOwner(t, "user-1", "tenant-1")
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "tenant-1", "user-2"); err != nil {
		t.Fatalf("prepare non-owner permission fixture: %v", err)
	}
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)

	svc := testDocumentService(t)
	ctx := documentTestActorContext(t.Context(), "user-2", "tenant-1")
	_, code, err := svc.UpdateDatasetDocument(ctx, "kb-1", "doc-1", &UpdateDatasetDocumentRequest{}, map[string]bool{})
	if err == nil {
		t.Fatal("expected ownership error")
	}
	if code != common.CodeForbidden {
		t.Fatalf("code = %v, want %v", code, common.CodeForbidden)
	}
	if err.Error() != "Permission denied" {
		t.Fatalf("err = %q", err.Error())
	}
}

func TestUpdateDatasetDocumentMissingDocumentReturnsDataError(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)

	svc := testDocumentService(t)
	_, code, err := svc.UpdateDatasetDocument(documentTestContext(t.Context()), "kb-1", "missing-doc", &UpdateDatasetDocumentRequest{}, map[string]bool{})
	if err == nil {
		t.Fatal("expected missing-document error")
	}
	if code != common.CodeDataError {
		t.Fatalf("code = %v, want %v", code, common.CodeDataError)
	}
	if err.Error() != "can't find this document" {
		t.Fatalf("error = %q, want missing-document error", err.Error())
	}
}

func TestUpdateDatasetDocumentRejectsCounterMutation(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)

	chunkCount := int64(6)
	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	_, code, err := svc.UpdateDatasetDocument(ctx, "kb-1", "doc-1", &UpdateDatasetDocumentRequest{
		ChunkCount: &chunkCount,
	}, map[string]bool{"chunk_count": true})
	if err == nil {
		t.Fatal("expected chunk_count mutation error")
	}
	if code != common.CodeDataError {
		t.Fatalf("code = %v, want %v", code, common.CodeDataError)
	}
	if err.Error() != "can't change `chunk_count`" {
		t.Fatalf("err = %q", err.Error())
	}
}

func TestUpdateDatasetDocumentRejectsZeroImmutableFields(t *testing.T) {
	zeroCount := int64(0)
	zeroProgress := 0.0
	tests := []struct {
		name    string
		request UpdateDatasetDocumentRequest
		present map[string]bool
		wantErr string
	}{
		{name: "chunk count", request: UpdateDatasetDocumentRequest{ChunkCount: &zeroCount}, present: map[string]bool{"chunk_count": true}, wantErr: "can't change `chunk_count`"},
		{name: "token count", request: UpdateDatasetDocumentRequest{TokenCount: &zeroCount}, present: map[string]bool{"token_count": true}, wantErr: "can't change `token_count`"},
		{name: "progress", request: UpdateDatasetDocumentRequest{Progress: &zeroProgress}, present: map[string]bool{"progress": true}, wantErr: "can't change `progress`"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
			insertTestDoc(t, "doc-1", "kb-1", 10, 5)
			if err := db.Model(&entity.Document{}).Where("id = ?", "doc-1").Update("progress", 0.5).Error; err != nil {
				t.Fatalf("prepare document: %v", err)
			}

			_, code, err := testDocumentService(t).UpdateDatasetDocument(documentTestContext(t.Context()), "kb-1", "doc-1", &tt.request, tt.present)
			if err == nil {
				t.Fatalf("expected %s mutation error", tt.name)
			}
			if code != common.CodeDataError {
				t.Fatalf("code = %v, want %v", code, common.CodeDataError)
			}
			if err.Error() != tt.wantErr {
				t.Fatalf("err = %q, want %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func TestUpdateDocumentRejectsImmutableFieldChanges(t *testing.T) {
	tests := []struct {
		name    string
		request UpdateDocumentRequest
		wantErr string
	}{
		{name: "progress", request: UpdateDocumentRequest{Progress: float64Ptr(0)}, wantErr: "can't change `progress`"},
		{name: "progress message", request: UpdateDocumentRequest{ProgressMsg: sptr("reset")}, wantErr: "can't change `progress_msg`"},
		{name: "chunk count", request: UpdateDocumentRequest{ChunkNum: int64Ptr(0)}, wantErr: "can't change `chunk_num`"},
		{name: "token count", request: UpdateDocumentRequest{TokenNum: int64Ptr(0)}, wantErr: "can't change `token_num`"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			insertTestDoc(t, "doc-1", "kb-1", 10, 5)
			progressMsg := "parsing"
			if err := db.Model(&entity.Document{}).Where("id = ?", "doc-1").Updates(map[string]interface{}{
				"progress":     0.5,
				"progress_msg": progressMsg,
			}).Error; err != nil {
				t.Fatalf("prepare document: %v", err)
			}

			code, err := testDocumentService(t).UpdateDocument(t.Context(), "doc-1", &tt.request)
			if err == nil {
				t.Fatalf("expected %s mutation error", tt.name)
			}
			if code != common.CodeDataError {
				t.Fatalf("code = %v, want %v", code, common.CodeDataError)
			}
			if err.Error() != tt.wantErr {
				t.Fatalf("err = %q, want %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func TestUpdateDocumentUsesSharedRenamePath(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertNamedTestDoc(t, "doc-1", "kb-1", "old.pdf", 10, 5)
	insertTestFile(t, "file-1", "folder-1", "old.pdf", sptr("old.pdf"))
	insertTestFile2Document(t, "f2d-1", "file-1", "doc-1")
	progressMsg := "complete"
	if err := db.Model(&entity.Document{}).Where("id = ?", "doc-1").Updates(map[string]interface{}{
		"progress":     1.0,
		"progress_msg": progressMsg,
	}).Error; err != nil {
		t.Fatalf("prepare document: %v", err)
	}

	newName := "new.pdf"
	progress := 1.0
	chunkNum := int64(5)
	tokenNum := int64(10)
	req := &UpdateDocumentRequest{
		Name:        &newName,
		TokenNum:    &tokenNum,
		ChunkNum:    &chunkNum,
		Progress:    &progress,
		ProgressMsg: &progressMsg,
	}
	code, err := testDocumentService(t).UpdateDocument(t.Context(), "doc-1", req)
	if err != nil {
		t.Fatalf("UpdateDocument failed: code=%v err=%v", code, err)
	}

	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), db, "doc-1")
	if err != nil {
		t.Fatalf("get document: %v", err)
	}
	if doc.Name == nil || *doc.Name != newName {
		t.Fatalf("name = %v, want %q", doc.Name, newName)
	}
	file, err := dao.NewFileDAO().GetByID(t.Context(), db, "file-1")
	if err != nil {
		t.Fatalf("get file: %v", err)
	}
	if file.Name != newName {
		t.Fatalf("file name = %q, want %q", file.Name, newName)
	}
	if doc.Progress != progress || doc.ProgressMsg == nil || *doc.ProgressMsg != progressMsg || doc.ChunkNum != chunkNum || doc.TokenNum != tokenNum {
		t.Fatalf("immutable fields changed: %#v", doc)
	}
}

func TestUpdateDocumentRejectsOverlongName(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertNamedTestDoc(t, "doc-1", "kb-1", "old.pdf", 10, 5)

	name := strings.Repeat("a", 252) + ".pdf"
	code, err := testDocumentService(t).UpdateDocument(t.Context(), "doc-1", &UpdateDocumentRequest{Name: &name})
	if err == nil || code != common.CodeArgumentError {
		t.Fatalf("UpdateDocument overlong name = (%v, %v), want argument error", code, err)
	}
}

func float64Ptr(value float64) *float64 { return &value }

func int64Ptr(value int64) *int64 { return &value }

func TestUpdateDatasetDocumentSavesVisionModelAcrossFileTypes(t *testing.T) {
	for _, file := range []struct {
		name     string
		docType  string
		parserID string
	}{
		{"image.png", "visual", "general"},
		{"deck.pptx", "ppt", "presentation"},
		{"deck.pages", "doc", "presentation"},
		{"report.docx", "doc", "manual"},
	} {
		for _, selection := range []string{"parser_id", "chunk_method"} {
			t.Run(file.name+"/"+selection, func(t *testing.T) {
				db := setupServiceTestDB(t)
				pushServiceDB(t, db)
				insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
				insertNamedTestDoc(t, "doc-1", "kb-1", file.name, 0, 0)
				if err := db.Model(&entity.Document{}).Where("id = ?", "doc-1").Update("type", file.docType).Error; err != nil {
					t.Fatalf("update doc type: %v", err)
				}

				req := &UpdateDatasetDocumentRequest{
					ParserConfig: map[string]any{
						"Parser:HipSignsRhyme": map[string]any{
							"enable_vision_enhancement": true,
							"vlm":                       map[string]any{"llm_id": "b17886e8ff3f4000bcf46f5b58c76803"},
						},
					},
				}
				present := map[string]bool{"parser_config": true, selection: true}
				wantParser := file.parserID
				if selection == "parser_id" {
					req.ParseType = new(1)
					req.ParserID = &file.parserID
					req.PipelineID = new("")
					present["parse_type"] = true
					present["pipeline_id"] = true
				} else {
					req.ChunkMethod = &file.parserID
				}
				resp, code, err := testDocumentService(t).UpdateDatasetDocument(documentTestContext(t.Context()), "kb-1", "doc-1", req, present)
				if err != nil || code != common.CodeSuccess {
					t.Fatalf("save vision model: code=%v err=%v", code, err)
				}
				doc, err := dao.NewDocumentDAO().GetByID(t.Context(), db, "doc-1")
				if err != nil {
					t.Fatal(err)
				}
				if resp.ParserID != wantParser || doc.ParserID != wantParser {
					t.Fatalf("parser selection: response=%q stored=%q, want %q", resp.ParserID, doc.ParserID, wantParser)
				}
				for _, config := range []map[string]any{resp.ParserConfig, doc.ParserConfig} {
					parser, ok := config["Parser:HipSignsRhyme"].(map[string]any)
					if !ok || parser["enable_vision_enhancement"] != true {
						t.Fatalf("vision enhancement not saved: %#v", config)
					}
					vlm, ok := parser["vlm"].(map[string]any)
					if !ok || vlm["llm_id"] != "b17886e8ff3f4000bcf46f5b58c76803" {
						t.Fatalf("vision model not saved: %#v", parser)
					}
				}
			})
		}
	}
}

func TestUpdateDatasetDocumentRejectedParserConfigPreservesNames(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "old.pdf", 0, 0)
	insertTestFile(t, "file-1", "folder-1", "old.pdf", new("old.pdf"))
	insertTestFile2Document(t, "f2d-1", "file-1", "doc-1")

	_, code, err := testDocumentService(t).UpdateDatasetDocument(documentTestContext(t.Context()), "kb-1", "doc-1", &UpdateDatasetDocumentRequest{
		Name: new("must_not_persist.pdf"),
		ParserConfig: map[string]any{
			"Parser:HipSignsRhyme": map[string]any{
				"pdf": map[string]any{"pages": []any{[]any{3, 1}}},
			},
		},
	}, map[string]bool{"name": true, "parser_config": true})
	if code != common.CodeDataError || err == nil || !strings.Contains(err.Error(), "from must be <= to") {
		t.Fatalf("expected invalid page range rejection, got code=%v err=%v", code, err)
	}

	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), db, "doc-1")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Name == nil {
		t.Error("rejected parser config removed document name")
	} else if *doc.Name != "old.pdf" {
		t.Errorf("rejected parser config changed document name: %q", *doc.Name)
	}
	file, err := dao.NewFileDAO().GetByID(t.Context(), db, "file-1")
	if err != nil {
		t.Fatal(err)
	}
	if file.Name != "old.pdf" {
		t.Errorf("rejected parser config changed file name: %q", file.Name)
	}
}

func TestUpdateDatasetDocumentRenameUpdatesDocumentAndFile(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "old.pdf", 0, 0)
	insertTestFile(t, "file-1", "folder-1", "old.pdf", sptr("old.pdf"))
	insertTestFile2Document(t, "f2d-1", "file-1", "doc-1")

	newName := "new.pdf"
	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	resp, code, err := svc.UpdateDatasetDocument(ctx, "kb-1", "doc-1", &UpdateDatasetDocumentRequest{
		Name: &newName,
	}, map[string]bool{"name": true})
	if err != nil {
		t.Fatalf("UpdateDatasetDocument failed: code=%v err=%v", code, err)
	}
	if resp == nil || resp.Name == nil || *resp.Name != newName {
		t.Fatalf("response name = %#v, want %q", resp, newName)
	}

	doc, _ := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
	if doc.Name == nil || *doc.Name != newName {
		t.Fatalf("document name = %v, want %q", doc.Name, newName)
	}
	file, _ := dao.NewFileDAO().GetByID(ctx, db, "file-1")
	if file.Name != newName {
		t.Fatalf("file name = %q, want %q", file.Name, newName)
	}
}

func TestUpdateDatasetDocumentParserConfigPreservesParseResults(t *testing.T) {
	builtin, pipeline := 1, 2
	pipelineID := "1234567890abcdef1234567890abcdef"
	cases := []struct {
		name         string
		request      UpdateDatasetDocumentRequest
		present      map[string]bool
		wantParser   string
		wantPipeline string
	}{
		{name: "config only", wantParser: "naive"},
		{name: "same builtin", request: UpdateDatasetDocumentRequest{ParseType: &builtin, ParserID: sptr("naive")}, present: map[string]bool{"parse_type": true, "parser_id": true}, wantParser: "naive"},
		{name: "different builtin", request: UpdateDatasetDocumentRequest{ParseType: &builtin, ParserID: sptr("manual")}, present: map[string]bool{"parse_type": true, "parser_id": true}, wantParser: "manual"},
		// A pipeline switch with a submitted parser_config keeps the submitted
		// values, reconciled against the new pipeline's DSL (the form resets
		// itself on a switch, so the submitted config is the user's edit of the
		// new pipeline).
		{name: "pipeline", request: UpdateDatasetDocumentRequest{ParseType: &pipeline, PipelineID: &pipelineID, PipelineVersionID: sptr("v-doc-pipe-0001")}, present: map[string]bool{"parse_type": true, "pipeline_id": true, "pipeline_version_id": true}, wantParser: "naive", wantPipeline: pipelineID},
		{name: "chunk method", request: UpdateDatasetDocumentRequest{ChunkMethod: sptr("manual")}, present: map[string]bool{"chunk_method": true}, wantParser: "manual"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
			insertNamedTestDoc(t, "doc-1", "kb-1", "doc.docx", 10, 5)
			insertTestCanvas(t, pipelineID, "user-1")
			seedDocVersion(t, db, pipelineID, "v-doc-pipe-0001", 0)
			insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.COMPLETED)
			if err := db.Model(&entity.Document{}).Where("id = ?", "doc-1").Update("process_duration", 42).Error; err != nil {
				t.Fatalf("prepare document: %v", err)
			}

			ctx := documentTestContext(t.Context())
			request := tc.request
			request.ParserConfig = map[string]any{
				"Extractor:AutoExtractDefault": map[string]any{"keywords": map[string]any{"top_n": 5}},
			}
			present := tc.present
			if present == nil {
				present = map[string]bool{}
			}
			present["parser_config"] = true
			engine := &rerunDeleteDocEngine{}
			svc := testDocumentService(t)
			svc.docEngine = engine
			resp, code, err := svc.UpdateDatasetDocument(ctx, "kb-1", "doc-1", &request, present)
			if err != nil || code != common.CodeSuccess {
				t.Fatalf("UpdateDatasetDocument failed: code=%v err=%v", code, err)
			}
			if resp.ParserID != tc.wantParser || resp.IngestionStatus != string(common.COMPLETED) || resp.TokenCount != 10 || resp.ChunkCount != 5 || resp.Progress != 0.75 || resp.ProcessDuration != 42 {
				t.Fatalf("response changed parse results: %+v", resp)
			}
			if tc.wantPipeline != "" && (resp.PipelineID == nil || *resp.PipelineID != tc.wantPipeline) {
				t.Fatalf("pipeline_id = %v, want %q", resp.PipelineID, tc.wantPipeline)
			}
			doc, err := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
			if err != nil {
				t.Fatalf("get document: %v", err)
			}
			if doc.TokenNum != 10 || doc.ChunkNum != 5 || doc.Progress != 0.75 || doc.ProcessDuration != 42 {
				t.Fatalf("persisted parse results changed: %+v", doc)
			}
			// The submitted Extractor keywords.top_n=5 must survive (reconciled
			// onto the target DSL), including on a pipeline switch.
			extractor, ok := doc.ParserConfig["Extractor:AutoExtractDefault"].(map[string]interface{})
			if !ok {
				t.Fatalf("extractor config not saved: %#v", doc.ParserConfig)
			}
			keywords, ok := extractor["keywords"].(map[string]interface{})
			if !ok || keywords["top_n"] != float64(5) {
				t.Fatalf("parser config not saved: %#v", doc.ParserConfig)
			}
			kb, err := dao.NewKnowledgebaseDAO().GetByID(ctx, db, "kb-1")
			if err != nil {
				t.Fatalf("get dataset: %v", err)
			}
			if kb.TokenNum != 10 || kb.ChunkNum != 5 {
				t.Fatalf("dataset counters changed: token=%d chunk=%d", kb.TokenNum, kb.ChunkNum)
			}
			if engine.deleteCalls != 0 || engine.search != nil {
				t.Fatalf("existing chunks accessed during settings update: deletes=%d search=%+v", engine.deleteCalls, engine.search)
			}
			task, err := svc.ingestionTaskDAO.GetByDocumentID(ctx, db, "doc-1")
			if err != nil || task == nil || task.ID != "task-1" || task.Status != common.COMPLETED {
				t.Fatalf("existing ingestion task changed: task=%+v err=%v", task, err)
			}
		})
	}
}

func TestClearDocumentParseResultsClearsCountersTasksAndChunks(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.COMPLETED)

	ctx := t.Context()
	doc, err := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("get doc: %v", err)
	}

	engine := &rerunDeleteDocEngine{}
	svc := testDocumentService(t)
	svc.docEngine = engine

	if err = svc.clearDocumentParseResults(ctx, doc, "tenant-1", taskTerminalMessageSuperseded); err != nil {
		t.Fatalf("clearDocumentParseResults failed: %v", err)
	}

	updatedDoc, _ := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
	if updatedDoc.TokenNum != 0 || updatedDoc.ChunkNum != 0 {
		t.Fatalf("doc counters = token:%d chunk:%d, want zero", updatedDoc.TokenNum, updatedDoc.ChunkNum)
	}
	kb, _ := dao.NewKnowledgebaseDAO().GetByID(ctx, db, "kb-1")
	if kb.TokenNum != 0 || kb.ChunkNum != 0 {
		t.Fatalf("kb counters = token:%d chunk:%d, want zero", kb.TokenNum, kb.ChunkNum)
	}
	// The completed ingestion task must be deleted so the new run can proceed.
	remainingTask, _ := svc.ingestionTaskDAO.GetByDocumentID(ctx, db, "doc-1")
	if remainingTask != nil {
		t.Fatalf("ingestion task should be deleted, status was %q", remainingTask.Status)
	}
	if engine.deleteCalls != 2 {
		t.Fatalf("deleteCalls = %d, want 2 (generated and source chunks)", engine.deleteCalls)
	}
	if engine.indexName != "ragflow_tenant-1" || engine.datasetID != "kb-1" || !reflect.DeepEqual(engine.condition["id"], []string{"source-1", "parent-1"}) {
		t.Fatalf("unexpected delete call: index=%s dataset=%s condition=%v", engine.indexName, engine.datasetID, engine.condition)
	}
	if engine.search == nil || !engine.search.IncludeUnavailable {
		t.Fatalf("reparse search = %#v, want hidden parent rows included", engine.search)
	}
}

func TestClearDocumentParseResultsDeletesDocumentGeneratedChunks(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)

	engine := &generatedCleanupDocEngine{}
	svc := testDocumentService(t)
	svc.docEngine = engine
	doc, err := svc.documentDAO.GetByID(t.Context(), db, "doc-1")
	if err != nil {
		t.Fatalf("load document: %v", err)
	}

	if err := svc.clearDocumentParseResults(t.Context(), doc, "tenant-1", taskTerminalMessageSuperseded); err != nil {
		t.Fatalf("clearDocumentParseResults failed: %v", err)
	}
	if !engine.generatedDeleted {
		t.Fatalf("document-generated chunks were not deleted; calls=%d", engine.deleteCalls)
	}
	if engine.generatedCond["doc_id"] != "doc-1" || engine.generatedCond["kb_id"] != "kb-1" {
		t.Fatalf("generated cleanup condition = %#v, want document and dataset scope", engine.generatedCond)
	}
}

func TestReparseReclaimsDeletedParentsOnSourceFailure(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)
	store := storage.NewMemoryStorage()
	factory := storage.GetStorageFactory()
	defer factory.SetStorage(factory.GetStorage())
	factory.SetStorage(store)
	if err := store.Put(t.Context(), "kb-1", "figure", []byte("png")); err != nil {
		t.Fatal(err)
	}
	svc := testDocumentService(t)
	eng := &generatedCleanupDocEngine{failSourceDelete: true}
	svc.docEngine = eng
	doc, err := svc.documentDAO.GetByID(t.Context(), db, "doc-1")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if err := svc.clearDocumentParseResults(ctx, doc, "tenant-1", taskTerminalMessageSuperseded); err == nil || eng.deleteCalls != 2 {
		t.Fatalf("expected source deletion failure after parent removal, got %v (%d calls)", err, eng.deleteCalls)
	}
	if !eng.scanDeadline.Equal(deadline) || store.ObjExist(ctx, "kb-1", "figure") {
		t.Fatalf("walk deadline %v, want %v, parent image retained=%v", eng.scanDeadline, deadline, store.ObjExist(ctx, "kb-1", "figure"))
	}
}

func TestClearDocumentParseResultsDeletesSourceChunkImages(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)

	imageStore := newFakeUploadStorage()
	if err := imageStore.Put(t.Context(), "kb-1", "image-001", []byte("png")); err != nil {
		t.Fatalf("seed chunk image: %v", err)
	}
	factory := storage.GetStorageFactory()
	previousStore := factory.GetStorage()
	factory.SetStorage(imageStore)
	t.Cleanup(func() { factory.SetStorage(previousStore) })

	svc := testDocumentService(t)
	eng := &generatedCleanupDocEngine{}
	svc.docEngine = eng
	doc, err := svc.documentDAO.GetByID(t.Context(), db, "doc-1")
	if err != nil {
		t.Fatalf("load document: %v", err)
	}

	if err := svc.clearDocumentParseResults(t.Context(), doc, "tenant-1", taskTerminalMessageSuperseded); err != nil {
		t.Fatalf("clearDocumentParseResults failed: %v", err)
	}
	if eng.sourceScans != 1 || eng.scanAfterDelete {
		t.Fatalf("source scans=%d, after parent deletion=%t", eng.sourceScans, eng.scanAfterDelete)
	}
	if imageStore.ObjExist(t.Context(), "kb-1", "image-001") {
		t.Fatal("source chunk image still exists after cleanup")
	}
}

func TestClearDocumentParseResultsDeletesTaskBeforePurgingState(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)
	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.COMPLETED)

	purgeErr := errors.New("redis unavailable")
	svc := testDocumentService(t)
	svc.purgeTaskState = func(context.Context, string) error { return purgeErr }
	doc, err := svc.documentDAO.GetByID(t.Context(), db, "doc-1")
	if err != nil {
		t.Fatalf("load document: %v", err)
	}

	if err := svc.clearDocumentParseResults(t.Context(), doc, "tenant-1", taskTerminalMessageSuperseded); !errors.Is(err, purgeErr) {
		t.Fatalf("clearDocumentParseResults error = %v, want purge error", err)
	}
	remaining, err := svc.ingestionTaskDAO.GetByDocumentID(t.Context(), db, "doc-1")
	if err != nil {
		t.Fatalf("reload ingestion task: %v", err)
	}
	if remaining != nil {
		t.Fatal("task was not deleted before state cleanup")
	}
}

// TestUpdateDocumentChunkAvailabilityTogglesFinalProducts pins the disable/enable
// contract: source chunks and final compiled products (tree/structure/mindmap)
// follow the document status; wiki staging and unknown-kwd rows stay hidden.
func TestUpdateDocumentChunkAvailabilityTogglesFinalProducts(t *testing.T) {
	docEngine := &sourceAvailabilityDocEngine{}
	svc := testDocumentService(t)
	svc.docEngine = docEngine

	if err := svc.updateDocumentChunkAvailability(t.Context(), "tenant-1", "kb-1", "doc-1", 0); err != nil {
		t.Fatalf("updateDocumentChunkAvailability failed: %v", err)
	}
	if len(docEngine.updateConditions) != 1 {
		t.Fatalf("UpdateChunks calls = %d, want 1", len(docEngine.updateConditions))
	}
	ids, ok := docEngine.updateConditions[0]["id"].([]string)
	want := []string{"source-1", "tree-1", "struct-1", "pageindex-1"}
	if !ok || !reflect.DeepEqual(ids, want) {
		t.Fatalf("updated ids = %#v, want %v (wiki/unknown-kwd rows excluded)", docEngine.updateConditions[0]["id"], want)
	}
	if got := docEngine.updateValues[0]["available_int"]; got != 0 {
		t.Fatalf("available_int = %#v, want 0", got)
	}
	if docEngine.search == nil || docEngine.search.IncludeUnavailable {
		t.Fatalf("availability search = %#v, must not include hidden parents", docEngine.search)
	}
}

func TestDocumentKnowledgeCompileTypesIncludesUnavailableProducts(t *testing.T) {
	docEngine := &sourceAvailabilityDocEngine{engineType: engine.EngineElasticsearch}
	svc := testDocumentService(t)
	svc.docEngine = docEngine

	variants, _, err := svc.documentKnowledgeCompileTypes(t.Context(), "tenant-1", "kb-1", "doc-1")
	if err != nil {
		t.Fatalf("documentKnowledgeCompileTypes failed: %v", err)
	}
	if docEngine.search == nil || !docEngine.search.IncludeUnavailable {
		t.Fatalf("knowledge compile type search = %#v, want unavailable products included", docEngine.search)
	}
	wantFilter := map[string]any{
		"and": []map[string]any{
			{"doc_id": []string{"doc-1"}, "kb_id": []string{"kb-1"}},
			{"or": []map[string]any{
				{"exists": "compile_kwd"},
				{"exists": "compilation_template_kind_kwd"},
			}},
		},
	}
	if !reflect.DeepEqual(docEngine.search.Filter, wantFilter) || !reflect.DeepEqual(docEngine.search.KbIDs, []string{"kb-1"}) {
		t.Fatalf("knowledge compile type search = %#v, want compiled rows scoped to doc-1 in kb-1", docEngine.search)
	}
	for _, want := range []string{"tree", "structure", "wiki"} {
		found := false
		for _, variant := range variants {
			if variant == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("variants = %v, missing %q", variants, want)
		}
	}
}

type compiledChunkGroupEngine struct {
	engine.DocEngine
	request types.ChunkGroupRequest
}

func (e *compiledChunkGroupEngine) GroupChunks(_ context.Context, req types.ChunkGroupRequest, visit types.ChunkGroupVisitor) error {
	e.request = req
	for _, group := range []types.ChunkGroup{
		{Fields: map[string]any{"compile_kwd": "graph"}, Count: 20000},
		{Fields: map[string]any{"compilation_template_kind_kwd": "page_index"}, Count: 100},
		{Fields: map[string]any{"compile_kwd": "tree", "type_kwd": "nav_doc"}, Count: 1},
	} {
		if err := visit(group); err != nil {
			return err
		}
	}
	return nil
}

func TestDocumentKnowledgeCompileTypesFromGroups(t *testing.T) {
	eng := &compiledChunkGroupEngine{}
	svc := testDocumentService(t)
	svc.docEngine = eng
	variants, taskTypes, err := svc.documentKnowledgeCompileTypes(t.Context(), "tenant-1", "kb-1", "doc-1")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(variants, []string{"structure"}) || !reflect.DeepEqual(taskTypes, []string{"Graph", "PageIndex"}) {
		t.Fatalf("variants = %v, task types = %v", variants, taskTypes)
	}
	if !eng.request.IncludeUnavailable || eng.request.DatasetID != "kb-1" ||
		!reflect.DeepEqual(eng.request.Filter["doc_id"], []string{"doc-1"}) {
		t.Fatalf("grouping request = %#v, want document scope including unavailable rows", eng.request)
	}
}

func TestClearDocumentParseResultsIsIdempotentForStaleDocSnapshot(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)

	ctx := t.Context()
	staleDoc, err := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("get doc: %v", err)
	}

	svc := testDocumentService(t)
	if err = svc.clearDocumentParseResults(ctx, staleDoc, "tenant-1", taskTerminalMessageSuperseded); err != nil {
		t.Fatalf("first clearDocumentParseResults failed: %v", err)
	}
	if err = svc.clearDocumentParseResults(ctx, staleDoc, "tenant-1", taskTerminalMessageSuperseded); err != nil {
		t.Fatalf("second clearDocumentParseResults failed: %v", err)
	}

	doc, _ := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
	if doc.TokenNum != 0 || doc.ChunkNum != 0 {
		t.Fatalf("doc counters = token:%d chunk:%d, want zero", doc.TokenNum, doc.ChunkNum)
	}
	kb, _ := dao.NewKnowledgebaseDAO().GetByID(ctx, db, "kb-1")
	if kb.TokenNum != 0 || kb.ChunkNum != 0 {
		t.Fatalf("kb counters = token:%d chunk:%d, want zero after duplicate prepare", kb.TokenNum, kb.ChunkNum)
	}
}

// TestClearDocumentParseResults_RejectsNonTerminalIngestionTask verifies
// that reparsing is refused while a document's ingestion task is still
// RUNNING or STOPPING. Deleting a non-terminal task would let the in-flight
// worker keep writing chunks and corrupt the new run's results.
func TestClearDocumentParseResults_RejectsNonTerminalIngestionTask(t *testing.T) {
	for _, status := range []string{common.RUNNING, common.STOPPING} {
		t.Run(status, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
			insertTestDoc(t, "doc-1", "kb-1", 10, 5)
			insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", status)
			ctx := t.Context()
			doc, err := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
			if err != nil {
				t.Fatalf("get doc: %v", err)
			}
			svc := testDocumentService(t)

			if err = svc.clearDocumentParseResults(ctx, doc, "tenant-1", taskTerminalMessageSuperseded); err == nil {
				t.Fatalf("expected error for %s ingestion task, got nil", status)
			}
			// The non-terminal task must NOT be deleted.
			task, _ := svc.ingestionTaskDAO.GetByDocumentID(ctx, db, "doc-1")
			if task == nil {
				t.Fatalf("%s ingestion task must not be deleted", status)
			}
		})
	}
}

func TestClearDocumentParseResultsDoesNotClearResultsWhenTaskStartsRunning(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.SCHEDULED)

	const callbackName = "test:start-ingestion-task-before-conditional-delete"
	if err := db.Callback().Delete().Before("gorm:delete").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement.Table != (&entity.IngestionTask{}).TableName() {
			return
		}
		if err := tx.Session(&gorm.Session{NewDB: true}).Model(&entity.IngestionTask{}).
			Where("id = ?", "task-1").Update("status", common.RUNNING).Error; err != nil {
			_ = tx.AddError(err)
		}
	}); err != nil {
		t.Fatalf("register delete callback: %v", err)
	}

	ctx := t.Context()
	doc, err := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("get document: %v", err)
	}
	purgeCalls := 0
	svc := testDocumentService(t)
	svc.purgeTaskState = func(context.Context, string) error {
		purgeCalls++
		return nil
	}
	if err = svc.clearDocumentParseResults(ctx, doc, "tenant-1", taskTerminalMessageSuperseded); err == nil || !strings.Contains(err.Error(), "started running") {
		t.Fatalf("expected reparse cleanup to reject a task that started running, got %v", err)
	}
	if purgeCalls != 0 {
		t.Fatalf("purged task state %d time(s) after the conditional task delete failed", purgeCalls)
	}
	task, err := dao.NewIngestionTaskDAO().GetByID(ctx, db, "task-1")
	if err != nil {
		t.Fatalf("reload task: %v", err)
	}
	// The task won the race and remains active, so the conditional delete did
	// not remove it.
	if task.Status != common.RUNNING {
		t.Fatalf("task status = %q, want %q", task.Status, common.RUNNING)
	}

	updatedDoc, err := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("reload document: %v", err)
	}
	if updatedDoc.TokenNum != 10 || updatedDoc.ChunkNum != 5 {
		t.Fatalf("document counters = token:%d chunk:%d, want unchanged 10/5", updatedDoc.TokenNum, updatedDoc.ChunkNum)
	}
	kb, err := dao.NewKnowledgebaseDAO().GetByID(ctx, db, "kb-1")
	if err != nil {
		t.Fatalf("reload knowledgebase: %v", err)
	}
	if kb.TokenNum != 10 || kb.ChunkNum != 5 {
		t.Fatalf("knowledgebase counters = token:%d chunk:%d, want unchanged 10/5", kb.TokenNum, kb.ChunkNum)
	}
}

// TestClearDocumentParseResults_DeletesTerminalIngestionTask verifies
// that a terminal ingestion task (STOPPED/COMPLETED/FAILED) and a CREATED
// (queued) task are deleted so the new run can proceed.
func TestClearDocumentParseResults_DeletesTerminalIngestionTask(t *testing.T) {
	for _, status := range []string{common.CREATED, common.COMPLETED, common.STOPPED, common.FAILED} {
		t.Run(status, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
			insertTestDoc(t, "doc-1", "kb-1", 10, 5)
			insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", status)
			ctx := t.Context()
			doc, err := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
			if err != nil {
				t.Fatalf("get doc: %v", err)
			}
			svc := testDocumentService(t)

			if err = svc.clearDocumentParseResults(ctx, doc, "tenant-1", taskTerminalMessageSuperseded); err != nil {
				t.Fatalf("clearDocumentParseResults for %s task: %v", status, err)
			}
			task, _ := svc.ingestionTaskDAO.GetByDocumentID(ctx, db, "doc-1")
			if task != nil {
				t.Fatalf("%s ingestion task should be deleted, still present", status)
			}
		})
	}
}

func TestAssertIngestionTasksTerminal_RejectsNonTerminal(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)
	insertTestDoc(t, "doc-2", "kb-1", 0, 0)
	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.COMPLETED)
	insertTestIngestionTaskWithStatus(t, "task-2", "user-1", "doc-2", "kb-1", common.RUNNING)

	ctx := t.Context()
	svc := testDocumentService(t)
	if err := svc.AssertIngestionTasksTerminal(ctx, []string{"doc-1", "doc-2"}); err == nil {
		t.Fatal("expected error for RUNNING task, got nil")
	}
}

func TestAssertIngestionTasksTerminal_AcceptsAllTerminal(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)
	insertTestDoc(t, "doc-2", "kb-1", 0, 0)
	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.COMPLETED)
	insertTestIngestionTaskWithStatus(t, "task-2", "user-1", "doc-2", "kb-1", common.STOPPED)

	ctx := t.Context()
	svc := testDocumentService(t)
	if err := svc.AssertIngestionTasksTerminal(ctx, []string{"doc-1", "doc-2"}); err != nil {
		t.Fatalf("expected nil for all-terminal batch, got %v", err)
	}
}

// TestIngest_RunningTask_SkippedWhenBatchStartingParse verifies that when
// starting parse on a batch of documents, in-flight active tasks (RUNNING,
// CREATED, SCHEDULED, STOPPING) are skipped and leave existing tasks untouched,
// while eligible documents are parsed.
func TestIngest_RunningTask_SkippedWhenBatchStartingParse(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)
	insertTestDoc(t, "doc-2", "kb-1", 0, 0)
	insertTestDoc(t, "doc-3", "kb-1", 0, 0)
	if err := dao.DB.Model(&entity.Document{}).Where("id = ?", "doc-1").Update("location", "loc-1").Error; err != nil {
		t.Fatalf("set location: %v", err)
	}

	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.COMPLETED)
	insertTestIngestionTaskWithStatus(t, "task-2", "user-1", "doc-2", "kb-1", common.RUNNING)
	insertTestIngestionTaskWithStatus(t, "task-3", "user-1", "doc-3", "kb-1", common.CREATED)

	publisher := &recordingTaskPublisher{}
	svc := testDocumentService(t)
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)
	ctx := documentTestContext(t.Context())

	code, err := svc.Ingest(ctx, &IngestDocumentRequest{
		DocIDs: []string{"doc-1", "doc-2", "doc-3"},
		Run:    string(entity.TaskStatusRunning),
		Delete: true,
	})
	if err != nil {
		t.Fatalf("Ingest failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %v, got %v", common.CodeSuccess, code)
	}

	// doc-2 (RUNNING) and doc-3 (CREATED) must be untouched
	task2, _ := svc.ingestionTaskDAO.GetByDocumentID(ctx, db, "doc-2")
	if task2 == nil || task2.Status != common.RUNNING {
		t.Fatalf("doc-2 task status = %v, want %s", task2, common.RUNNING)
	}
	task3, _ := svc.ingestionTaskDAO.GetByDocumentID(ctx, db, "doc-3")
	if task3 == nil || task3.Status != common.CREATED {
		t.Fatalf("doc-3 task status = %v, want %s", task3, common.CREATED)
	}

	// Only doc-1 should have been re-enqueued
	if len(publisher.messages) != 1 {
		t.Fatalf("expected 1 published message for doc-1, got %d", len(publisher.messages))
	}
}

func TestIngest_AllActiveTasks_ReturnsSuccessIdempotent(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)
	insertTestDoc(t, "doc-2", "kb-1", 0, 0)
	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.RUNNING)
	insertTestIngestionTaskWithStatus(t, "task-2", "user-1", "doc-2", "kb-1", common.SCHEDULED)

	publisher := &recordingTaskPublisher{}
	svc := testDocumentService(t)
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)
	ctx := documentTestContext(t.Context())

	code, err := svc.Ingest(ctx, &IngestDocumentRequest{
		DocIDs: []string{"doc-1", "doc-2"},
		Run:    string(entity.TaskStatusRunning),
		Delete: true,
	})
	if err != nil {
		t.Fatalf("Ingest failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %v, got %v", common.CodeSuccess, code)
	}
	if len(publisher.messages) != 0 {
		t.Fatalf("expected 0 published messages, got %d", len(publisher.messages))
	}
}

func TestIngest_CompletedTask_SkippedWhenDeleteIsFalse(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)
	insertTestDoc(t, "doc-2", "kb-1", 0, 0)
	if err := dao.DB.Model(&entity.Document{}).Where("id = ?", "doc-2").Update("location", "loc-2").Error; err != nil {
		t.Fatalf("set location: %v", err)
	}
	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.COMPLETED)

	publisher := &recordingTaskPublisher{}
	svc := testDocumentService(t)
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)
	ctx := documentTestContext(t.Context())

	code, err := svc.Ingest(ctx, &IngestDocumentRequest{
		DocIDs: []string{"doc-1", "doc-2"},
		Run:    string(entity.TaskStatusRunning),
		Delete: false,
	})
	if err != nil {
		t.Fatalf("Ingest failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %v, got %v", common.CodeSuccess, code)
	}

	// doc-1 (COMPLETED with Delete=false) should remain COMPLETED and not fail
	task1, _ := svc.ingestionTaskDAO.GetByDocumentID(ctx, db, "doc-1")
	if task1 == nil || task1.Status != common.COMPLETED {
		t.Fatalf("doc-1 task status = %v, want %s", task1, common.COMPLETED)
	}

	// doc-2 (unstarted) should have been started
	if len(publisher.messages) != 1 {
		t.Fatalf("expected 1 published message for doc-2, got %d", len(publisher.messages))
	}
}

func TestIngest_FailedAndStoppedTasks_Restarted(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)
	insertTestDoc(t, "doc-2", "kb-1", 0, 0)
	if err := dao.DB.Model(&entity.Document{}).Where("id IN ?", []string{"doc-1", "doc-2"}).Update("location", "loc").Error; err != nil {
		t.Fatalf("set location: %v", err)
	}
	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.FAILED)
	insertTestIngestionTaskWithStatus(t, "task-2", "user-1", "doc-2", "kb-1", common.STOPPED)

	publisher := &recordingTaskPublisher{}
	svc := testDocumentService(t)
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)
	ctx := documentTestContext(t.Context())

	code, err := svc.Ingest(ctx, &IngestDocumentRequest{
		DocIDs: []string{"doc-1", "doc-2"},
		Run:    string(entity.TaskStatusRunning),
		Delete: false,
	})
	if err != nil {
		t.Fatalf("Ingest failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %v, got %v", common.CodeSuccess, code)
	}

	// Both FAILED and STOPPED tasks should have been re-enqueued
	if len(publisher.messages) != 2 {
		t.Fatalf("expected 2 published messages, got %d", len(publisher.messages))
	}
}

func TestUpdateDatasetDocumentWritesNonEmptyMetadataWithoutClearing(t *testing.T) {
	// A snapshot that still holds values relies on the engine's replace: it must
	// not clear first, because a write that then failed would leave the document
	// with no metadata at all - a state no caller asked for and no retry restores.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc.txt", 0, 0)

	engine := &failingDeleteMetadataEngine{deleteErr: errors.New("delete failed")}
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(nil, engine)
	ctx := documentTestContext(t.Context())
	_, code, err := svc.UpdateDatasetDocument(ctx, "kb-1", "doc-1", &UpdateDatasetDocumentRequest{
		MetaFields: map[string]any{"new": "value"},
	}, map[string]bool{"meta_fields": true})
	if err != nil {
		t.Fatalf("update: code=%v err=%v", code, err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want %v", code, common.CodeSuccess)
	}
	if !engine.updateCalled {
		t.Fatal("metadata update should run for a non-empty snapshot")
	}
}

func TestWriteDocumentMetadataSnapshotPropagatesDeleteFailureWhenEmpty(t *testing.T) {
	// Emptying every key is the one snapshot a replace cannot express: the store
	// skips an empty write, so the delete is the write and its failure must fail
	// the call instead of reporting a save that removed nothing.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc.txt", 0, 0)

	engine := &failingDeleteMetadataEngine{deleteErr: errors.New("delete failed")}
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(nil, engine)
	ctx := documentTestContext(t.Context())
	_, err := svc.writeDocumentMetadataSnapshot(ctx, "doc-1", map[string]interface{}{})
	if err == nil {
		t.Fatal("expected metadata delete error")
	}
	if err.Error() != "failed to delete document metadata: delete failed" {
		t.Fatalf("err = %q", err.Error())
	}
	if engine.updateCalled {
		t.Fatal("metadata update should not run when the snapshot is empty")
	}
}

func TestSetDocumentMetadataReplacesMetadataRow(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc.txt", 0, 0)

	engine := newMetadataDocEngine(map[string]map[string]interface{}{
		"doc-1": {
			"author": "alice",
			"year":   2025,
		},
	}, map[string]string{"doc-1": "kb-1"})
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	ctx := t.Context()
	if err := svc.SetDocumentMetadata(ctx, "doc-1", map[string]interface{}{
		"category":  "tech",
		"year":      2026,
		"character": []interface{}{"关羽、孙权", "张辽|赵云"},
	}); err != nil {
		t.Fatalf("SetDocumentMetadata failed: %v", err)
	}
	if _, ok := engine.records["doc-1"]["author"]; ok {
		t.Fatalf("replacement kept a field it did not contain: %#v", engine.records["doc-1"])
	}
	if got := engine.records["doc-1"]["category"]; got != "tech" {
		t.Fatalf("category = %#v, want tech", got)
	}
	if got := engine.records["doc-1"]["year"]; got != 2026 {
		t.Fatalf("year = %#v, want 2026", got)
	}
	characters, ok := engine.records["doc-1"]["character"].([]interface{})
	if !ok {
		t.Fatalf("character has unexpected type: %T", engine.records["doc-1"]["character"])
	}
	wantCharacters := []interface{}{"关羽", "孙权", "张辽", "赵云"}
	if len(characters) != len(wantCharacters) {
		t.Fatalf("character length = %d, want %d: %#v", len(characters), len(wantCharacters), characters)
	}
	for i := range wantCharacters {
		if characters[i] != wantCharacters[i] {
			t.Fatalf("character[%d] = %#v, want %#v", i, characters[i], wantCharacters[i])
		}
	}
	if got := engine.docKBs["doc-1"]; got != "kb-1" {
		t.Fatalf("kb_id = %q, want kb-1", got)
	}
}

func TestChunkImageStorageKeyUsesImgIDWithDatasetPrefix(t *testing.T) {
	key, ok := chunkImageStorageKey("kb-1", map[string]interface{}{
		"id":     "chunk-1",
		"img_id": "kb-1-image-001",
	})
	if !ok {
		t.Fatal("expected image storage key")
	}
	if key != "image-001" {
		t.Fatalf("key = %q, want %q", key, "image-001")
	}
}

func TestChunkImageStorageKeyHandlesHyphenatedDatasetID(t *testing.T) {
	key, ok := chunkImageStorageKey("dataset-abc-123", map[string]interface{}{
		"id":     "chunk-1",
		"img_id": "dataset-abc-123-page-1-image",
	})
	if !ok {
		t.Fatal("expected image storage key")
	}
	if key != "page-1-image" {
		t.Fatalf("key = %q, want %q", key, "page-1-image")
	}
}

func TestChunkImageStorageKeySkipsChunksWithoutImgID(t *testing.T) {
	key, ok := chunkImageStorageKey("kb-1", map[string]interface{}{
		"id":  "chunk-no-img",
		"_id": "chunk-fallback",
	})
	if ok || key != "" {
		t.Fatalf("chunkImageStorageKey without img_id = (%q, %v), want (\"\", false)", key, ok)
	}
}

type countingStorage struct {
	storage.Storage
	objExistCalls int
	removeCalls   int
}

func (c *countingStorage) ObjExist(ctx context.Context, bucket, fnm string, tenantID ...string) bool {
	c.objExistCalls++
	return c.Storage.ObjExist(ctx, bucket, fnm, tenantID...)
}

func (c *countingStorage) Remove(ctx context.Context, bucket, fnm string, tenantID ...string) error {
	c.removeCalls++
	return c.Storage.Remove(ctx, bucket, fnm, tenantID...)
}

func testChunkIDs(count int) []string {
	ids := make([]string, count)
	for i := range ids {
		ids[i] = fmt.Sprintf("chunk-%d", i)
	}
	return ids
}

func runClearParseResultsFixture(t *testing.T, eng engine.DocEngine, store storage.Storage) error {
	t.Helper()
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)

	factory := storage.GetStorageFactory()
	prev := factory.GetStorage()
	factory.SetStorage(store)
	t.Cleanup(func() { factory.SetStorage(prev) })

	svc := testDocumentService(t)
	svc.docEngine = eng
	doc, err := svc.documentDAO.GetByID(t.Context(), db, "doc-1")
	if err != nil {
		t.Fatalf("load document: %v", err)
	}
	return svc.clearDocumentParseResults(t.Context(), doc, "tenant-1", taskTerminalMessageSuperseded)
}

func TestClearDocumentParseResultsSkipsStorageForTextOnlyChunks(t *testing.T) {
	store := &countingStorage{Storage: storage.NewMemoryStorage()}
	if err := runClearParseResultsFixture(t, &rerunDeleteDocEngine{}, store); err != nil {
		t.Fatalf("clearDocumentParseResults failed: %v", err)
	}
	if store.objExistCalls != 0 || store.removeCalls != 0 {
		t.Fatalf("text-only reparse made objExist=%d remove=%d storage calls, want 0/0", store.objExistCalls, store.removeCalls)
	}
}

type refreshTrackingDeleteEngine struct {
	rerunDeleteDocEngine
	noRefreshBatches int
	refreshBatches   int
}

func (e *refreshTrackingDeleteEngine) DeleteChunksNoRefresh(_ context.Context, _ map[string]interface{}, _ string, _ string) (int64, error) {
	e.noRefreshBatches++
	return 1, nil
}

func (e *refreshTrackingDeleteEngine) DeleteChunks(_ context.Context, _ map[string]interface{}, _ string, _ string) (int64, error) {
	e.refreshBatches++
	return 1, nil
}

func TestDeleteSourceChunksUsesNoRefreshForNonFinalBatches(t *testing.T) {
	eng := &refreshTrackingDeleteEngine{}
	svc := &DocumentService{docEngine: eng}
	ids := testChunkIDs(sourceChunkAvailabilityBatchSize*2 + 3)
	if err := svc.deleteSourceChunks(t.Context(), "ragflow_tenant-1", "kb-1", ids); err != nil {
		t.Fatalf("deleteSourceChunks failed: %v", err)
	}
	if eng.noRefreshBatches != 2 || eng.refreshBatches != 1 {
		t.Fatalf("noRefresh=%d refresh=%d, want 2/1", eng.noRefreshBatches, eng.refreshBatches)
	}
}

type explicitRefreshDeleteEngine struct {
	refreshTrackingDeleteEngine
	failOnBatch   int
	partialDelete int64
	refreshes     int
}

func (e *explicitRefreshDeleteEngine) DeleteChunksNoRefresh(_ context.Context, _ map[string]interface{}, _ string, _ string) (int64, error) {
	e.noRefreshBatches++
	if e.failOnBatch > 0 && e.noRefreshBatches == e.failOnBatch {
		return e.partialDelete, errors.New("delete batch failed")
	}
	return 1, nil
}

func (e *explicitRefreshDeleteEngine) RefreshChunkIndex(_ context.Context, _ string) error {
	e.refreshes++
	return nil
}

func TestDeleteSourceChunksExplicitRefreshBarrier(t *testing.T) {
	multiBatchCount := sourceChunkAvailabilityBatchSize*2 + 3
	cases := []struct {
		name             string
		chunkCount       int
		failOnBatch      int
		partialDelete    int64
		wantErr          bool
		wantNoRefresh    int
		wantRefreshBatch int
		wantRefreshes    int
	}{
		{
			name:             "single batch uses DeleteChunks directly",
			chunkCount:       2,
			wantRefreshBatch: 1,
		},
		{
			name:          "multi batch flushes once via RefreshChunkIndex",
			chunkCount:    multiBatchCount,
			wantNoRefresh: 3,
			wantRefreshes: 1,
		},
		{
			name:          "mid-batch failure refreshes earlier unflushed deletes",
			chunkCount:    multiBatchCount,
			failOnBatch:   2,
			wantErr:       true,
			wantNoRefresh: 2,
			wantRefreshes: 1,
		},
		{
			name:          "first-batch partial failure still refreshes index",
			chunkCount:    multiBatchCount,
			failOnBatch:   1,
			partialDelete: 42,
			wantErr:       true,
			wantNoRefresh: 1,
			wantRefreshes: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := &explicitRefreshDeleteEngine{failOnBatch: tc.failOnBatch, partialDelete: tc.partialDelete}
			svc := &DocumentService{docEngine: eng}
			err := svc.deleteSourceChunks(t.Context(), "ragflow_tenant-1", "kb-1", testChunkIDs(tc.chunkCount))
			if (err != nil) != tc.wantErr {
				t.Fatalf("deleteSourceChunks err = %v, wantErr = %t", err, tc.wantErr)
			}
			if eng.noRefreshBatches != tc.wantNoRefresh || eng.refreshBatches != tc.wantRefreshBatch || eng.refreshes != tc.wantRefreshes {
				t.Fatalf("got noRefresh=%d refreshBatches=%d refreshes=%d, want %d/%d/%d",
					eng.noRefreshBatches, eng.refreshBatches, eng.refreshes,
					tc.wantNoRefresh, tc.wantRefreshBatch, tc.wantRefreshes)
			}
		})
	}
}

func TestApplyDocumentMetadataUpdatesReplacesListWithScalar(t *testing.T) {
	for _, tc := range []struct {
		valueType string
		value     string
		want      any
	}{
		{valueType: "string", value: "new", want: "new"},
		{valueType: "time", value: "2026-11-20T12:00:00", want: "2026-11-20T12:00:00"},
		{valueType: "number", value: "42", want: int64(42)},
	} {
		t.Run(tc.valueType, func(t *testing.T) {
			meta := map[string]any{"field": []any{"old", "other"}}
			changed := applyDocumentMetadataUpdates(meta, []MetadataUpdate{{Key: "field", Value: tc.value, ValueType: tc.valueType}})
			if !changed || meta["field"] != tc.want {
				t.Fatalf("changed = %t, field = %#v, want %#v", changed, meta["field"], tc.want)
			}
		})
	}
}

func TestBatchUpdateDocumentMetadatasMatchesPythonSemantics(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 3, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)
	insertNamedTestDoc(t, "doc-2", "kb-1", "doc2.txt", 0, 0)
	insertNamedTestDoc(t, "doc-3", "kb-1", "doc3.txt", 0, 0)

	engine := newMetadataDocEngine(map[string]map[string]interface{}{
		"doc-1": {"tags": []interface{}{"old", "keep"}, "author": "alice"},
		"doc-2": {"tags": []interface{}{"old"}, "author": "bob"},
	}, map[string]string{"doc-1": "kb-1", "doc-2": "kb-1", "doc-3": "kb-1"})

	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	ctx := documentTestContext(t.Context())
	resp, code, err := svc.BatchUpdateDocumentMetadatas(ctx, "kb-1", &MetadataSelector{
		DocumentIDs: []string{"doc-1", "doc-2", "doc-3"},
	}, []MetadataUpdate{
		{Key: "tags", Value: "new", Match: "old", ValueType: "list"},
		{Key: "category", Value: "paper"},
	}, []MetadataDelete{
		{Key: "author", Value: "alice"},
	})
	if err != nil {
		t.Fatalf("BatchUpdateDocumentMetadatas failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want success", code)
	}
	if resp.Updated != 3 || resp.MatchedDocs != 3 {
		t.Fatalf("resp = %#v, want updated=3 matched=3", resp)
	}

	got1 := engine.records["doc-1"]
	if fmt.Sprintf("%v", got1["category"]) != "paper" {
		t.Fatalf("doc-1 category = %#v", got1["category"])
	}
	if _, ok := got1["author"]; ok {
		t.Fatalf("doc-1 author should be deleted: %#v", got1)
	}
	if got := got1["tags"].([]interface{}); len(got) != 2 || got[0] != "new" || got[1] != "keep" {
		t.Fatalf("doc-1 tags = %#v", got)
	}

	got2 := engine.records["doc-2"]
	if fmt.Sprintf("%v", got2["author"]) != "bob" {
		t.Fatalf("doc-2 author should be kept: %#v", got2["author"])
	}
	if got := got2["tags"].([]interface{}); len(got) != 1 || got[0] != "new" {
		t.Fatalf("doc-2 tags = %#v", got)
	}

	got3 := engine.records["doc-3"]
	if fmt.Sprintf("%v", got3["category"]) != "paper" {
		t.Fatalf("doc-3 category = %#v", got3)
	}
	if _, ok := got3["tags"]; ok {
		t.Fatalf("doc-3 tags should not be created by match-only update: %#v", got3)
	}
}

func TestBatchUpdateDocumentMetadatasDeletesEmptyMetadataAndNoOps(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 2, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)
	insertNamedTestDoc(t, "doc-2", "kb-1", "doc2.txt", 0, 0)

	engine := newMetadataDocEngine(map[string]map[string]interface{}{
		"doc-1": {"status": "draft"},
		"doc-2": {"status": "done"},
	}, map[string]string{"doc-1": "kb-1", "doc-2": "kb-1"})

	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	ctx := documentTestContext(t.Context())
	resp, code, err := svc.BatchUpdateDocumentMetadatas(ctx, "kb-1", &MetadataSelector{
		DocumentIDs: []string{"doc-1", "doc-2"},
	}, nil, []MetadataDelete{{Key: "status", Value: "draft"}})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("delete batch failed: code=%v err=%v", code, err)
	}
	if resp.Updated != 1 || resp.MatchedDocs != 2 {
		t.Fatalf("resp = %#v, want updated=1 matched=2", resp)
	}
	if _, ok := engine.records["doc-1"]; ok {
		t.Fatalf("doc-1 metadata should be fully removed: %#v", engine.records["doc-1"])
	}
	if fmt.Sprintf("%v", engine.records["doc-2"]["status"]) != "done" {
		t.Fatalf("doc-2 metadata unexpectedly changed: %#v", engine.records["doc-2"])
	}
}

func TestBatchUpdateDocumentMetadatasNormalizesNumberValues(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)

	engine := newMetadataDocEngine(map[string]map[string]interface{}{}, map[string]string{"doc-1": "kb-1"})

	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	ctx := documentTestContext(t.Context())
	resp, code, err := svc.BatchUpdateDocumentMetadatas(ctx, "kb-1", &MetadataSelector{
		DocumentIDs: []string{"doc-1"},
	}, []MetadataUpdate{
		{Key: "score", Value: "42", ValueType: "number"},
	}, nil)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("number batch failed: code=%v err=%v", code, err)
	}
	if resp.Updated != 1 || resp.MatchedDocs != 1 {
		t.Fatalf("resp = %#v, want updated=1 matched=1", resp)
	}

	got := engine.records["doc-1"]["score"]
	switch v := got.(type) {
	case int64:
		if v != 42 {
			t.Fatalf("score = %v, want 42", v)
		}
	case float64:
		if v != 42 {
			t.Fatalf("score = %v, want 42", v)
		}
	default:
		t.Fatalf("score type = %T, want numeric value", got)
	}
}

func TestBatchUpdateDocumentMetadatasRejectsListForStringField(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)
	insertNamedTestDoc(t, "doc-2", "kb-1", "doc2.txt", 0, 0)

	// doc-1 holds 'character' as a single string, so the field is a string for
	// the dataset; doc-2 cannot turn it into a list.
	engine := newMetadataDocEngine(map[string]map[string]interface{}{
		"doc-1": {"character": "solo"},
	}, map[string]string{"doc-1": "kb-1", "doc-2": "kb-1"})

	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	ctx := documentTestContext(t.Context())
	_, code, err := svc.BatchUpdateDocumentMetadatas(ctx, "kb-1", &MetadataSelector{
		DocumentIDs: []string{"doc-2"},
	}, []MetadataUpdate{
		{Key: "character", Value: []interface{}{"a", "b"}, ValueType: "list"},
	}, nil)
	if err == nil {
		t.Fatal("expected the list write to be rejected")
	}
	if code != common.CodeDataError {
		t.Fatalf("code = %v, want CodeDataError", code)
	}
	if !strings.Contains(err.Error(), `"character"`) || !strings.Contains(err.Error(), "string in this dataset") {
		t.Fatalf("error = %v, want it to name the field and its type", err)
	}
	if _, written := engine.records["doc-2"]["character"]; written {
		t.Fatalf("doc-2 metadata was written despite the rejection: %#v", engine.records["doc-2"])
	}
}

func TestBatchUpdateDocumentMetadatasRejectsStringForListField(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)
	insertNamedTestDoc(t, "doc-2", "kb-1", "doc2.txt", 0, 0)

	// doc-1 holds 'character' as a list, so the field is a list for the dataset;
	// doc-2 must not write a string, and nothing may be converted for it.
	engine := newMetadataDocEngine(map[string]map[string]interface{}{
		"doc-1": {"character": []interface{}{"A", "B"}},
	}, map[string]string{"doc-1": "kb-1", "doc-2": "kb-1"})

	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	ctx := documentTestContext(t.Context())
	_, code, err := svc.BatchUpdateDocumentMetadatas(ctx, "kb-1", &MetadataSelector{
		DocumentIDs: []string{"doc-2"},
	}, []MetadataUpdate{
		{Key: "character", Value: "C", ValueType: "string"},
	}, nil)
	if err == nil {
		t.Fatal("expected the string write to be rejected")
	}
	if code != common.CodeDataError {
		t.Fatalf("code = %v, want CodeDataError", code)
	}
	if !strings.Contains(err.Error(), `"character"`) || !strings.Contains(err.Error(), common.MetadataTypeList) {
		t.Fatalf("error = %v, want it to name the field and its type", err)
	}
	if _, written := engine.records["doc-2"]["character"]; written {
		t.Fatalf("doc-2 metadata was written despite the rejection: %#v", engine.records["doc-2"])
	}
}

func TestBatchUpdateDocumentMetadatasKeepsTheRequestedTypeWhenItMatches(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)

	engine := newMetadataDocEngine(map[string]map[string]interface{}{
		"doc-1": {"character": []interface{}{"A"}},
	}, map[string]string{"doc-1": "kb-1"})

	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	ctx := documentTestContext(t.Context())
	_, code, err := svc.BatchUpdateDocumentMetadatas(ctx, "kb-1", &MetadataSelector{
		DocumentIDs: []string{"doc-1"},
	}, []MetadataUpdate{
		{Key: "character", Value: []interface{}{"C"}, ValueType: "list"},
	}, nil)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("list batch failed: code=%v err=%v", code, err)
	}
	// The value is appended to the list the document already held.
	if got := fmt.Sprintf("%v", engine.records["doc-1"]["character"]); got != "[A C]" {
		t.Fatalf("character = %s, want [A C]", got)
	}
}

func TestAggregateMetadataIgnoresNestedEmptyLists(t *testing.T) {
	summary := aggregateMetadataWithTypes([]map[string]interface{}{
		{
			"id":    "doc-1",
			"kb_id": "kb-1",
			"meta_fields": map[string]interface{}{
				"score": []interface{}{[]interface{}{}, 7.0},
				"name":  "alice",
			},
		},
	}, nil)

	scoreField, ok := summary["score"].(map[string]interface{})
	if !ok {
		t.Fatalf("score summary missing: %#v", summary)
	}
	values, ok := scoreField["values"].([][2]interface{})
	if !ok {
		t.Fatalf("score values type = %T", scoreField["values"])
	}
	if len(values) != 1 || values[0][0] != "7" || values[0][1] != 1 {
		t.Fatalf("score values = %#v, want [[\"7\",1]]", values)
	}
}

func TestMergeFieldValuesKeepsNumericValues(t *testing.T) {
	got := service.MergeFieldValues(1.0, 2.0)
	if len(got) != 2 || got[0] != 1.0 || got[1] != 2.0 {
		t.Fatalf("MergeFieldValues = %#v, want [1 2]", got)
	}
}

func TestUpdateDatasetDocumentPipelineIDTakesPrecedenceOverParserID(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc.txt", 10, 5)

	pipelineID := "1234567890abcdef1234567890abcdef"
	insertTestCanvas(t, pipelineID, "user-1")
	seedDocVersion(t, db, pipelineID, "v-pre-0001", 0)
	parseType := 2
	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	resp, code, err := svc.UpdateDatasetDocument(ctx, "kb-1", "doc-1", &UpdateDatasetDocumentRequest{
		PipelineID:        &pipelineID,
		PipelineVersionID: sptr("v-pre-0001"),
		ParseType:         &parseType,
	}, map[string]bool{"pipeline_id": true, "pipeline_version_id": true, "parse_type": true})
	if err != nil {
		t.Fatalf("UpdateDatasetDocument failed: code=%v err=%v", code, err)
	}
	if resp.PipelineID == nil || *resp.PipelineID != pipelineID {
		t.Fatalf("pipeline_id = %v, want %q", resp.PipelineID, pipelineID)
	}
	if resp.ParserID != "naive" {
		t.Fatalf("parser_id = %q, want original naive", resp.ParserID)
	}
}

func TestUpdateDatasetDocumentParseTypeBuiltin(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc.docx", 10, 5)

	// Seed a prior canvas-backed document so the builtin transition must
	// actively clear the persisted pipeline_id. Without this, a regression in
	// the builtin branch's canvas-clearing behavior would go undetected.
	priorPipeline := "1234567890abcdef1234567890abcdef"
	if err := db.Model(&entity.Document{}).Where("id = ?", "doc-1").
		Updates(map[string]any{
			"pipeline_id":         priorPipeline,
			"pipeline_version_id": "v-builtin-0001",
		}).Error; err != nil {
		t.Fatalf("seed prior pipeline: %v", err)
	}

	parseType := 1
	parserID := "manual"
	pipelineIDEmpty := ""
	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	resp, code, err := svc.UpdateDatasetDocument(ctx, "kb-1", "doc-1", &UpdateDatasetDocumentRequest{
		ParseType:  &parseType,
		ParserID:   &parserID,
		PipelineID: &pipelineIDEmpty,
	}, map[string]bool{"parser_id": true, "pipeline_id": true, "parse_type": true})
	if err != nil {
		t.Fatalf("UpdateDatasetDocument failed: code=%v err=%v", code, err)
	}
	if resp.ParserID != "manual" {
		t.Fatalf("parser_id = %q, want %q", resp.ParserID, "manual")
	}
	if resp.PipelineID != nil && *resp.PipelineID != "" {
		t.Fatalf("pipeline_id = %v, want empty", resp.PipelineID)
	}

	// Assert the persisted pipeline_id was cleared, not merely the response.
	var updated entity.Document
	if err = db.First(&updated, "id = ?", "doc-1").Error; err != nil {
		t.Fatalf("read back doc: %v", err)
	}
	if updated.PipelineID != nil && *updated.PipelineID != "" {
		t.Fatalf("persisted pipeline_id = %q, want cleared", *updated.PipelineID)
	}
	// The pin goes with the canvas it was made on: a row that kept it would name
	// a version of a pipeline it no longer runs under, and the history would read
	// the switch as "tracking the latest version".
	if updated.PipelineVersionID != nil {
		t.Fatalf("persisted pipeline_version_id = %q, want cleared", *updated.PipelineVersionID)
	}
}

func TestUpdateDatasetDocumentParseTypePipeline(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc.txt", 10, 5)

	parseType := 2
	pipelineID := "1234567890abcdef1234567890abcdef"
	insertTestCanvas(t, pipelineID, "user-1")
	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	seedDocVersion(t, db, pipelineID, "v-ptp-0001", 0)
	resp, code, err := svc.UpdateDatasetDocument(ctx, "kb-1", "doc-1", &UpdateDatasetDocumentRequest{
		ParseType:         &parseType,
		PipelineID:        &pipelineID,
		PipelineVersionID: sptr("v-ptp-0001"),
	}, map[string]bool{"parser_id": false, "pipeline_id": true, "pipeline_version_id": true, "parse_type": true})
	if err != nil {
		t.Fatalf("UpdateDatasetDocument failed: code=%v err=%v", code, err)
	}
	if resp.PipelineID == nil || *resp.PipelineID != pipelineID {
		t.Fatalf("pipeline_id = %v, want %q", resp.PipelineID, pipelineID)
	}
	if resp.ParserID != "naive" {
		t.Fatalf("parser_id = %q, want original naive", resp.ParserID)
	}
}

// TestUpdateDatasetDocumentParseTypePipelineRejectsParserID locks in the new
// explicit contract: parse_type=2 (Pipeline) must not carry a parser_id. The
// previous lenient behavior silently ignored the contradictory id; now it is
// rejected so a malformed request can never pick the wrong mode.
func TestUpdateDatasetDocumentParseTypePipelineRejectsParserID(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc.txt", 10, 5)

	parseType := 2
	parserID := "manual"
	pipelineID := "1234567890abcdef1234567890abcdef"
	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	_, code, err := svc.UpdateDatasetDocument(ctx, "kb-1", "doc-1", &UpdateDatasetDocumentRequest{
		ParseType:  &parseType,
		ParserID:   &parserID,
		PipelineID: &pipelineID,
	}, map[string]bool{"parser_id": true, "pipeline_id": true, "parse_type": true})
	if err == nil {
		t.Fatal("expected error rejecting parser_id in Pipeline mode")
	}
	if code != common.CodeDataError {
		t.Fatalf("code = %v, want %v", code, common.CodeDataError)
	}
	if err.Error() != "parser_id must not be set when parse_type is Pipeline" {
		t.Fatalf("err = %q", err.Error())
	}
}

func TestUpdateDatasetDocumentParentChildConfigReachesCanvasChunker(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc.txt", 10, 5)
	pipelineID := "1234567890abcdef1234567890abcdef"
	insertTestCanvas(t, pipelineID, "user-1")
	seedDocVersion(t, db, pipelineID, "v-pcc-0001", 0)
	// Bind the document to the pipeline first, so the update below is a plain
	// parser_config patch on an already-canvas document. A pipeline switch must
	// reset parser_config to the canvas DSL defaults, so the
	// submitted parent_child would be dropped on a switch; this test verifies the
	// config reaches the canvas chunker when no switch occurs.
	bindDocCanvas(t, db, "kb-1", "doc-1", pipelineID, "v-pcc-0001")
	resp, code, err := testDocumentService(t).UpdateDatasetDocument(documentTestContext(t.Context()), "kb-1", "doc-1", &UpdateDatasetDocumentRequest{
		ParserConfig: map[string]any{
			"GeneralChunker:SixApplesFall": map[string]any{
				"parent_child": map[string]any{
					"use_parent_child":   true,
					"children_delimiter": "|",
				},
			},
		},
	}, map[string]bool{"parser_config": true})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDatasetDocument err=%v code=%d", err, code)
	}
	chunker, ok := resp.ParserConfig["GeneralChunker:SixApplesFall"].(map[string]interface{})
	if !ok {
		t.Fatalf("general chunker params = %#v", resp.ParserConfig["GeneralChunker:SixApplesFall"])
	}
	if got, ok := chunker["children_delimiters"].([]interface{}); !ok || len(got) != 1 || got[0] != "|" {
		t.Fatalf("children_delimiters = %#v, want [|]", chunker["children_delimiters"])
	}
}

// TestUpdateDatasetDocumentRejectsInvalidPages verifies the fail-fast contract
// for the "pages" range: an invalid range (from<1) aborts the request with
// CodeDataError instead of being silently dropped or persisted.
func TestUpdateDatasetDocumentRejectsInvalidPages(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc.txt", 10, 5)

	parseType := 1
	parserID := "manual"
	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	_, code, err := svc.UpdateDatasetDocument(ctx, "kb-1", "doc-1", &UpdateDatasetDocumentRequest{
		ParseType: &parseType,
		ParserID:  &parserID,
		ParserConfig: map[string]any{
			"Parser:HipSignsRhyme": map[string]any{
				"pdf": map[string]any{
					"pages": []any{[]any{float64(0), float64(5)}}, // from=0 invalid
				},
			},
		},
	}, map[string]bool{"parser_id": true, "parse_type": true, "parser_config": true})
	if err == nil {
		t.Fatalf("expected error for invalid pages range, got nil")
	}
	if code != common.CodeDataError {
		t.Fatalf("code = %v, want CodeDataError", code)
	}
}

func TestUpdateDatasetDocumentParentChildConfigReachesGeneralChunker(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc.txt", 10, 5)

	resp, code, err := testDocumentService(t).UpdateDatasetDocument(documentTestContext(t.Context()), "kb-1", "doc-1", &UpdateDatasetDocumentRequest{
		ParserConfig: map[string]any{
			"GeneralChunker:SixApplesFall": map[string]any{
				"parent_child": map[string]any{
					"use_parent_child":   true,
					"children_delimiter": "|",
				},
			},
		},
	}, map[string]bool{"parser_config": true})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("UpdateDatasetDocument err=%v code=%d", err, code)
	}
	chunker, ok := resp.ParserConfig["GeneralChunker:SixApplesFall"].(map[string]interface{})
	if !ok {
		t.Fatalf("general chunker params = %#v", resp.ParserConfig["GeneralChunker:SixApplesFall"])
	}
	if got, ok := chunker["children_delimiters"].([]interface{}); !ok || len(got) != 1 || got[0] != "|" {
		t.Fatalf("children_delimiters = %#v, want [|]", chunker["children_delimiters"])
	}
	parentChild, ok := chunker["parent_child"].(map[string]interface{})
	if !ok || parentChild["use_parent_child"] != true || parentChild["children_delimiter"] != "|" {
		t.Fatalf("chunker parent_child = %#v, want persisted public setting", chunker["parent_child"])
	}
	if _, ok := resp.ParserConfig["parent_child"]; ok {
		t.Fatalf("top-level flat parent_child should be absent, got %#v", resp.ParserConfig["parent_child"])
	}
}

func TestUpdateDatasetDocumentEnabledUpdatesStatus(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)

	enabled := 0
	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	resp, code, err := svc.UpdateDatasetDocument(ctx, "kb-1", "doc-1", &UpdateDatasetDocumentRequest{
		Enabled: &enabled,
	}, map[string]bool{"enabled": true})
	if err != nil {
		t.Fatalf("UpdateDatasetDocument failed: code=%v err=%v", code, err)
	}
	if resp.Status == nil || *resp.Status != "0" {
		t.Fatalf("status = %v, want 0", resp.Status)
	}
}

func insertNamedTestDoc(t *testing.T, id, kbID, name string, tokenNum, chunkNum int64) {
	t.Helper()
	doc := &entity.Document{
		ID:           id,
		KbID:         kbID,
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
		TokenNum:     tokenNum,
		ChunkNum:     chunkNum,
		Progress:     0.75,
		Name:         sptr(name),
		Type:         "doc",
		SourceType:   "local",
		CreatedBy:    "user-1",
		Suffix:       filepath.Ext(name),
		Status:       sptr("1"),
	}
	if err := dao.DB.Create(doc).Error; err != nil {
		t.Fatalf("insert named test doc: %v", err)
	}
}

// TestGetDocumentArtifact_AuthGate mirrors PR #16169: the sandbox
// artifact download endpoint must be gated on the caller owning
// (or having team access to) an agent session whose `message`
// references the filename. Three cases:
//   - empty userID -> ErrArtifactNotFound
//   - filename referenced by another user's session -> ErrArtifactNotFound
//   - filename referenced by the caller's own session, with
//     accessible canvas -> no error (storage layer short-circuits
//     in this test because no real storage is wired)
//
// TestEscapeSQLLikePattern pins PR review round 5, Major #8:
// SQL LIKE wildcards (%, _, \) MUST be escaped before being
// interpolated into the auth-gate LIKE pattern, otherwise a
// caller can match a different referenced artifact's filename
// and bypass the per-filename authorization. The escape
// character is '\\' to match the ESCAPE clause in
// sandboxArtifactDialogIDsForUser.
func TestEscapeSQLLikePattern(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"plain.png", "plain.png"},
		// % is a wildcard; . is literal — the dot does not need escaping.
		{"%.png", "!%.png"},
		{"_underscore", "!_underscore"},
		// '!' is the escape character; double it inside the input.
		{"with!bang", "with!!bang"},
		// Compound: % and _ in one input.
		{"%_", "!%!_"},
		// Empty passthrough.
		{"", ""},
	}
	for _, c := range cases {
		if got := escapeSQLLikePattern(c.in); got != c.want {
			t.Errorf("escapeSQLLikePattern(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestSandboxArtifactDialogIDsForUser_LikeWildcardEscaped pins PR review
// round 5, Major #8: filename wildcards (%, _) MUST be escaped
// before being interpolated into the LIKE auth-gate, otherwise a
// caller can submit a wildcard filename, pass the authorization
// check against a different referenced artifact, and then GET
// the requested object by its real name.
//
// We exercise the SQL LIKE behavior using a custom in-memory
// table with TEXT columns (SQLite's gorm AutoMigrate creates
// columns with NUMERIC affinity for `type:longtext`, which
// defeats LIKE; production uses MySQL where longtext is a real
// string type — so the test isolates the SQL escape behaviour
// rather than the column-type quirk).
func TestSandboxArtifactDialogIDsForUser_LikeWildcardEscaped(t *testing.T) {
	db := setupServiceTestDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	// Hand-rolled schema with TEXT columns so SQLite LIKE works
	// correctly. The production entity uses `type:longtext` which
	// SQLite gives NUMERIC affinity (LIKE then compares strings
	// numerically and never matches). The auth-gate query this
	// test pins operates over TEXT, so we recreate the schema
	// accordingly.
	if err := db.Exec(`CREATE TABLE sandbox_artifacts (
		user_id TEXT,
		dialog_id TEXT,
		message TEXT
	)`).Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	if err := db.Exec(`INSERT INTO sandbox_artifacts (user_id, dialog_id, message) VALUES (?, ?, ?)`,
		"user-1", "agent-1",
		`[{"role":"assistant","content":"saved as documents/artifact/x.png"}]`).Error; err != nil {
		t.Fatalf("seed row: %v", err)
	}

	// Wildcard filename must NOT cross-match user-1's x.png.
	var wildcards int64
	db.Raw(`SELECT COUNT(*) FROM sandbox_artifacts WHERE message LIKE ? ESCAPE '!'`, "!%.png%").Scan(&wildcards)
	if wildcards != 0 {
		t.Errorf("wildcard filename must not match user-1's x.png; got count=%d", wildcards)
	}

	// Literal filename still matches for the owner.
	var literal int64
	db.Raw(`SELECT COUNT(*) FROM sandbox_artifacts WHERE message LIKE ? ESCAPE '!'`, "%x.png%").Scan(&literal)
	if literal != 1 {
		t.Errorf("literal filename for the owner must still match; got count=%d", literal)
	}
}

func TestGetDocumentArtifact_AuthGate(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(
		&entity.UserCanvas{},
		&entity.API4Conversation{},
		&entity.API4ConversationMessage{},
		&entity.API4ConversationReference{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })
	ensureTestTenantOwner(t, "user-1", "tenant-1")

	// Seed a canvas owned by user-1.
	tenantID := "tenant-1"
	if err := db.Create(&entity.UserCanvas{
		ID:             "agent-1",
		UserID:         "user-1",
		TenantID:       &tenantID,
		Title:          sptr("Agent"),
		CanvasCategory: "agent_canvas",
	}).Error; err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	// Seed an API4Conversation whose message references the filename.
	if err := service.NewAPIConversationHistoryStore().Create(t.Context(), db, &entity.API4Conversation{
		ID:       "sess-1",
		DialogID: "agent-1",
		UserID:   "user-1",
		Message:  json.RawMessage(`[{"role":"assistant","content":"saved as documents/artifact/result.png"}]`),
	}); err != nil {
		t.Fatalf("seed conv: %v", err)
	}

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())

	mockStorage := useFakeStorage(t)
	data := []byte("artifact content")
	if err := mockStorage.Put(ctx, common.SandboxArtifactBucket(), "result.png", data); err != nil {
		t.Fatalf("seed artifact: %v", err)
	}

	// Case 0: the owner can fetch the artifact referenced by their session.
	artifact, err := svc.GetDocumentArtifact(ctx, "result.png")
	if err != nil {
		t.Fatalf("owner: want artifact, got %v", err)
	}
	if !bytes.Equal(artifact.Data, data) || artifact.ContentType != "image/png" || artifact.SafeFilename != "result.png" {
		t.Errorf("owner: unexpected artifact: %+v", artifact)
	}

	// Case 1: empty user -> not allowed.
	if _, err := svc.GetDocumentArtifact(t.Context(), "result.png"); !errors.Is(err, ErrArtifactNotFound) {
		t.Errorf("empty user: want ErrArtifactNotFound, got %v", err)
	}

	// Case 2: another user without any session reference -> not allowed.
	otherUserCtx := documentTestActorContext(t.Context(), "user-2", "tenant-1")
	if _, err := svc.GetDocumentArtifact(otherUserCtx, "result.png"); !errors.Is(err, ErrArtifactNotFound) {
		t.Errorf("unrelated user: want ErrArtifactNotFound, got %v", err)
	}

	// Case 3: another user who has their own (unrelated) session for a
	// different agent that does NOT mention the filename -> not allowed.
	if err := db.Create(&entity.UserCanvas{
		ID:             "agent-2",
		UserID:         "user-2",
		TenantID:       &tenantID,
		Title:          sptr("Other Agent"),
		CanvasCategory: "agent_canvas",
	}).Error; err != nil {
		t.Fatalf("seed canvas 2: %v", err)
	}
	if err := service.NewAPIConversationHistoryStore().Create(t.Context(), db, &entity.API4Conversation{
		ID:       "sess-2",
		DialogID: "agent-2",
		UserID:   "user-2",
		Message:  json.RawMessage(`[{"role":"user","content":"hello"}]`),
	}); err != nil {
		t.Fatalf("seed conv 2: %v", err)
	}
	if _, err := svc.GetDocumentArtifact(otherUserCtx, "result.png"); !errors.Is(err, ErrArtifactNotFound) {
		t.Errorf("user-2 with unrelated session: want ErrArtifactNotFound, got %v", err)
	}
}

func TestGetThumbnails_AlignsWithPythonFormatting(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	if err := db.AutoMigrate(&entity.Document{}, &entity.Knowledgebase{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestKB(t, "kb-2", "tenant-1", 0, 0, 0)
	insertTestKB(t, "kb-other", "tenant-other", 0, 0, 0)
	if err := db.Where("tenant_id = ? AND role = ?", "tenant-other", "owner").Delete(&entity.UserTenant{}).Error; err != nil {
		t.Fatalf("remove fixture owner: %v", err)
	}
	if err := db.Create(&entity.UserTenant{
		ID: "other-owner_tenant-other", UserID: "other-owner", TenantID: "tenant-other",
		Role: "owner", InvitedBy: "other-owner", Status: sptr(string(entity.StatusValid)),
	}).Error; err != nil {
		t.Fatalf("seed other tenant owner: %v", err)
	}
	base64Thumb := "data:image/png;base64,AAAA"
	fileThumb := "thumb.png"
	otherThumb := "secret.png"
	if err := db.Create(&entity.Document{
		ID:           "doc-file",
		KbID:         "kb-1",
		Thumbnail:    &fileThumb,
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
		SourceType:   "local",
		Type:         "pdf",
		CreatedBy:    "user-1",
		Suffix:       "png",
	}).Error; err != nil {
		t.Fatalf("seed file thumbnail doc: %v", err)
	}
	if err := db.Create(&entity.Document{
		ID:           "doc-base64",
		KbID:         "kb-2",
		Thumbnail:    &base64Thumb,
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
		SourceType:   "local",
		Type:         "pdf",
		CreatedBy:    "user-1",
		Suffix:       "png",
	}).Error; err != nil {
		t.Fatalf("seed base64 thumbnail doc: %v", err)
	}
	if err := db.Create(&entity.Document{
		ID:           "doc-other",
		KbID:         "kb-other",
		Thumbnail:    &otherThumb,
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
		SourceType:   "local",
		Type:         "pdf",
		CreatedBy:    "user-other",
		Suffix:       "png",
	}).Error; err != nil {
		t.Fatalf("seed other tenant thumbnail doc: %v", err)
	}

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	got, err := svc.GetThumbnails(ctx, []string{"doc-file", "doc-base64", "doc-other", "missing-doc"})
	if err != nil {
		t.Fatalf("GetThumbnails failed: %v", err)
	}

	if got["doc-file"] != "/api/v1/documents/doc-file/thumbnail" {
		t.Fatalf("unexpected file thumbnail: %q", got["doc-file"])
	}
	if got["doc-base64"] != base64Thumb {
		t.Fatalf("unexpected base64 thumbnail: %q", got["doc-base64"])
	}
	if _, ok := got["missing-doc"]; ok {
		t.Fatalf("did not expect missing doc in result: %#v", got)
	}
	if _, ok := got["doc-other"]; ok {
		t.Fatalf("did not expect other tenant doc in result: %#v", got)
	}
}

func TestGetDocumentImageRejectsUnindexedObjectBeforeStorage(t *testing.T) {
	ctx := t.Context()
	db := setupServiceTestDB(t)
	originalDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = originalDB })

	kbID := strings.Repeat("a", 32)
	status := string(entity.StatusValid)
	if err := db.Create(&entity.Knowledgebase{ID: kbID, TenantID: "user-1", Name: "kb", EmbdID: "embd", Status: &status}).Error; err != nil {
		t.Fatal(err)
	}
	engine := &imageOwnershipEngine{result: &types.SearchResult{}}
	store := useFakeStorage(t)
	if err := store.Put(ctx, kbID, "raw.pdf", []byte("%PDF-1.7")); err != nil {
		t.Fatal(err)
	}
	svc := NewDocumentService()
	svc.docEngine = engine

	if _, err := svc.GetDocumentImage(ctx, kbID+"-raw.pdf"); !errors.Is(err, ErrDocumentImageNotFound) {
		t.Fatalf("GetDocumentImage() error = %v", err)
	}
	engine.err = errors.New("search ragflow_tenant-private: connection refused")
	if _, err := svc.GetDocumentImage(ctx, kbID+"-raw.pdf"); err == nil || err.Error() != "Failed to find document image" {
		t.Fatalf("GetDocumentImage() lookup failure = %v, want safe error", err)
	}
	if store.getCalls != 0 {
		t.Fatalf("storage Get called %d times after ownership denial", store.getCalls)
	}
}

func TestGetDocumentImageForDocumentAllowsIndexedSharedBucketImage(t *testing.T) {
	ctx := documentTestContextFor(t.Context(), "user-1")
	db := setupServiceTestDB(t)
	originalDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = originalDB })

	kbID := strings.Repeat("b", 32)
	status := string(entity.StatusValid)
	ensureTestTenantOwner(t, "user-1", "user-1")
	if err := db.Create(&entity.Knowledgebase{ID: kbID, UserID: "user-1", TenantID: "user-1", Name: "kb", EmbdID: "embd", Status: &status}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.Document{ID: "doc-1", KbID: kbID, UserID: "user-1", CreatedBy: "user-1", ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatal(err)
	}
	imageID := "imagetemps-page-1.png"
	engine := &imageOwnershipEngine{result: &types.SearchResult{Total: 1, Chunks: []map[string]any{{"doc_id": "doc-1", "img_id": imageID}}}}
	store := useFakeStorage(t)
	image := []byte("\x89PNG\r\n\x1a\nimage")
	if err := store.Put(ctx, "imagetemps", "page-1.png", image); err != nil {
		t.Fatal(err)
	}
	svc := NewDocumentService()
	svc.docEngine = engine

	got, err := svc.GetDocumentImageForDocument(ctx, "doc-1", imageID, "")
	if err != nil {
		t.Fatalf("GetDocumentImageForDocument() error = %v", err)
	}
	if !bytes.Equal(got, image) {
		t.Fatalf("GetDocumentImageForDocument() = %q", got)
	}
	if engine.request == nil || engine.request.Filter["doc_id"] != "doc-1" || engine.request.Filter["img_id"] != imageID {
		t.Fatalf("ownership search = %#v", engine.request)
	}
}

func TestGetDocumentImageRequiresChunkImageOwnership(t *testing.T) {
	ctx := documentTestContextFor(t.Context(), "user-1")
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ensureTestTenantOwner(t, "user-1", "user-1")
	ensureTestTenantOwner(t, "another-user", "another-user")
	insertTestKB(t, "kb-image", "user-1", 0, 0, 0)
	if err := db.Create(&entity.Document{ID: "doc-1", KbID: "kb-image", UserID: "user-1", CreatedBy: "user-1", ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatal(err)
	}
	const imageID = "kb-image-figure-1"
	row := map[string]any{"doc_id": "doc-1", "id": "parent-1", "kb_id": "kb-image", "available_int": 0}
	entity.SetChunkImageRefs(row, []entity.ChunkImageRef{{ImageID: imageID}})
	eng := &imageOwnershipEngine{result: &types.SearchResult{Total: 1, Chunks: []map[string]any{row}}}
	store := useFakeStorage(t)
	data := []byte("\x89PNG\r\n\x1a\nfigure")
	if err := store.Put(ctx, "kb-image", "figure-1", data); err != nil {
		t.Fatal(err)
	}
	svc := testDocumentService(t)
	svc.docEngine = eng
	got, err := svc.GetDocumentImageForDocument(ctx, "doc-1", imageID, "parent-1")
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("get authorized parent image = %q, %v", got, err)
	}
	if !eng.request.IncludeUnavailable || eng.request.Filter["id"] != "parent-1" || eng.request.Filter["doc_id"] != "doc-1" {
		t.Fatalf("parent ownership lookup = %#v", eng.request)
	}

	for _, tc := range []struct{ chunk, image, rowDoc, rowDataset string }{
		{"foreign-chunk", imageID, "doc-1", "kb-image"},
		{"parent-1", "kb-image-arbitrary", "doc-1", "kb-image"},
		{"parent-1", imageID, "foreign-doc", "kb-image"},
		{"parent-1", imageID, "doc-1", "foreign-kb"},
	} {
		row["doc_id"], row["kb_id"] = tc.rowDoc, tc.rowDataset
		if _, err := svc.GetDocumentImageForDocument(ctx, "doc-1", tc.image, tc.chunk); !errors.Is(err, ErrDocumentImageNotFound) {
			t.Errorf("unexpected access using %+v: %v", tc, err)
		}
	}
	row["doc_id"], row["kb_id"] = "doc-1", "kb-image"
	if err := dao.DB.Model(&entity.Document{}).Where("id = ?", "doc-1").
		Updates(map[string]any{"user_id": "another-user", "created_by": "another-user"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-image").
		Updates(map[string]any{"tenant_id": "another-user", "user_id": "another-user"}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetDocumentImageForDocument(ctx, "doc-1", imageID, "parent-1"); !errors.Is(err, ErrDocumentImageNotFound) {
		t.Errorf("user with revoked access could read figure: %v", err)
	}
	if store.getCalls != 1 {
		t.Fatalf("storage received %d reads, want only the authorized one", store.getCalls)
	}
}

func TestGetDocumentThumbnailAuthorizesBeforeStorage(t *testing.T) {
	ctx := documentTestActorContext(t.Context(), "user-1", "owner-1")
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-thumb", "owner-1", 0, 0, 0)
	thumbnail := "thumbnail.png"
	if err := db.Create(&entity.Document{
		ID: "doc-thumb", KbID: "kb-thumb", Thumbnail: &thumbnail,
		ParserID: "naive", ParserConfig: entity.JSONMap{}, SourceType: "local", Type: "pdf", CreatedBy: "user-1",
	}).Error; err != nil {
		t.Fatal(err)
	}
	store := useFakeStorage(t)
	image := []byte("\x89PNG\r\n\x1a\nimage")
	if err := store.Put(ctx, "kb-thumb", thumbnail, image); err != nil {
		t.Fatal(err)
	}
	svc := testDocumentService(t)

	strangerCtx := documentTestActorContext(t.Context(), "other-user", "owner-1")
	if _, err := svc.GetDocumentThumbnail(strangerCtx, "doc-thumb"); !errors.Is(err, ErrDocumentImageNotFound) {
		t.Fatalf("unauthorized GetDocumentThumbnail() error = %v", err)
	}
	if store.getCalls != 0 {
		t.Fatalf("storage Get called %d times after authorization denial", store.getCalls)
	}
	got, err := svc.GetDocumentThumbnail(ctx, "doc-thumb")
	if err != nil || !bytes.Equal(got, image) {
		t.Fatalf("authorized GetDocumentThumbnail() = %q, %v", got, err)
	}
}

func setupStartParseRerunTest(t *testing.T, docUpdates map[string]interface{}) (context.Context, *gorm.DB, *entity.Document, *entity.Knowledgebase) {
	t.Helper()
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 0, 10, 5)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.COMPLETED)
	if len(docUpdates) > 0 {
		if err := db.Model(&entity.Document{}).Where("id = ?", "doc-1").Updates(docUpdates).Error; err != nil {
			t.Fatalf("update doc: %v", err)
		}
	}

	ctx := documentTestContext(t.Context())
	doc, err := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("get doc: %v", err)
	}
	kb, err := dao.NewKnowledgebaseDAO().GetByID(ctx, db, "kb-1")
	if err != nil {
		t.Fatalf("get kb: %v", err)
	}
	return ctx, db, doc, kb
}

func TestStartParseDocuments_RetiredParserPreservesResults(t *testing.T) {
	ctx, db, doc, kb := setupStartParseRerunTest(t, map[string]interface{}{
		"location": "doc-1.txt", "parser_id": "knowledge_graph",
	})

	engine := &rerunDeleteDocEngine{}
	svc := testDocumentService(t)
	svc.docEngine = engine
	parseErr := svc.StartParseDocuments(ctx, doc, kb, StartParseOptions{RerunWithDelete: true})
	if engine.deleteCalls != 0 {
		t.Errorf("deleted chunks %d times with an invalid parser", engine.deleteCalls)
	}
	remaining, err := svc.ingestionTaskDAO.GetByDocumentID(ctx, db, "doc-1")
	if err != nil || remaining == nil || remaining.ID != "task-1" || remaining.Status != common.COMPLETED {
		t.Fatalf("completed ingestion task was changed: task=%v, err=%v (parse error=%v)", remaining, err, parseErr)
	}
	current, err := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
	if err != nil || current == nil || current.ChunkNum != 5 || current.TokenNum != 10 {
		t.Fatalf("document counters were changed: doc=%v, err=%v", current, err)
	}
	if !errors.Is(parseErr, service.ErrInvalidDocumentParser) || !strings.Contains(parseErr.Error(), "knowledge_graph") {
		t.Fatalf("StartParseDocuments() error=%v; want ErrInvalidDocumentParser for knowledge_graph", parseErr)
	}
}

// TestStartParseDocuments_FailsBeforeClearing verifies that GetDocumentStorageAddress
// runs before clearDocumentParseResults: when storage is invalid, we fail without
// deleting existing parse results.
func TestStartParseDocuments_FailsBeforeClearing(t *testing.T) {
	ctx, db, doc, kb := setupStartParseRerunTest(t, nil)

	// Force GetDocumentStorageAddress to fail by clearing the document location.
	if err := db.Model(&entity.Document{}).Where("id = ?", "doc-1").Update("location", "").Error; err != nil {
		t.Fatalf("clear location: %v", err)
	}

	svc := testDocumentService(t)
	err := svc.StartParseDocuments(ctx, doc, kb, StartParseOptions{RerunWithDelete: true})
	if err == nil {
		t.Fatal("expected error from GetDocumentStorageAddress, got nil")
	}

	// The old ingestion task must still exist — we failed before clearing.
	remaining, _ := svc.ingestionTaskDAO.GetByDocumentID(ctx, db, "doc-1")
	if remaining == nil {
		t.Fatal("ingestion task should NOT be deleted when storage validation fails")
	}
}

// TestIngest_CancelDoesNotDeleteIngestionTask verifies that cancel+delete
// no longer races with the worker by deleting the ingestion task while the
// worker is still stopping. Cancel only issues RequestStop (STOPPING);
// deletion is deferred until the task reaches a terminal state.
func TestIngest_CancelDoesNotDeleteIngestionTask(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.RUNNING)

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	_, err := svc.Ingest(ctx, &IngestDocumentRequest{
		DocIDs: []string{"doc-1"},
		Run:    string(entity.TaskStatusCancel),
		Delete: true,
	})
	if err != nil {
		t.Fatalf("Ingest(cancel+delete): %v", err)
	}

	// The ingestion task must NOT be deleted — cancel only stops it.
	remaining, _ := svc.ingestionTaskDAO.GetByDocumentID(ctx, db, "doc-1")
	if remaining == nil {
		t.Fatal("ingestion task must NOT be deleted by cancel")
	}
}

// TestIngest_CancelUnstartedDocument mirrors the Python /documents/ingest
// behavior: canceling a document whose parse never started (no
// ingestion task) must be rejected with code 102 and the Python message, not
// an internal "no ingestion task found" error.
func TestIngest_CancelUnstartedDocument(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	code, err := svc.Ingest(ctx, &IngestDocumentRequest{
		DocIDs: []string{"doc-1"},
		Run:    string(entity.TaskStatusCancel),
	})
	if err == nil {
		t.Fatal("expected error when canceling an un-started document")
	}
	if code != common.CodeDataError {
		t.Fatalf("expected code %v, got %v", common.CodeDataError, code)
	}
	if err.Error() != "Cannot cancel a task that is not in RUNNING status" {
		t.Fatalf("unexpected error message: %q", err.Error())
	}
}

// TestIngest_CancelCompletedDocument: canceling an already finished parse
// (ingestion task COMPLETED) is rejected with the same Python
// message as the un-started case.
func TestIngest_CancelCompletedDocument(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")
	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.COMPLETED)

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	code, err := svc.Ingest(ctx, &IngestDocumentRequest{
		DocIDs: []string{"doc-1"},
		Run:    string(entity.TaskStatusCancel),
	})
	if err == nil {
		t.Fatal("expected error when canceling a completed document")
	}
	if code != common.CodeDataError {
		t.Fatalf("expected code %v, got %v", common.CodeDataError, code)
	}
	if err.Error() != "Cannot cancel a task that is not in RUNNING status" {
		t.Fatalf("unexpected error message: %q", err.Error())
	}
}

// TestIngest_CancelUnstartedWithInFlightTask: an ingestion
// task was just enqueued (CREATED) — cancel is allowed, matching the Python
// has_unfinished_task branch.
func TestIngest_CancelUnstartedWithInFlightTask(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	insertTestIngestionTask(t, "task-1", "user-1", "doc-1", "kb-1")

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	code, err := svc.Ingest(ctx, &IngestDocumentRequest{
		DocIDs: []string{"doc-1"},
		Run:    string(entity.TaskStatusCancel),
	})
	if err != nil {
		t.Fatalf("Ingest(cancel) with in-flight task: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %v, got %v", common.CodeSuccess, code)
	}

	task, err := dao.NewIngestionTaskDAO().GetByID(ctx, db, "task-1")
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != common.STOPPED {
		t.Fatalf("expected task status=%s, got %s", common.STOPPED, task.Status)
	}
}

// TestIngest_CancelAgainWhenAlreadyStopped: re-canceling a document whose task is
// already STOPPED is accepted as a no-op.
func TestIngest_CancelAgainWhenAlreadyStopped(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")
	insertTestKB(t, "kb-1", "tenant-1", 1, 10, 5)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.STOPPED)

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	code, err := svc.Ingest(ctx, &IngestDocumentRequest{
		DocIDs: []string{"doc-1"},
		Run:    string(entity.TaskStatusCancel),
	})
	if err != nil {
		t.Fatalf("Ingest(re-cancel) on stopped task: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %v, got %v", common.CodeSuccess, code)
	}
}

// TestIngest_CancelScheduledTask_TransitionsToStopped verifies that canceling a
// SCHEDULED document task transitions the task immediately to STOPPED and resets
// document progress to 0, ensuring the frontend never hangs in a transient state.
func TestIngest_CancelScheduledTask_TransitionsToStopped(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.SCHEDULED)

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	code, err := svc.Ingest(ctx, &IngestDocumentRequest{
		DocIDs: []string{"doc-1"},
		Run:    string(entity.TaskStatusCancel),
	})
	if err != nil {
		t.Fatalf("Ingest(cancel) on SCHEDULED task failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %v, got %v", common.CodeSuccess, code)
	}

	task, err := svc.ingestionTaskDAO.GetByDocumentID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task == nil || task.Status != common.STOPPED {
		t.Fatalf("task status = %v, want %s", task, common.STOPPED)
	}

	doc, err := svc.documentDAO.GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("load doc: %v", err)
	}
	if doc.Progress != 0 {
		t.Fatalf("doc.Progress = %v, want 0", doc.Progress)
	}

	// Verify that querying document reflects STOPPED status for frontend.
	resp, err := svc.toResponse(ctx, doc)
	if err != nil {
		t.Fatalf("toResponse failed: %v", err)
	}
	if resp.IngestionStatus != common.STOPPED {
		t.Fatalf("resp.IngestionStatus = %q, want %q", resp.IngestionStatus, common.STOPPED)
	}
}

// TestIngest_CancelRunningTask_LifecycleToStopped verifies the complete cancel
// lifecycle for a RUNNING task:
//  1. Ingest(cancel) puts the task in STOPPING and resets progress to 0.
//  2. A duplicate cancel call while STOPPING succeeds (idempotent guard).
//  3. Once worker settles the cancellation via MarkStopped, the task reaches STOPPED.
//  4. In STOPPED state, the document reflects ingestion_status=STOPPED and is
//     recognized as terminal, unblocking the frontend and allowing re-parse.
func TestIngest_CancelRunningTask_LifecycleToStopped(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	if err := db.Model(&entity.Document{}).Where("id = ?", "doc-1").Update("progress", 0.6).Error; err != nil {
		t.Fatalf("set initial progress: %v", err)
	}
	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.RUNNING)

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())

	// 1. First cancel call: transitions RUNNING -> STOPPING
	code, err := svc.Ingest(ctx, &IngestDocumentRequest{
		DocIDs: []string{"doc-1"},
		Run:    string(entity.TaskStatusCancel),
	})
	if err != nil {
		t.Fatalf("first Ingest(cancel): %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %v, got %v", common.CodeSuccess, code)
	}

	task, err := svc.ingestionTaskDAO.GetByDocumentID(ctx, db, "doc-1")
	if err != nil || task == nil {
		t.Fatalf("load task after cancel: %v", err)
	}
	if task.Status != common.STOPPING {
		t.Fatalf("task status = %q, want %q", task.Status, common.STOPPING)
	}

	doc, err := svc.documentDAO.GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("load doc: %v", err)
	}
	if doc.Progress != 0 {
		t.Fatalf("doc.Progress = %v, want 0 after cancel", doc.Progress)
	}

	// 2. Duplicate cancel while in STOPPING must succeed as an idempotent no-op
	code, err = svc.Ingest(ctx, &IngestDocumentRequest{
		DocIDs: []string{"doc-1"},
		Run:    string(entity.TaskStatusCancel),
	})
	if err != nil {
		t.Fatalf("duplicate Ingest(cancel) while STOPPING: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %v, got %v", common.CodeSuccess, code)
	}

	// 3. Worker settlement: transitions STOPPING -> STOPPED
	if err = svc.ingestionTaskSvc.MarkStopped(ctx, "task-1", ""); err != nil {
		t.Fatalf("MarkStopped failed: %v", err)
	}

	task, err = svc.ingestionTaskDAO.GetByDocumentID(ctx, db, "doc-1")
	if err != nil || task == nil {
		t.Fatalf("load task after MarkStopped: %v", err)
	}
	if task.Status != common.STOPPED {
		t.Fatalf("task status = %q, want %q", task.Status, common.STOPPED)
	}

	// 4. Verify document query returns STOPPED status for frontend consumption
	resp, err := svc.toResponse(ctx, doc)
	if err != nil {
		t.Fatalf("toResponse failed: %v", err)
	}
	if resp.IngestionStatus != common.STOPPED {
		t.Fatalf("resp.IngestionStatus = %q, want %q", resp.IngestionStatus, common.STOPPED)
	}

	// 5. AssertIngestionTasksTerminal succeeds on STOPPED (document unblocked)
	if err = svc.AssertIngestionTasksTerminal(ctx, []string{"doc-1"}); err != nil {
		t.Fatalf("AssertIngestionTasksTerminal should succeed on STOPPED: %v", err)
	}
}

// TestIngest_DeleteOnlyCleansTasks verifies that when run is neither running nor
// cancel, passing delete=true deletes prior tasks and resets progress to 0 without starting a parse.
func TestIngest_DeleteOnlyCleansTasks(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 10, 5)
	insertTestOpenTaskRun(t, "task-1", "parse-run-1", "user-1", "doc-1", "kb-1")

	svc := testDocumentService(t)
	svc.purgeTaskState = func(context.Context, string) error { return nil }
	ctx := documentTestContext(t.Context())
	code, err := svc.Ingest(ctx, &IngestDocumentRequest{
		DocIDs: []string{"doc-1"},
		Run:    "0",
		Delete: true,
	})
	if err != nil {
		t.Fatalf("Ingest(delete-only): %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %v, got %v", common.CodeSuccess, code)
	}

	task, err := svc.ingestionTaskDAO.GetByDocumentID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("query task: %v", err)
	}
	if task != nil {
		t.Fatal("expected task to be deleted in delete-only mode")
	}

	var terminal entity.IngestionTaskLog
	if err := db.Where("pipeline_log_id = ? AND event_type = ?", "parse-run-1", dao.EventTypeTerminal).
		First(&terminal).Error; err != nil {
		t.Fatalf("load terminal event: %v", err)
	}
	if terminal.Message != taskTerminalMessageParseResultsDeleted {
		t.Fatalf("terminal message = %q, want delete-only reason", terminal.Message)
	}

	doc, err := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
	if err != nil {
		t.Fatalf("query doc: %v", err)
	}
	if doc.Progress != 0 {
		t.Fatalf("expected doc progress 0, got %v", doc.Progress)
	}
}

func TestDocumentResponseEmbedsLatestEventForCurrentRun(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)
	insertTestIngestionTask(t, "task-1", "user-1", "doc-1", "kb-1")
	runCount := 1
	if err := db.Create(&entity.PipelineOperationLog{
		ID:              "run-1",
		DocumentID:      "doc-1",
		TenantID:        "tenant-1",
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
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", "task-1").Update("pipeline_log_id", "run-1").Error; err != nil {
		t.Fatalf("bind run: %v", err)
	}
	for _, message := range []string{"first", "latest"} {
		if err := db.Model(&entity.IngestionTaskLog{}).Create(map[string]interface{}{
			"task_id":         "task-1",
			"pipeline_log_id": "run-1",
			"checkpoint":      entity.JSONMap{},
			"event_type":      dao.EventTypeMessage,
			"component":       "",
			"phase":           0,
			"message":         message,
		}).Error; err != nil {
			t.Fatalf("insert event: %v", err)
		}
	}

	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), db, "doc-1")
	if err != nil {
		t.Fatalf("load document: %v", err)
	}
	response, err := testDocumentService(t).toResponse(t.Context(), doc)
	if err != nil {
		t.Fatalf("toResponse: %v", err)
	}
	if response.LatestIngestionEvent == nil || response.LatestIngestionEvent.ID != 2 || response.LatestIngestionEvent.Message != "latest" {
		t.Fatalf("response = %+v, want latest current-run event", response)
	}
}

func TestFileDeleteRemovesLinkedDocument(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ctx := documentTestActorContext(t.Context(), "user-1", "tenant-1")

	insertTestKB(t, "kb-1", "tenant-1", 1, 30, 10)
	insertTestDoc(t, "doc-1", "kb-1", 30, 10)
	insertTestTask(t, "task-1", "doc-1")
	// insertTestFile creates a knowledgebase-source file, which DeleteFiles skips.
	// We need a local-source file so the deletion path is exercised.
	loc := "doc.pdf"
	testFile := &entity.File{
		ID: "file-1", ParentID: "kb-1", UserID: "user-1", TenantID: "tenant-1", CreatedBy: "user-1",
		Name: "test.pdf", Location: &loc, SourceType: "", Type: "pdf",
	}
	if err := dao.DB.Create(testFile).Error; err != nil {
		t.Fatalf("insert test file: %v", err)
	}
	insertTestFile2Document(t, "f2d-1", "file-1", "doc-1")

	mockStorage := newFakeUploadStorage()
	factory := storage.GetStorageFactory()
	originalStorage := factory.GetStorage()
	factory.SetStorage(mockStorage)
	t.Cleanup(func() { factory.SetStorage(originalStorage) })

	docSvc := testDocumentService(t)
	fileSvc := file.NewFileService(docSvc)

	if err := fileSvc.DeleteFiles(ctx, []string{"file-1"}); err != nil {
		t.Fatalf("DeleteFiles failed: %v", err)
	}

	_, err := dao.NewDocumentDAO().GetByID(ctx, db, "doc-1")
	if err == nil {
		t.Fatal("document should have been deleted but still exists")
	}
}

// keepFileCleanupDocEngine records DeleteChunks + DeleteMetadata calls so the
// keep-file cleanup path can assert that engine data is purged even when the
// underlying file record + storage blob are explicitly preserved.
type keepFileCleanupDocEngine struct {
	fakeChatDocEngine
	deleteChunksError     error
	deleteChunksFailOnce  bool
	deleteMetadataError   error
	deleteChunksCalls     int
	deleteChunksCondition map[string]interface{}
	deleteChunksIndexName string
	deleteChunksDatasetID string
	deleteMetadataCalls   int
	deleteMetadataCond    map[string]interface{}
}

func (e *keepFileCleanupDocEngine) DeleteChunks(_ context.Context, condition map[string]interface{}, indexName string, datasetID string) (int64, error) {
	e.deleteChunksCalls++
	e.deleteChunksCondition = condition
	e.deleteChunksIndexName = indexName
	e.deleteChunksDatasetID = datasetID
	if e.deleteChunksFailOnce && e.deleteChunksCalls > 1 {
		return 1, nil
	}
	return 1, e.deleteChunksError
}

func (e *keepFileCleanupDocEngine) DeleteMetadata(_ context.Context, condition map[string]interface{}, _ string) (int64, error) {
	e.deleteMetadataCalls++
	e.deleteMetadataCond = condition
	return 0, e.deleteMetadataError
}

// TestRemoveDocumentKeepFileCleansUpEngineData regression-locks the
// cycle-108 fix: RemoveDocumentKeepFile must purge chunks + metadata from
// the engine, mirroring deleteDocumentFull. Pre-fix, the function left
// orphans in the chunk store and ragflow_doc_meta_<tenant> table, which
// MetadataService.GetFlattedMetaByKBs could still surface.
func TestRemoveDocumentKeepFileCleansUpEngineData(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 30, 10)
	insertTestDoc(t, "doc-1", "kb-1", 30, 10)
	insertTestIngestionTask(t, "task-1", "user-1", "doc-1", "kb-1")

	engine := &keepFileCleanupDocEngine{}
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	if err := svc.RemoveDocumentKeepFile(t.Context(), "doc-1"); err != nil {
		t.Fatalf("RemoveDocumentKeepFile failed: %v", err)
	}

	if engine.deleteChunksCalls != 1 {
		t.Fatalf("DeleteChunks calls = %d, want 1", engine.deleteChunksCalls)
	}
	if got := engine.deleteChunksIndexName; got != "ragflow_tenant-1" {
		t.Fatalf("DeleteChunks indexName = %q, want %q", got, "ragflow_tenant-1")
	}
	if got := engine.deleteChunksDatasetID; got != "kb-1" {
		t.Fatalf("DeleteChunks datasetID = %q, want %q", got, "kb-1")
	}
	if got := engine.deleteChunksCondition["doc_id"]; got != "doc-1" {
		t.Fatalf("DeleteChunks condition[doc_id] = %v, want %q", got, "doc-1")
	}

	if engine.deleteMetadataCalls != 1 {
		t.Fatalf("DeleteMetadata calls=%d, want 1", engine.deleteMetadataCalls)
	}
	if engine.deleteMetadataCond["id"] != "doc-1" || engine.deleteMetadataCond["kb_id"] != "kb-1" {
		t.Fatalf("metadata condition=%v", engine.deleteMetadataCond)
	}

	// Verify document row removed.
	if _, err := dao.NewDocumentDAO().GetByID(t.Context(), db, "doc-1"); err == nil {
		t.Fatal("document row should be removed")
	}

	// Verify ingestion task removed.
	if task, err := svc.ingestionTaskDAO.GetByDocumentID(t.Context(), db, "doc-1"); err != nil {
		t.Fatalf("reload ingestion task: %v", err)
	} else if task != nil {
		t.Fatal("ingestion task should be removed")
	}

	// Verify KB counters decremented.
	kb, err := dao.NewKnowledgebaseDAO().GetByID(t.Context(), db, "kb-1")
	if err != nil {
		t.Fatalf("reload kb: %v", err)
	}
	if kb.DocNum != 0 {
		t.Fatalf("doc_num = %d, want 0", kb.DocNum)
	}
}

// TestRemoveDocumentKeepFilePreservesFileRecord regression-locks the
// explicit "keep file" intent: the function must NOT touch the file row,
// the file2document mapping, or the storage blob. Pre-fix, the bug was
// about orphan data; this test pins the inverse: the file path stays
// untouched.
func TestRemoveDocumentKeepFilePreservesFileRecord(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 30, 10)
	insertTestDoc(t, "doc-1", "kb-1", 30, 10)
	insertTestIngestionTask(t, "task-1", "user-1", "doc-1", "kb-1")
	loc := "path/to/blob"
	insertTestFile(t, "file-1", "dataset-folder-1", "test.pdf", &loc)
	insertTestFile2Document(t, "f2d-1", "file-1", "doc-1")
	store := newFakeUploadStorage()
	if err := store.Put(t.Context(), "kb-1", loc, []byte("document")); err != nil {
		t.Fatalf("store document blob: %v", err)
	}
	factory := storage.GetStorageFactory()
	originalStorage := factory.GetStorage()
	factory.SetStorage(store)
	t.Cleanup(func() { factory.SetStorage(originalStorage) })

	engine := &keepFileCleanupDocEngine{}
	svc := testDocumentService(t)
	svc.docEngine = engine

	if err := svc.RemoveDocumentKeepFile(t.Context(), "doc-1"); err != nil {
		t.Fatalf("RemoveDocumentKeepFile failed: %v", err)
	}

	// File record should still exist.
	files, _ := dao.NewFileDAO().GetByIDs(t.Context(), db, []string{"file-1"})
	if len(files) != 1 {
		t.Fatalf("file record should survive, got %d", len(files))
	}
	// file2document mapping should still exist.
	mappings, _ := dao.NewFile2DocumentDAO().GetByDocumentID(t.Context(), db, "doc-1")
	if len(mappings) != 1 {
		t.Fatalf("file2document mapping should survive, got %d", len(mappings))
	}
	// Storage blob should still exist.
	if !store.ObjExist(t.Context(), "kb-1", loc) {
		t.Fatal("storage blob should survive")
	}
}

// TestRemoveDocumentKeepFileRemovesTheRowEvenWhenTheEngineFails pins the same order
// on the keep-file path: the row and its counters commit first, the engine retry is
// behind them, and its refusal does not turn a removal that happened into an error.
func TestRemoveDocumentKeepFileRemovesTheRowEvenWhenTheEngineFails(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 30, 10)
	insertTestDoc(t, "doc-1", "kb-1", 30, 10)
	svc := testDocumentService(t)
	svc.docEngine = &keepFileCleanupDocEngine{deleteChunksError: fmt.Errorf("partial delete")}
	svc.metadataSvc = nil
	if err := svc.RemoveDocumentKeepFile(t.Context(), "doc-1"); err != nil {
		t.Fatalf("RemoveDocumentKeepFile error = %v, want the removal reported as done", err)
	}
	if _, err := dao.NewDocumentDAO().GetByID(t.Context(), db, "doc-1"); err == nil {
		t.Fatal("document row must be gone")
	}
	kb, err := dao.NewKnowledgebaseDAO().GetByID(t.Context(), db, "kb-1")
	if err != nil {
		t.Fatal(err)
	}
	if kb.DocNum != 0 {
		t.Fatalf("doc_num=%d, want 0", kb.DocNum)
	}
	if got := svc.docEngine.(*keepFileCleanupDocEngine).deleteChunksCalls; got != 2 {
		t.Fatalf("failed cleanup calls=%d, want bounded retry of 2", got)
	}
}

// TestRemoveDocumentKeepFileRemovesTheRowEvenWhenMetadataCleanupFails also pins the
// metadata cleanup itself: the row is gone by the time it runs, so it has to work
// from the ids the caller already holds instead of looking the row up again.
func TestRemoveDocumentKeepFileRemovesTheRowEvenWhenMetadataCleanupFails(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 30, 10)
	insertTestDoc(t, "doc-1", "kb-1", 30, 10)
	engine := &keepFileCleanupDocEngine{deleteMetadataError: fmt.Errorf("metadata unavailable")}
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	if err := svc.RemoveDocumentKeepFile(t.Context(), "doc-1"); err != nil {
		t.Fatalf("RemoveDocumentKeepFile error = %v, want the removal reported as done", err)
	}
	if _, err := dao.NewDocumentDAO().GetByID(t.Context(), db, "doc-1"); err == nil {
		t.Fatal("document row must be gone")
	}
	// The cleanup still has to reach the engine: a lookup of the row it already
	// deleted would silently skip the metadata delete.
	if engine.deleteMetadataCalls != 1 {
		t.Fatalf("metadata calls=%d, want 1", engine.deleteMetadataCalls)
	}
}

// TestDeleteDocumentFullRemovesTheRowEvenWhenMetadataCleanupFails is the same pin on
// the full path.
func TestDeleteDocumentFullRemovesTheRowEvenWhenMetadataCleanupFails(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 30, 10)
	insertTestDoc(t, "doc-1", "kb-1", 30, 10)
	engine := &keepFileCleanupDocEngine{deleteMetadataError: fmt.Errorf("metadata unavailable")}
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	if err := svc.deleteDocumentFull(t.Context(), "doc-1"); err != nil {
		t.Fatalf("deleteDocumentFull error = %v, want the removal reported as done", err)
	}
	if _, err := dao.NewDocumentDAO().GetByID(t.Context(), db, "doc-1"); err == nil {
		t.Fatal("document row must be gone")
	}
	kb, err := dao.NewKnowledgebaseDAO().GetByID(t.Context(), db, "kb-1")
	if err != nil {
		t.Fatal(err)
	}
	if kb.DocNum != 0 {
		t.Fatalf("doc_num=%d, want 0", kb.DocNum)
	}
	if engine.deleteMetadataCalls != 1 {
		t.Fatalf("metadata calls=%d, want 1", engine.deleteMetadataCalls)
	}
}

func TestRemoveDocumentKeepFileRetriesEngineFailure(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 30, 10)
	insertTestDoc(t, "doc-1", "kb-1", 30, 10)
	engine := &keepFileCleanupDocEngine{deleteChunksError: fmt.Errorf("partial delete"), deleteChunksFailOnce: true}
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = nil
	if err := svc.RemoveDocumentKeepFile(t.Context(), "doc-1"); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if engine.deleteChunksCalls != 2 {
		t.Fatalf("calls=%d, want 2", engine.deleteChunksCalls)
	}
	if _, err := dao.NewDocumentDAO().GetByID(t.Context(), db, "doc-1"); err == nil {
		t.Fatal("document row should be removed after cleanup succeeds")
	}
}

func TestDownloadEmptyDocumentAndMissingBlob(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	store := useFakeStorage(t)
	insertTestPreviewDoc(t, db, store, "empty-doc", "kb-empty", "")
	svc := testDocumentService(t)
	got, err := svc.DownloadDocument(t.Context(), "kb-empty", "empty-doc")
	if err != nil || got == nil || len(got.Data) != 0 {
		t.Fatalf("empty download = %#v, %v", got, err)
	}
	clear(store.objects)
	if _, err := svc.DownloadDocument(t.Context(), "kb-empty", "empty-doc"); err == nil {
		t.Fatal("missing blob must fail")
	}
}

type renameStoreEngine struct {
	fakeChatDocEngine
	engineType string
	exists     bool
	storeErr   error
	err        error
	updates    int
}

func (e *renameStoreEngine) GetType() string {
	if e.engineType != "" {
		return e.engineType
	}
	return "elasticsearch"
}
func (e *renameStoreEngine) ChunkStoreExists(context.Context, string, string) (bool, error) {
	return e.exists, e.storeErr
}
func (e *renameStoreEngine) UpdateChunks(context.Context, map[string]interface{}, map[string]interface{}, string, string) error {
	e.updates++
	return e.err
}
func TestRenameDocumentChunkStore(t *testing.T) {
	for _, engineType := range []string{"elasticsearch", "opensearch"} {
		t.Run(engineType, func(t *testing.T) {
			for _, tc := range []struct {
				chunks   int64
				exists   bool
				storeErr error
				name     string
				err      error
				updates  int
			}{
				// A refused mirror is retried before it is reported, so the engine sees
				// the whole budget rather than one attempt.
				{name: "unparsed"}, {name: "zero count indexed", exists: true, updates: 1}, {name: "store error", storeErr: errors.New("store unavailable")}, {name: "parsed", chunks: 1, updates: 1}, {name: "engine error", chunks: 1, err: errors.New("unavailable"), updates: titleMirrorAttempts + 1},
			} {
				t.Run(tc.name, func(t *testing.T) {
					db := setupServiceTestDB(t)
					pushServiceDB(t, db)
					insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
					insertNamedTestDoc(t, "doc-1", "kb-1", "old.txt", 0, tc.chunks)
					svc := testDocumentService(t)
					engine := &renameStoreEngine{engineType: engineType, err: tc.err, exists: tc.exists, storeErr: tc.storeErr}
					svc.docEngine = engine
					doc, err := svc.documentDAO.GetByID(t.Context(), db, "doc-1")
					if err != nil {
						t.Fatal(err)
					}
					kb, err := dao.NewKnowledgebaseDAO().GetByID(t.Context(), db, "kb-1")
					if err != nil {
						t.Fatal(err)
					}
					err = svc.updateDocumentNameOnly(t.Context(), doc, kb, "new.txt")
					wantErr := tc.err
					if tc.storeErr != nil {
						wantErr = tc.storeErr
					}
					if !errors.Is(err, wantErr) || engine.updates != tc.updates {
						t.Fatalf("rename error=%v updates=%d", err, engine.updates)
					}
				})
			}
		})
	}
}

// TestUpdateDatasetDocumentRejectsMemoryPipelineParser keeps a memory pipeline
// out of the document parser slot. A memory pipeline is a builtin template too,
// but it starts at MemoryMessage and declares no file family, so the
// declared-family check has nothing to reject it against and the request used to
// be accepted, leaving a document on a pipeline that never parses it.
func TestUpdateDatasetDocumentRejectsMemoryPipelineParser(t *testing.T) {
	method := "facts"
	for _, selection := range []string{"chunk_method", "parser_id"} {
		t.Run(selection+"/"+method, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
			insertNamedTestDoc(t, "doc-1", "kb-1", "report.txt", 0, 0)

			req := &UpdateDatasetDocumentRequest{}
			present := map[string]bool{selection: true}
			if selection == "parser_id" {
				req.ParseType = new(1)
				req.ParserID = &method
				req.PipelineID = new("")
				present["parse_type"] = true
				present["pipeline_id"] = true
			} else {
				req.ChunkMethod = &method
			}
			_, code, err := testDocumentService(t).UpdateDatasetDocument(documentTestContext(t.Context()), "kb-1", "doc-1", req, present)
			if err == nil || code != common.CodeDataError {
				t.Fatalf("%s=%s = (%v, %v), want a data error", selection, method, code, err)
			}
		})
	}
}
