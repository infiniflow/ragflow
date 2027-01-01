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

package dataset

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/types"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"

	"gorm.io/gorm"
)

const suggestedQuestionChunkLimit = 100

// SuggestQuestions returns starter questions from the dataset's searchable chunks.
func (d *DatasetService) SuggestQuestions(ctx context.Context, datasetID string, limit int) ([]string, common.ErrorCode, error) {
	if limit < 1 || limit > 20 {
		return nil, common.CodeArgumentError, errors.New("limit must be between 1 and 20")
	}
	datasetID, err := normalizeDatasetID(datasetID)
	if err != nil {
		code, hidden := permissionresponse.NormalizeHidden(permission.ErrResourceNotFound)
		return nil, code, hidden
	}
	checker := permission.NewDatabaseChecker(dao.DB)
	if err := checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, permission.OperationUse); err != nil {
		code, hidden := permissionresponse.NormalizeHidden(err)
		return nil, code, hidden
	}
	kb, err := d.kbDAO.GetByID(ctx, dao.DB, datasetID)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && kb == nil) {
		code, hidden := permissionresponse.NormalizeHidden(permission.ErrResourceNotFound)
		return nil, code, hidden
	}
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("load dataset for suggested questions: %w", err)
	}
	if d.docEngine == nil {
		return nil, common.CodeServerError, errors.New("document engine is not initialized")
	}

	questions := make([]string, 0, limit)
	result, err := d.docEngine.Search(ctx, &types.SearchRequest{
		IndexNames:   []string{"ragflow_" + kb.TenantID},
		KbIDs:        []string{kb.ID},
		SelectFields: []string{"question_kwd"},
		Filter:       map[string]interface{}{"available_int": 1, "exists": "question_kwd"},
		OrderBy:      (&types.OrderByExpr{}).Asc("id"),
		Limit:        suggestedQuestionChunkLimit,
	})
	if errors.Is(err, types.ErrIndexNotFound) {
		return questions, common.CodeSuccess, nil
	}
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("search chunks for suggested questions: %w", err)
	}
	if result == nil {
		return questions, common.CodeSuccess, nil
	}
	seen := make(map[string]struct{}, limit)
	for _, chunk := range result.Chunks {
		for _, question := range datasetStringSlice(chunk["question_kwd"]) {
			question = strings.TrimSpace(question)
			if _, exists := seen[question]; question == "" || exists {
				continue
			}
			seen[question] = struct{}{}
			questions = append(questions, question)
			if len(questions) == limit {
				return questions, common.CodeSuccess, nil
			}
		}
	}
	return questions, common.CodeSuccess, nil
}
