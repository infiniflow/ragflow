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
	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	desktopruntime "ragflow/internal/server/desktop"
)

// ShutdownDesktop gracefully stops the desktop sidecar (the same context
// cancellation as SIGTERM, so Infinity checkpoints and stores flush). It exists
// only in the desktop build and requires a loopback peer and verified loopback
// Host/Origin headers.
func ShutdownDesktop(c *gin.Context) {
	if !hostLocalOnly(c) {
		return
	}
	if verified, ok := c.Get("desktop_loopback_verified"); !ok || verified != true {
		common.RespondError(c, common.CodeForbidden, "desktop shutdown requires a verified loopback request")
		return
	}
	if !desktopruntime.TriggerDesktopShutdown() {
		common.RespondError(c, common.CodeServerError, "desktop shutdown is not available in this process")
		return
	}
	common.RespondSuccess(c, gin.H{"stopping": true}, "")
}
