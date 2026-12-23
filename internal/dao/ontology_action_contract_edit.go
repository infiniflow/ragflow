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

package dao

import (
	"context"

	"gorm.io/gorm"

	"ragflow/internal/entity"
)

// OntologyActionContractEditDAO persists the history of manual contract edits.
type OntologyActionContractEditDAO struct{}

// NewOntologyActionContractEditDAO creates the history DAO.
func NewOntologyActionContractEditDAO() *OntologyActionContractEditDAO {
	return &OntologyActionContractEditDAO{}
}

// Create appends one edit record.
func (dao *OntologyActionContractEditDAO) Create(ctx context.Context, db *gorm.DB, row *entity.OntologyActionContractEdit) error {
	return db.WithContext(ctx).Create(row).Error
}

// ListByAction returns the newest edits of one action, paged.
//
// It is keyed by the action name rather than the row id: the id changes on every
// recompile, and the history of "what may this action do" outlives one compiled
// row. The name is what an operator bound and what a question refers to.
func (dao *OntologyActionContractEditDAO) ListByAction(
	ctx context.Context, db *gorm.DB, tenantID, templateID, actionName string, offset, limit int,
) ([]entity.OntologyActionContractEdit, int64, error) {
	query := db.WithContext(ctx).Model(&entity.OntologyActionContractEdit{}).
		Where("tenant_id = ? AND template_id = ? AND action_name = ?", tenantID, templateID, actionName)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := []entity.OntologyActionContractEdit{}
	err := query.Order("create_time DESC").Offset(offset).Limit(limit).Find(&rows).Error
	return rows, total, err
}
