//go:build desktop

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
	"errors"
	"io"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/server/bootstrap"
	desktopruntime "ragflow/internal/server/desktop"
)

// DesktopSettingsHandler exposes the desktop build's working directory. The
// route exists only here: internal/router/local_source_default.go registers
// nothing, so a deployed server cannot even answer the question.
type DesktopSettingsHandler struct{}

func NewDesktopSettingsHandler() *DesktopSettingsHandler {
	return &DesktopSettingsHandler{}
}

// Get reports where this process keeps its data and where the choice is
// persisted.
func (h *DesktopSettingsHandler) Get(c *gin.Context) {
	if _, errorCode, errorMessage := GetUser(c); errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}
	endpoints := bootstrap.GetDesktopEndpoints()
	savedDir := ""
	if loaded, err := desktopruntime.LoadDesktopSettings(endpoints.SettingsFile); err == nil {
		savedDir = loaded.DataDir
	} else {
		common.Warn("desktop settings: " + err.Error())
	}
	common.RespondSuccess(c, gin.H{
		"data_dir":       endpoints.DataDir,
		"saved_data_dir": savedDir,
		"settings_file":  endpoints.SettingsFile,
	}, "")
}

// Update saves the working directory the next start must use. It cannot take
// effect now: SQLite, the object store, the cache and the logs are all bound to
// the directory the process started with, so the response says so explicitly.
func (h *DesktopSettingsHandler) Update(c *gin.Context) {
	if _, errorCode, errorMessage := GetUser(c); errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}
	var req struct {
		DataDir string `json:"data_dir"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		if errors.Is(err, io.EOF) {
			common.RespondError(c, common.CodeArgumentError, "data_dir is required")
			return
		}
		common.RespondError(c, common.CodeArgumentError, "invalid request body: "+err.Error())
		return
	}

	clean, err := desktopruntime.ValidateDataDir(req.DataDir)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}
	endpoints := bootstrap.GetDesktopEndpoints()
	if endpoints.SettingsFile == "" {
		common.RespondError(c, common.CodeServerError, "the desktop settings file is not configured")
		return
	}
	if err := desktopruntime.SaveDesktopSettings(endpoints.SettingsFile, desktopruntime.DesktopSettings{DataDir: clean}); err != nil {
		common.RespondError(c, common.CodeServerError, "save the desktop settings: "+err.Error())
		return
	}

	common.RespondSuccess(c, gin.H{
		"data_dir":         clean,
		"saved_data_dir":   clean,
		"settings_file":    endpoints.SettingsFile,
		"restart_required": true,
	}, "")
}
