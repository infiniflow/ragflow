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

package router

import (
	"github.com/gin-gonic/gin"

	"ragflow/internal/handler"
)

// registerLocalSourceRoutes mounts the local folder source the desktop build
// owns. The deployed build does not mount these routes at all (see
// local_source_default.go), so a server never exposes an endpoint that could
// only ever fail.
func registerLocalSourceRoutes(v1 *gin.RouterGroup, datasets *gin.RouterGroup) {
	h := handler.NewLocalSourceHandler()
	datasets.POST("/:dataset_id/local-source", h.Create)
	datasets.GET("/:dataset_id/local-source", h.Get)
	datasets.PUT("/:dataset_id/local-source", h.Update)
	datasets.POST("/:dataset_id/local-source/scan", h.Scan)
	datasets.POST("/:dataset_id/local-source/rebuild", h.Rebuild)
	datasets.DELETE("/:dataset_id/local-source", h.Delete)

	// Pre-index folder preview: same walk/ignore/sniff rules, no writes.
	v1.POST("/system/local-source/preview", h.Preview)

	// The native folder dialog runs in this process, on the machine that owns
	// the disk. It is a system route rather than a dataset one because the
	// caller needs a path before a dataset exists.
	v1.POST("/system/pick-folder", handler.PickFolder)
	// The same choice without a window, for the sessions that cannot draw the
	// dialog (a sidecar started from a service window station, a headless
	// host): the page walks the directories this process can read.
	v1.GET("/system/browse-folders", handler.BrowseFolders)
	// The working directory is this build's own setting: the routes live here
	// so the deployed server has neither the endpoint nor the concept.
	settings := handler.NewDesktopSettingsHandler()
	v1.GET("/system/desktop-settings", settings.Get)
	v1.PUT("/system/desktop-settings", settings.Update)

	// The window shell asks for a graceful shutdown (checkpoint + flush) over
	// loopback HTTP before falling back to signals or SIGKILL.
	v1.POST("/system/desktop-shutdown", handler.ShutdownDesktop)
}
