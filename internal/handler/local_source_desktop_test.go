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

//go:build desktop

package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	fsconnector "ragflow/internal/syncer/connector/filesystem"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"sync"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/service/document"
	"ragflow/internal/testutil"
)

func setupLocalSourceHandlerDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{
		Logger:         testutil.NewDBLogger(),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	// Deliberately omit the dataset-version table: removing a document for real
	// touches it, so cleanup fails and the handler's retention path is exercised.
	if err := db.AutoMigrate(
		&entity.Knowledgebase{}, &entity.User{}, &entity.UserTenant{}, &entity.Tenant{},
		&entity.Connector{}, &entity.Connector2Kb{}, &entity.SyncLogs{},
		&entity.Document{}, &entity.File{}, &entity.File2Document{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })
	return db
}

func seedLocalSource(t *testing.T, db *gorm.DB, kbID, connectorID, root string) {
	t.Helper()
	status := string(entity.StatusValid)
	if err := db.Create(&entity.Knowledgebase{
		ID: kbID, TenantID: "tenant-1", Name: "dataset", EmbdID: "embd",
		CreatedBy: "user-1", Permission: "me", ParserID: "naive",
		ParserConfig: entity.JSONMap{}, Status: &status,
	}).Error; err != nil {
		t.Fatalf("create kb: %v", err)
	}
	for _, member := range []struct{ id, user, tenant string }{
		{"ut-1", "user-1", "tenant-1"},
		{"ut-2", "user-2", "tenant-2"},
	} {
		memberStatus := string(entity.StatusValid)
		if err := db.Create(&entity.UserTenant{
			ID: member.id, UserID: member.user, TenantID: member.tenant, Role: "owner", Status: &memberStatus,
		}).Error; err != nil {
			t.Fatalf("create tenant membership: %v", err)
		}
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "tenant-1", "user-1"); err != nil {
		t.Fatalf("permission fixture: %v", err)
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "tenant-2", "user-2"); err != nil {
		t.Fatalf("second permission fixture: %v", err)
	}
	if err := db.Create(&entity.Connector{
		ID: connectorID, TenantID: "tenant-1", UserID: "user-1", Name: "notes",
		Source: "filesystem", InputType: "local", Status: "schedule",
		RootIdentity: fsconnector.RootIdentity(root),
		SourceState:  "replaced",
		Config:       entity.ConnectorConfig{"root": root},
	}).Error; err != nil {
		t.Fatalf("create connector: %v", err)
	}
	if err := db.Create(&entity.Connector2Kb{
		ID: "link-1", ConnectorID: connectorID, KbID: kbID, AutoParse: "1", ImportMode: "reference",
	}).Error; err != nil {
		t.Fatalf("create link: %v", err)
	}
	locator := "report.md"
	if err := db.Create(&entity.Document{
		ID: "doc-1", KbID: kbID, UserID: "user-1", ParserID: "naive",
		ParserConfig: entity.JSONMap{}, SourceType: "filesystem/" + connectorID,
		SourceLocator: &locator, Type: "md", CreatedBy: "user-1", Suffix: "md",
	}).Error; err != nil {
		t.Fatalf("create document: %v", err)
	}
}

func localSourceContext(t *testing.T, method, path, userID, tenantID string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, path, nil)
	c.Params = gin.Params{{Key: "dataset_id", Value: "kb-1"}}
	c.Set("user", &entity.User{ID: userID})
	c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), userID, tenantID))
	return c, w
}

// Reading the source settings reveals a local filesystem path, so it requires
// read access to the dataset.
func TestLocalSourceGetRequiresReadAccess(t *testing.T) {
	db := setupLocalSourceHandlerDB(t)
	root := t.TempDir()
	seedLocalSource(t, db, "kb-1", "conn-1", root)
	h := &LocalSourceHandler{documents: document.NewDocumentService()}

	denied, deniedRecorder := localSourceContext(t, http.MethodGet, "/api/v1/datasets/kb-1/local-source", "user-2", "tenant-2")
	h.Get(denied)
	var deniedBody struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(deniedRecorder.Body.Bytes(), &deniedBody); err != nil {
		t.Fatalf("decode denied body %q: %v", deniedRecorder.Body.String(), err)
	}
	if deniedBody.Code == int(common.CodeSuccess) {
		t.Fatalf("unauthorized user read the source settings: %s", deniedRecorder.Body.String())
	}

	allowed, allowedRecorder := localSourceContext(t, http.MethodGet, "/api/v1/datasets/kb-1/local-source", "user-1", "tenant-1")
	h.Get(allowed)
	var allowedBody struct {
		Code int                    `json:"code"`
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(allowedRecorder.Body.Bytes(), &allowedBody); err != nil {
		t.Fatalf("decode allowed body %q: %v", allowedRecorder.Body.String(), err)
	}
	if allowedBody.Code != int(common.CodeSuccess) ||
		allowedBody.Data["root"] != root ||
		allowedBody.Data["root_identity"] != fsconnector.RootIdentity(root) ||
		allowedBody.Data["source_state"] != "replaced" {
		t.Fatalf("authorized read = %s", allowedRecorder.Body.String())
	}
}

// When removing a document fails, the source connector and its binding stay so
// the removal can be retried instead of leaving orphaned index rows.
func TestLocalSourceDeleteKeepsSourceWhenDocumentCleanupFails(t *testing.T) {
	db := setupLocalSourceHandlerDB(t)
	root := t.TempDir()
	seedLocalSource(t, db, "kb-1", "conn-1", root)
	h := &LocalSourceHandler{documents: document.NewDocumentService()}

	c, w := localSourceContext(t, http.MethodDelete, "/api/v1/datasets/kb-1/local-source", "user-1", "tenant-1")
	h.Delete(c)
	var body struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body %q: %v", w.Body.String(), err)
	}
	if body.Code == int(common.CodeSuccess) {
		t.Fatalf("failed cleanup reported success: %s", w.Body.String())
	}
	var connectors int64
	if err := db.Model(&entity.Connector{}).Where("id = ?", "conn-1").Count(&connectors).Error; err != nil {
		t.Fatal(err)
	}
	if connectors != 1 {
		t.Fatalf("connector rows = %d, want 1 retained after failed cleanup", connectors)
	}
	var bindings int64
	if err := db.Model(&entity.Connector2Kb{}).Where("connector_id = ? AND kb_id = ?", "conn-1", "kb-1").Count(&bindings).Error; err != nil {
		t.Fatal(err)
	}
	if bindings != 1 {
		t.Fatalf("binding rows = %d, want 1 retained after failed cleanup", bindings)
	}
}

// A symlinked folder chosen as the root is stored by its canonical target so
// the scan can descend into it.
func TestNormalizeLocalSourceRootCanonicalizesSymlink(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "real")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unsupported here: %v", err)
	}
	canonical, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	got, err := normalizeLocalSourceRoot(link)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if got != canonical {
		t.Fatalf("normalizeLocalSourceRoot(%q) = %q, want %q", link, got, canonical)
	}
}

// A manual scan against the original volume clears a previous replaced mark.
func TestLocalSourceScanClearsReplacedStateOnMatchingVolume(t *testing.T) {
	db := setupLocalSourceHandlerDB(t)
	root := t.TempDir()
	seedLocalSource(t, db, "kb-1", "conn-1", root)
	h := &LocalSourceHandler{documents: document.NewDocumentService()}

	c, w := localSourceContext(t, http.MethodPost, "/api/v1/datasets/kb-1/local-source/scan", "user-1", "tenant-1")
	h.Scan(c)
	var body struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode scan body %q: %v", w.Body.String(), err)
	}
	if body.Code != int(common.CodeSuccess) {
		t.Fatalf("scan returned %s", w.Body.String())
	}
	var connector entity.Connector
	if err := db.Where("id = ?", "conn-1").First(&connector).Error; err != nil {
		t.Fatal(err)
	}
	if connector.SourceState != "" {
		t.Fatalf("source_state = %q after matching volume scan, want empty", connector.SourceState)
	}
}

type scanRecordingSyncMQ struct {
	engine.MessageQueue
	mu      sync.Mutex
	publish []string
	wakeup  []string
}

func (m *scanRecordingSyncMQ) PublishSyncerTask(taskID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.publish = append(m.publish, taskID)
	return nil
}

func (m *scanRecordingSyncMQ) PublishSyncerTaskWakeup(taskID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.wakeup = append(m.wakeup, taskID)
	return nil
}

func TestLocalSourceScanUsesNonDeduplicatedWakeup(t *testing.T) {
	db := setupLocalSourceHandlerDB(t)
	root := t.TempDir()
	seedLocalSource(t, db, "kb-1", "conn-1", root)

	mq := &scanRecordingSyncMQ{}
	orig := engine.GetMessageQueueEngine()
	engine.SetMessageQueueEngine(mq)
	t.Cleanup(func() { engine.SetMessageQueueEngine(orig) })

	h := &LocalSourceHandler{documents: document.NewDocumentService()}
	c, w := localSourceContext(t, http.MethodPost, "/api/v1/datasets/kb-1/local-source/scan", "user-1", "tenant-1")
	h.Scan(c)

	var body struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Code != int(common.CodeSuccess) {
		t.Fatalf("scan failed: %s (err=%v)", w.Body.String(), err)
	}
	mq.mu.Lock()
	defer mq.mu.Unlock()
	if len(mq.wakeup) == 0 {
		t.Fatal("manual scan did not publish a non-deduplicated task wakeup")
	}
	if len(mq.publish) != 0 {
		t.Fatalf("manual scan used deduplicated publish for tasks: %v", mq.publish)
	}
}
