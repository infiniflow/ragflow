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
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/service"

	"github.com/gin-gonic/gin"
)

// ListRecentApps returns the caller's most recently updated apps.
func ListRecentApps(c *gin.Context) {
	apps, err := service.ListRecentApps(c.Request.Context(), dao.DB)
	if err != nil {
		if !respondPermissionErrorIf(c, err, false) {
			common.Error("Failed to list recent apps", err)
			common.RespondError(c, common.CodeServerError, "Failed to list recent apps")
		}
		return
	}
	common.RespondSuccessList(c, apps, "success")
}
