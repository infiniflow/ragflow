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

package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/permission"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// withModelDeletion checks the entire selection before mutating any member.
func withModelDeletion(ctx context.Context, db *gorm.DB, tenantID string, scope func(*gorm.DB) *gorm.DB, remove func(*gorm.DB) error) (common.ErrorCode, error) {
	code := common.CodeServerError
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var ids []string
		lock := clause.Locking{Strength: "UPDATE"}
		if err := tx.Model(&entity.TenantModel{}).Scopes(scope).Clauses(lock).Order("id").Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) > 0 {
			var datasets []entity.Knowledgebase
			if err := tx.Select("id", "name").Clauses(lock).
				Where("tenant_id = ? AND status = ?", tenantID, string(entity.StatusValid)).
				Where("(embd_id IN ? OR tenant_embd_id IN ?)", ids, ids).
				Order("id").Find(&datasets).Error; err != nil {
				return err
			}
			if len(datasets) > 0 {
				code = common.CodeDataError
				return embeddingInUseError(ctx, tx, datasets)
			}
		}
		return remove(tx)
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return common.CodeNotFound, err
	}
	if err != nil {
		return code, err
	}
	return common.CodeSuccess, nil
}

func embeddingInUseError(ctx context.Context, tx *gorm.DB, datasets []entity.Knowledgebase) error {
	refs := make([]permission.ResourceRef, 0, len(datasets))
	byID := make(map[string]string, len(datasets))
	for _, dataset := range datasets {
		refs = append(refs, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: dataset.ID})
		byID[dataset.ID] = dataset.Name
	}
	visible, err := permission.NewDatabaseChecker(tx).FilterResources(ctx, refs, permission.OperationRead)
	var names []string
	if err == nil {
		for _, ref := range visible {
			names = append(names, byID[ref.ID])
		}
	}
	msg := "cannot remove an embedding model used by knowledge bases"
	if len(names) > 0 {
		msg += ": " + strings.Join(names, ", ")
	}
	return fmt.Errorf("%s. Reassign the embedding model first", msg)
}
