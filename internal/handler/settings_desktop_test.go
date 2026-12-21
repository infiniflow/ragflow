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
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"

	"ragflow/internal/entity"
	"ragflow/internal/server/bootstrap"
	desktopruntime "ragflow/internal/server/desktop"
)

// The response reports both the directory this process is running with and the
// directory saved for the next start. Without the saved value the page cannot
// tell a real change from "the same as the running directory", which is what
// left Save disabled after switching back to the default directory.
func TestDesktopSettingsGetReportsSavedDir(t *testing.T) {
	dir := t.TempDir()
	settingsFile := filepath.Join(dir, "settings.json")
	saved := filepath.Join(dir, "saved")
	if err := desktopruntime.SaveDesktopSettings(settingsFile, desktopruntime.DesktopSettings{DataDir: saved}); err != nil {
		t.Fatalf("save settings: %v", err)
	}

	previous := bootstrap.GetDesktopEndpoints()
	t.Cleanup(func() { bootstrap.SetDesktopEndpoints(previous) })
	bootstrap.SetDesktopEndpoints(bootstrap.DesktopEndpoints{
		DataDir:      "/running/default",
		SettingsFile: settingsFile,
	})

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/system/desktop-settings", nil)
	c.Set("user", &entity.User{ID: "user-1"})

	NewDesktopSettingsHandler().Get(c)

	var body struct {
		Code int `json:"code"`
		Data struct {
			DataDir      string `json:"data_dir"`
			SavedDataDir string `json:"saved_data_dir"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response %q: %v", recorder.Body.String(), err)
	}
	if body.Code != 0 {
		t.Fatalf("code = %d, body = %s", body.Code, recorder.Body.String())
	}
	if body.Data.DataDir != "/running/default" {
		t.Fatalf("data_dir = %q, want the running directory", body.Data.DataDir)
	}
	if body.Data.SavedDataDir != saved {
		t.Fatalf("saved_data_dir = %q, want %q", body.Data.SavedDataDir, saved)
	}
}
