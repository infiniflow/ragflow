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
	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/permission"
)

func requireRoleAction(c *gin.Context, feature permission.Feature, action permission.Action) bool {
	if err := permission.NewDatabaseChecker(dao.DB).CheckFeature(c.Request.Context(), feature, action); err != nil {
		if !respondPermissionErrorIf(c, err, true) {
			common.RespondError(c, common.CodeServerError, err.Error())
		}
		return false
	}
	return true
}
