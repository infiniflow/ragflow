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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	syncerconnector "ragflow/internal/syncer/connector"
)

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func localSourceJSONContext(t *testing.T, method, url, body string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	c, w := localSourceContext(t, method, url, "user-1", "tenant-1")
	// Keep the request context carrying permission.WithIdentity from
	// localSourceContext when replacing the request with a JSON body.
	ctx := c.Request.Context()
	c.Request = httptest.NewRequest(method, url, bytes.NewBufferString(body)).WithContext(ctx)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.RemoteAddr = "127.0.0.1:54321"
	c.Params = gin.Params{{Key: "dataset_id", Value: "kb-1"}}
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
			Preview syncerconnector.FilesystemPreview `json:"preview"`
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
	if rebuilt.SourceState != "" || rebuilt.RootIdentity != syncerconnector.RootIdentity(root) {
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
