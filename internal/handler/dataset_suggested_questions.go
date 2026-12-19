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
	"strconv"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
)

// SuggestQuestions handles GET /api/v1/datasets/:dataset_id/suggested_questions.
func (h *DatasetsHandler) SuggestQuestions(c *gin.Context) {
	if _, code, message := GetUser(c); code != common.CodeSuccess {
		common.RespondError(c, code, message)
		return
	}
	limit := 5
	if raw, present := c.GetQuery("limit"); present {
		var err error
		limit, err = strconv.Atoi(raw)
		if err != nil {
			common.RespondError(c, common.CodeArgumentError, "limit must be between 1 and 20")
			return
		}
	}
	questions, code, err := h.datasetsService.SuggestQuestions(c.Request.Context(), c.Param("dataset_id"), limit)
	if err != nil {
		if code == common.CodeServerError {
			common.Error("Failed to suggest dataset questions", err)
			common.RespondError(c, code, common.CodeServerError.Message())
			return
		}
		common.RespondError(c, code, err.Error())
		return
	}
	common.RespondSuccessList(c, questions, "success")
}
