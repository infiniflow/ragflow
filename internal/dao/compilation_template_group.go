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
	"errors"
	"ragflow/internal/entity"

	"gorm.io/gorm"
)

// CompilationTemplateGroupDAO is the data-access object for compilation template
// groups.
type CompilationTemplateGroupDAO struct{}

// NewCompilationTemplateGroupDAO creates a compilation template group DAO.
func NewCompilationTemplateGroupDAO() *CompilationTemplateGroupDAO {
	return &CompilationTemplateGroupDAO{}
}

// ListSaved returns a user's valid groups in a tenant with optional keyword/scope
// filtering and ordering. Built-in template definitions are not persisted as
// a group and therefore never appear here.
func (dao *CompilationTemplateGroupDAO) ListSaved(ctx context.Context, db *gorm.DB, tenantID, userID, keywords, scope string, terms []OrderTerm) ([]*entity.CompilationTemplateGroup, error) {
	q := savedCompilationGroupQuery(ctx, db, tenantID, userID, keywords, scope)
	var groups []*entity.CompilationTemplateGroup
	if err := q.Order(compilationTemplateGroupOrderClause(terms)).Find(&groups).Error; err != nil {
		return nil, err
	}
	return groups, nil
}

// ListTenantSaved returns valid groups in a tenant without filtering by their creator.
func (dao *CompilationTemplateGroupDAO) ListTenantSaved(ctx context.Context, db *gorm.DB, tenantID, keywords, scope string, terms []OrderTerm) ([]*entity.CompilationTemplateGroup, error) {
	q := db.WithContext(ctx).Model(&entity.CompilationTemplateGroup{}).
		Where("tenant_id = ? AND status = ?", tenantID, string(entity.StatusValid))
	if keywords != "" {
		q = q.Where("name LIKE ?", "%"+keywords+"%")
	}
	if scope != "" {
		q = q.Where("scope = ?", scope)
	}
	var groups []*entity.CompilationTemplateGroup
	if err := q.Order(compilationTemplateGroupOrderClause(terms)).Find(&groups).Error; err != nil {
		return nil, err
	}
	return groups, nil
}

// ListSavedPage returns a page of saved groups and their full matching count.
func (dao *CompilationTemplateGroupDAO) ListSavedPage(ctx context.Context, db *gorm.DB, tenantID, userID, keywords string, terms []OrderTerm, page, pageSize int) ([]*entity.CompilationTemplateGroup, int64, error) {
	query := savedCompilationGroupQuery(ctx, db, tenantID, userID, keywords, "")
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if total == 0 || page > 0 && pageSize > 0 && int64(page-1) > (total-1)/int64(pageSize) {
		return nil, total, nil
	}
	if page > 0 && pageSize > 0 {
		query = query.Offset((page - 1) * pageSize).Limit(pageSize)
	}
	var groups []*entity.CompilationTemplateGroup
	err := query.Order(compilationTemplateGroupOrderClause(terms)).Order("id ASC").Find(&groups).Error
	return groups, total, err
}

// ListSavedByIDs loads the selected groups within the caller's tenant and ownership boundary.
func (dao *CompilationTemplateGroupDAO) ListSavedByIDs(ctx context.Context, db *gorm.DB, tenantID, userID string, ids []string) ([]*entity.CompilationTemplateGroup, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var groups []*entity.CompilationTemplateGroup
	err := savedCompilationGroupQuery(ctx, db, tenantID, userID, "", "").Where("id IN ?", ids).Find(&groups).Error
	return groups, err
}

func savedCompilationGroupQuery(ctx context.Context, db *gorm.DB, tenantID, userID, keywords, scope string) *gorm.DB {
	q := db.WithContext(ctx).Model(&entity.CompilationTemplateGroup{}).
		Where("tenant_id = ? AND user_id = ? AND status = ?", tenantID, userID, string(entity.StatusValid))
	if keywords != "" {
		q = q.Where("name LIKE ?", "%"+keywords+"%")
	}
	if scope != "" {
		q = q.Where("scope = ?", scope)
	}
	return q
}

// CountSavedByTenantAndUser counts a user's valid groups in a tenant.
func (dao *CompilationTemplateGroupDAO) CountSavedByTenantAndUser(ctx context.Context, db *gorm.DB, tenantID, userID string) (int64, error) {
	var count int64
	err := db.WithContext(ctx).Model(&entity.CompilationTemplateGroup{}).
		Where("tenant_id = ? AND user_id = ? AND status = ?", tenantID, userID, string(entity.StatusValid)).
		Count(&count).Error
	return count, err
}

// GetSaved returns a single valid group for the tenant, or nil.
func (dao *CompilationTemplateGroupDAO) GetSaved(ctx context.Context, db *gorm.DB, tenantID, groupID string) (*entity.CompilationTemplateGroup, error) {
	var g entity.CompilationTemplateGroup
	err := db.WithContext(ctx).
		Where("tenant_id = ? AND id = ? AND status = ?",
			tenantID, groupID, string(entity.StatusValid)).
		First(&g).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &g, nil
}

// NameExists reports whether a valid group with the given name exists for the
// tenant, excluding excludeID. Mirrors Python name_exists().
func (dao *CompilationTemplateGroupDAO) NameExists(ctx context.Context, db *gorm.DB, tenantID, name, excludeID string) (bool, error) {
	q := db.WithContext(ctx).Model(&entity.CompilationTemplateGroup{}).
		Where("tenant_id = ? AND LOWER(name) = LOWER(?) AND status = ?", tenantID, name, string(entity.StatusValid))
	if excludeID != "" {
		q = q.Where("id <> ?", excludeID)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// Create inserts a new group row.
func (dao *CompilationTemplateGroupDAO) Create(ctx context.Context, db *gorm.DB, g *entity.CompilationTemplateGroup) error {
	return db.WithContext(ctx).Create(g).Error
}

// UpdateFields persists the supplied columns for the group with the given id.
func (dao *CompilationTemplateGroupDAO) UpdateFields(ctx context.Context, db *gorm.DB, id string, m map[string]interface{}) error {
	return db.WithContext(ctx).Model(&entity.CompilationTemplateGroup{}).
		Where("id = ?", id).Updates(m).Error
}

// Delete soft-deletes a valid group, mirroring Python delete_group().
func (dao *CompilationTemplateGroupDAO) Delete(ctx context.Context, db *gorm.DB, tenantID, groupID string) error {
	return db.WithContext(ctx).Model(&entity.CompilationTemplateGroup{}).
		Where("id = ? AND tenant_id = ? AND status = ?", groupID, tenantID, string(entity.StatusValid)).
		Update("status", string(entity.StatusInvalid)).Error
}
