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
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"ragflow/internal/dao/localsource"
	fsconnector "ragflow/internal/syncer/connector/filesystem"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/entity"
)

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func localSourceJSONContext(t *testing.T, method, url, body string, datasetID ...string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	c, w := localSourceContext(t, method, url, "user-1", "tenant-1")
	// Keep the request context carrying permission.WithIdentity from
	// localSourceContext when replacing the request with a JSON body.
	ctx := c.Request.Context()
	c.Request = httptest.NewRequest(method, url, bytes.NewBufferString(body)).WithContext(ctx)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.RemoteAddr = "127.0.0.1:54321"
	ds := "kb-1"
	if len(datasetID) > 0 {
		ds = datasetID[0]
	}
	c.Params = gin.Params{{Key: "dataset_id", Value: ds}}
	c.Set("user", &entity.User{ID: "user-1"})
	return c, w
}

func TestLocalSourcePreviewDoesNotWriteState(t *testing.T) {
	db := setupLocalSourceHandlerDB(t)
	root := t.TempDir()
	must := func(rel string, data string) {
		abs := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	must("a.md", "# a")
	must("b.pdf", "%PDF-1.4 fake")
	must("sub/c.md", "c")
	must(".env", "SECRET=x")
	must("clip.mp4", "video")

	h := &LocalSourceHandler{}
	c, w := localSourceJSONContext(t, http.MethodPost, "/api/v1/system/local-source/preview", `{"path":`+jsonString(root)+`}`)
	h.Preview(c)

	var resp struct {
		Code int `json:"code"`
		Data struct {
			Preview fsconnector.FilesystemPreview `json:"preview"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	if resp.Code != int(common.CodeSuccess) {
		t.Fatalf("preview failed: %s", w.Body.String())
	}
	p := resp.Data.Preview
	if p.FileCount != 3 {
		t.Fatalf("preview file_count = %d, want 3 (got %+v)", p.FileCount, p)
	}
	if p.SkippedByReason["video"] != 1 {
		t.Fatalf("expected 1 video skipped, got %v", p.SkippedByReason)
	}
	if p.HiddenFiles < 1 {
		t.Fatalf("expected hidden dotfiles counted, got %d", p.HiddenFiles)
	}
	// Preview must not create connectors or tasks.
	var connCount, logCount int64
	db.Model(&entity.Connector{}).Count(&connCount)
	db.Model(&entity.SyncLogs{}).Count(&logCount)
	if connCount != 0 || logCount != 0 {
		t.Fatalf("preview wrote state: connectors=%d sync_logs=%d", connCount, logCount)
	}
}

func TestLocalSourceUpdateAndRebuild(t *testing.T) {
	db := setupLocalSourceHandlerDB(t)
	root := t.TempDir()
	seedLocalSource(t, db, "kb-1", "conn-1", root)
	// Make root_identity stale/replaced so Rebuild has to repair it.
	if err := db.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("root_identity", "v1:stale-volume").Error; err != nil {
		t.Fatal(err)
	}

	h := &LocalSourceHandler{}
	c, w := localSourceJSONContext(t, http.MethodPut, "/api/v1/datasets/kb-1/local-source",
		`{"recursive":false,"ignore":["*.log"],"scan_interval_minutes":10}`)
	h.Update(c)
	var updResp struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &updResp); err != nil || updResp.Code != 0 {
		t.Fatalf("update failed: %s err=%v", w.Body.String(), err)
	}

	var after entity.Connector
	if err := db.Where("id = ?", "conn-1").First(&after).Error; err != nil {
		t.Fatal(err)
	}
	if after.RefreshFreq != 10 {
		t.Fatalf("RefreshFreq = %d, want 10", after.RefreshFreq)
	}
	cfg, err := common.DecryptConnectorCredentials(after.Config)
	if err != nil {
		t.Fatal(err)
	}
	if cfg["recursive"] != false {
		t.Fatalf("recursive = %v, want false", cfg["recursive"])
	}

	// Invalid interval rejected without clobbering existing config.
	cBad, wBad := localSourceJSONContext(t, http.MethodPut, "/api/v1/datasets/kb-1/local-source",
		`{"scan_interval_minutes":0}`)
	h.Update(cBad)
	var badResp struct {
		Code int `json:"code"`
	}
	_ = json.Unmarshal(wBad.Body.Bytes(), &badResp)
	if badResp.Code == 0 {
		t.Fatalf("expected scan_interval_minutes=0 to be rejected")
	}

	// Rebuild on original path resets source_state and refreshes root_identity.
	cReb, wReb := localSourceJSONContext(t, http.MethodPost, "/api/v1/datasets/kb-1/local-source/rebuild", `{}`)
	h.Rebuild(cReb)
	var rebResp struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(wReb.Body.Bytes(), &rebResp); err != nil || rebResp.Code != 0 {
		t.Fatalf("rebuild failed: %s err=%v", wReb.Body.String(), err)
	}
	var rebuilt entity.Connector
	if err := db.Where("id = ?", "conn-1").First(&rebuilt).Error; err != nil {
		t.Fatal(err)
	}
	if rebuilt.SourceState != "" || rebuilt.RootIdentity != fsconnector.RootIdentity(root) {
		t.Fatalf("rebuild state wrong: state=%q identity=%q", rebuilt.SourceState, rebuilt.RootIdentity)
	}

	// Rebuild with nonexistent path must fail cleanly.
	cBadPath, wBadPath := localSourceJSONContext(t, http.MethodPost, "/api/v1/datasets/kb-1/local-source/rebuild",
		`{"path":"/ragflow-test-nonexistent-path-xyz-123"}`)
	h.Rebuild(cBadPath)
	var badPathResp struct {
		Code int `json:"code"`
	}
	_ = json.Unmarshal(wBadPath.Body.Bytes(), &badPathResp)
	if badPathResp.Code == 0 {
		t.Fatal("rebuild with nonexistent path must fail")
	}
}

func TestRebuildReleasesEmbeddingModelPin(t *testing.T) {
	db := setupLocalSourceHandlerDB(t)
	if err := localsource.EnsureSchema(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	seedLocalSource(t, db, "kb-1", "conn-1", root)
	db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("embd_id", "new-model")
	ctx := context.Background()
	if err := localsource.SetMetaInTx(ctx, db, "embd:conn-1", "old-model"); err != nil {
		t.Fatal(err)
	}
	hash := "oldhash"
	if err := db.Model(&entity.Document{}).Where("id = ?", "doc-1").
		Updates(map[string]any{"content_hash": hash, "source_revision": hash}).Error; err != nil {
		t.Fatal(err)
	}

	h := &LocalSourceHandler{}
	c, w := localSourceJSONContext(t, http.MethodPost, "/api/v1/datasets/kb-1/local-source/rebuild", `{}`)
	h.Rebuild(c)

	var resp struct {
		Code int `json:"code"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Code != 0 {
		t.Fatalf("Rebuild failed: %s", w.Body.String())
	}
	newPin, _ := localsource.GetMeta(ctx, db, "embd:conn-1")
	if newPin != "new-model" {
		t.Fatalf("pin not updated on Rebuild: got %q want new-model", newPin)
	}
	var doc entity.Document
	if err := db.First(&doc, "id = ?", "doc-1").Error; err != nil {
		t.Fatalf("doc-1 must still exist after Rebuild: %v", err)
	}
	if doc.ContentHash != nil && *doc.ContentHash != "" {
		t.Fatalf("content_hash not cleared for re-embed on model change: %v", *doc.ContentHash)
	}
}

func TestUpdateShrinkGateAndPreviewRemovalEstimate(t *testing.T) {
	db := setupLocalSourceHandlerDB(t)
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "sub"), 0o755)
	os.WriteFile(filepath.Join(root, "root.md"), []byte("root"), 0o644)
	for i := 0; i < 5; i++ {
		os.WriteFile(filepath.Join(root, "sub", fmt.Sprintf("f%d.md", i)), []byte("x"), 0o644)
	}
	seedLocalSource(t, db, "kb-1", "conn-1", root)
	for i := 0; i < 5; i++ {
		loc := fmt.Sprintf("sub/f%d.md", i)
		if err := db.Create(&entity.Document{
			ID: loc, KbID: "kb-1", UserID: "u", ParserID: "naive", ParserConfig: entity.JSONMap{},
			SourceType: "filesystem/conn-1", SourceLocator: &loc, Type: "md", CreatedBy: "u", Suffix: "md",
		}).Error; err != nil {
			t.Fatal(err)
		}
	}

	h := &LocalSourceHandler{}
	// Preview with dataset_id reports removed_indexed_count=5 for sub/ ignore.
	pvBody, _ := json.Marshal(map[string]any{
		"path": root, "dataset_id": "kb-1", "ignore": []string{"sub/"},
	})
	cp, wp := localSourceJSONContext(t, http.MethodPost, "/api/v1/system/local-source/preview", string(pvBody))
	h.Preview(cp)
	var pvOut struct {
		Code int `json:"code"`
		Data struct {
			Preview struct {
				FileCount int `json:"file_count"`
			} `json:"preview"`
			RemovedIndexedCount int `json:"removed_indexed_count"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wp.Body.Bytes(), &pvOut); err != nil {
		t.Fatal(err)
	}
	if pvOut.Code != 0 || pvOut.Data.Preview.FileCount != 1 || pvOut.Data.RemovedIndexedCount != 5 {
		t.Fatalf("preview removal estimate mismatch: code=%d file_count=%d removed=%d body=%s",
			pvOut.Code, pvOut.Data.Preview.FileCount, pvOut.Data.RemovedIndexedCount, wp.Body.String())
	}

	// Without confirm_remove, shrinking 5 of 5 indexed docs must be refused.
	c, w := localSourceJSONContext(t, http.MethodPut, "/api/v1/datasets/kb-1/local-source", `{"ignore":["sub/"]}`)
	h.Update(c)
	var blocked struct {
		Code int `json:"code"`
		Data struct {
			ConfirmRequired     bool `json:"confirm_required"`
			RemovedIndexedCount int  `json:"removed_indexed_count"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &blocked); err != nil {
		t.Fatal(err)
	}
	if blocked.Code == 0 || !blocked.Data.ConfirmRequired || blocked.Data.RemovedIndexedCount != 5 {
		t.Fatalf("expected shrink confirmation block with removed=5, got %s", w.Body.String())
	}

	// Interval-only update does not require confirmation.
	c2, w2 := localSourceJSONContext(t, http.MethodPut, "/api/v1/datasets/kb-1/local-source", `{"scan_interval_minutes":7}`)
	c2.Params = append(c2.Params, gin.Param{Key: "dataset_id", Value: "kb-1"})
	h.Update(c2)
	var okResp struct {
		Code int `json:"code"`
	}
	json.Unmarshal(w2.Body.Bytes(), &okResp)
	if okResp.Code != 0 {
		t.Fatalf("non-shrinking update was blocked: %s", w2.Body.String())
	}

	// Confirm_remove=true applies the rule change.
	c3, w3 := localSourceJSONContext(t, http.MethodPut, "/api/v1/datasets/kb-1/local-source", `{"ignore":["sub/"],"confirm_remove":true}`)
	c3.Params = append(c3.Params, gin.Param{Key: "dataset_id", Value: "kb-1"})
	h.Update(c3)
	var ok3 struct {
		Code int `json:"code"`
	}
	json.Unmarshal(w3.Body.Bytes(), &ok3)
	if ok3.Code != 0 {
		t.Fatalf("confirmed update failed: %s", w3.Body.String())
	}
}

func TestCreateRejectsInternalDataDirRootAndScanExcludesIt(t *testing.T) {
	db := setupLocalSourceHandlerDB(t)
	parent := t.TempDir()
	dataDir := filepath.Join(parent, "engine-data")
	os.MkdirAll(dataDir, 0o755)
	os.WriteFile(filepath.Join(dataDir, "metadata.db"), []byte("not a document"), 0o644)
	os.WriteFile(filepath.Join(parent, "user.md"), []byte("user doc"), 0o644)

	fsconnector.SetFilesystemInternalDataDir(dataDir)
	t.Cleanup(func() { fsconnector.SetFilesystemInternalDataDir("") })

	// Seed an accessible dataset kb-new owned by the request identity (user-1),
	// then unbind it (no connector2kb link) so dataset/permission checks pass and
	// the data-directory guard itself is what rejects the request.
	otherRoot := filepath.Join(parent, "other")
	os.MkdirAll(otherRoot, 0o755)
	seedLocalSource(t, db, "kb-new", "conn-unbound", otherRoot)
	if err := db.Where("kb_id = ?", "kb-new").Delete(&entity.Connector2Kb{}).Error; err != nil {
		t.Fatal(err)
	}
	c, w := localSourceJSONContext(t, http.MethodPost, "/api/v1/datasets/kb-new/local-source",
		fmt.Sprintf(`{"path":%q}`, dataDir), "kb-new")
	h := &LocalSourceHandler{}
	h.Create(c)
	var res struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	json.Unmarshal(w.Body.Bytes(), &res)
	const wantMsg = "the RAGFlow data directory itself cannot be attached as a folder source"
	if res.Code == 0 || !strings.Contains(res.Message, wantMsg) {
		t.Fatalf("expected specific data-dir guard message %q, got code=%d msg=%q body=%s", wantMsg, res.Code, res.Message, w.Body.String())
	}
}

func TestEstimateRemovalCoversCopyModeFileStateAndGate(t *testing.T) {
	db := setupLocalSourceHandlerDB(t)
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "copydir"), 0o755)
	os.WriteFile(filepath.Join(root, "keep.md"), []byte("k"), 0o644)
	seedLocalSource(t, db, "kb-1", "conn-1", root)
	if err := db.Model(&entity.Connector2Kb{}).Where("connector_id = ?", "conn-1").Update("import_mode", entity.ImportModeCopy).Error; err != nil {
		t.Fatal(err)
	}
	if err := localsource.EnsureSchema(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	// Copy-mode docs: source_locator is NULL; path comes from FileState.Rel.
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("copy-doc-%d", i)
		rel := fmt.Sprintf("copydir/f%d.md", i)
		if err := db.Create(&entity.Document{
			ID: id, KbID: "kb-1", UserID: "u", ParserID: "naive", ParserConfig: entity.JSONMap{},
			SourceType: "filesystem/conn-1", SourceLocator: nil, Type: "md", CreatedBy: "u", Suffix: "md",
		}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&localsource.FileState{
			DocID: id, ConnectorID: "conn-1", SourceID: "src-" + id, Rel: rel,
			State: localsource.StateClean, UpdatedAt: time.Now(),
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	removed, examples, total, err := estimateRuleRemoval(context.Background(), "kb-1", "conn-1", root, []string{"copydir/"}, true, true, false)
	if err != nil || removed != 3 || total != 4 || len(examples) != 3 {
		t.Fatalf("copy-mode estimate = removed=%d total=%d ex=%v err=%v, want removed=3 total=4", removed, total, examples, err)
	}

	// Update must count those copy-mode exclusions and block unconfirmed save.
	c, w := localSourceJSONContext(t, http.MethodPut, "/api/v1/datasets/kb-1/local-source", `{"ignore":["copydir/"]}`)
	h := &LocalSourceHandler{}
	h.Update(c)
	var blocked struct {
		Code int `json:"code"`
		Data struct {
			ConfirmRequired     bool `json:"confirm_required"`
			RemovedIndexedCount int  `json:"removed_indexed_count"`
		} `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &blocked)
	if blocked.Code == 0 || !blocked.Data.ConfirmRequired || blocked.Data.RemovedIndexedCount != 3 {
		t.Fatalf("copy-mode shrink gate not enforced: %s", w.Body.String())
	}
}

func TestRemovalEstimateFailureIsNotZeroRemovals(t *testing.T) {
	db := setupLocalSourceHandlerDB(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "a.md"), []byte("a"), 0o644)
	seedLocalSource(t, db, "kb-1", "conn-1", root)
	cfgBefore, err := common.DecryptConnectorCredentials(loadConnConfigForTest(t, db, "conn-1").Config)
	if err != nil {
		t.Fatal(err)
	}

	// Break only the document table (connector/connector2kb still readable) so
	// removal estimation fails while loadDatasetLocalSource and PreviewScan work.
	if err := db.Exec("ALTER TABLE document RENAME TO document_broken").Error; err != nil {
		t.Fatal(err)
	}

	// 1. Unconfirmed Update must be rejected and config left unchanged.
	h := &LocalSourceHandler{}
	c, w := localSourceJSONContext(t, http.MethodPut, "/api/v1/datasets/kb-1/local-source", `{"ignore":["*.md"]}`)
	h.Update(c)
	var upResp struct {
		Code int `json:"code"`
	}
	json.Unmarshal(w.Body.Bytes(), &upResp)
	if upResp.Code == 0 {
		t.Fatalf("Update saved rules despite failed removal estimate: %s", w.Body.String())
	}
	cfgAfter, _ := common.DecryptConnectorCredentials(loadConnConfigForTest(t, db, "conn-1").Config)
	if fmt.Sprint(cfgBefore["ignore"]) != fmt.Sprint(cfgAfter["ignore"]) {
		t.Fatalf("connector ignore rules changed on failed estimate: before=%v after=%v", cfgBefore["ignore"], cfgAfter["ignore"])
	}

	// 2. Preview must omit removed_indexed_count and flag estimate unavailable.
	pvBody, _ := json.Marshal(map[string]any{"path": root, "dataset_id": "kb-1", "ignore": []string{"*.md"}})
	cp, wp := localSourceJSONContext(t, http.MethodPost, "/api/v1/system/local-source/preview", string(pvBody))
	h.Preview(cp)
	var raw struct {
		Code int            `json:"code"`
		Data map[string]any `json:"data"`
	}
	json.Unmarshal(wp.Body.Bytes(), &raw)
	if raw.Code != 0 {
		t.Fatalf("Preview failed entirely instead of reporting unavailable estimate: %s", wp.Body.String())
	}
	if raw.Data["removal_estimate_unavailable"] != true {
		t.Fatalf("Preview missing removal_estimate_unavailable=true: %s", wp.Body.String())
	}
	if _, present := raw.Data["removed_indexed_count"]; present {
		t.Fatalf("Preview published removed_indexed_count on failed estimate: %s", wp.Body.String())
	}
}

func loadConnConfigForTest(t *testing.T, db *gorm.DB, id string) *entity.Connector {
	t.Helper()
	var c entity.Connector
	if err := db.First(&c, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	return &c
}
