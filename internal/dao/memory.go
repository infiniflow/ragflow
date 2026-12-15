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

// Package dao implements the data access layer
// This file implements Memory-related database operations
// Consistent with Python memory_service.py
package dao

import (
	"context"
	"fmt"
	"ragflow/internal/entity"
	"strings"

	"gorm.io/gorm"
)

// Memory type bit flags.
//
// Two types, and one pipeline: raw stores the conversation as it arrived, and
// memory_facts compiles it into the hindsight-style fact graph. The former
// semantic/episodic/procedural shapes were one pipeline with three prompt
// sections and no reader that separated them, so they are gone.
const (
	MemoryTypeRaw   = 0b00001 // raw conversation, always stored
	MemoryTypeFacts = 0b10000 // hindsight-style fact graph
)

// MemoryTypeLegacyNotes are the semantic/episodic/procedural bits rows carried
// before the pipelines were collapsed into memory_facts. They are decoded only
// to recognise a row that still needs the backfill; no new row should set them.
const MemoryTypeLegacyNotes = 0b00010 | 0b00100 | 0b01000

// MemoryTypeNeedsFactsBackfill reports a row written under the old pipeline
// bits: it selected a notes pipeline and has no facts bit. Extraction would
// decode it to no compile kind and store nothing.
func MemoryTypeNeedsFactsBackfill(configured int64) bool {
	return configured&int64(MemoryTypeFacts) == 0 && configured&int64(MemoryTypeLegacyNotes) != 0
}

// MemoryTypeMap maps memory type names to bit flags.
var MemoryTypeMap = map[string]int{
	"raw":          MemoryTypeRaw,
	"memory_facts": MemoryTypeFacts,
}

// CalculateMemoryType converts memory type names array to bit flags integer
//
// Parameters:
//   - memoryTypeNames: Memory type names array
//
// Returns:
//   - int64: Bit flags integer
//
// Example:
//
//	CalculateMemoryType([]string{"raw", "memory_facts"}) returns 17 (0b10001)
func CalculateMemoryType(memoryTypeNames []string) int64 {
	memoryType := 0
	for _, name := range memoryTypeNames {
		lowerName := strings.ToLower(name)
		if mt, ok := MemoryTypeMap[lowerName]; ok {
			memoryType |= mt
		}
	}
	return int64(memoryType)
}

// GetMemoryTypeHuman converts memory type bit flags to human-readable names
//
// Parameters:
//   - memoryType: Bit flags integer representing memory types
//
// Returns:
//   - []string: Array of human-readable memory type names
//
// Example:
//
//	GetMemoryTypeHuman(17) returns ["raw", "memory_facts"]
func GetMemoryTypeHuman(memoryType int64) []string {
	var result []string
	if memoryType&int64(MemoryTypeRaw) != 0 {
		result = append(result, "raw")
	}
	if memoryType&int64(MemoryTypeFacts) != 0 {
		result = append(result, "memory_facts")
	}
	return result
}

// MemoryTypeNames returns every memory type name in canonical bit-flag order.
func MemoryTypeNames() []string {
	return GetMemoryTypeHuman(MemoryTypeRaw | MemoryTypeFacts)
}

// MemoryDAO handles all Memory-related database operations
type MemoryDAO struct{}

// NewMemoryDAO creates a new MemoryDAO instance
//
// Returns:
//   - *MemoryDAO: Initialized DAO instance
func NewMemoryDAO() *MemoryDAO {
	return &MemoryDAO{}
}

// Create inserts a new memory record into the database
//
// Parameters:
//   - memory: Memory model pointer
//
// Returns:
//   - error: Database operation error
func (dao *MemoryDAO) Create(ctx context.Context, db *gorm.DB, memory *entity.Memory) error {
	return db.WithContext(ctx).Create(memory).Error
}

// GetByID retrieves a memory record by ID from database
//
// Parameters:
//   - id: Memory ID
//
// Returns:
//   - *model.Memory: Memory model pointer
//   - error: Database operation error
func (dao *MemoryDAO) GetByID(ctx context.Context, db *gorm.DB, id string) (*entity.Memory, error) {
	return dao.GetByIDWithContext(ctx, db, id)
}

// GetByIDWithContext retrieves a memory record by ID from database with context.
func (dao *MemoryDAO) GetByIDWithContext(ctx context.Context, db *gorm.DB, id string) (*entity.Memory, error) {
	var memory entity.Memory
	err := db.WithContext(ctx).Take(&memory, "id = ?", id).Error
	if err != nil {
		return nil, err
	}
	return &memory, nil
}

// GetByTenantID retrieves all memories for a tenant
//
// Parameters:
//   - tenantID: Tenant ID
//
// Returns:
//   - []*model.Memory: Memory model pointer array
//   - error: Database operation error
func (dao *MemoryDAO) GetByTenantID(ctx context.Context, db *gorm.DB, tenantID string) ([]*entity.Memory, error) {
	var memories []*entity.Memory
	err := db.WithContext(ctx).Where("tenant_id = ?", tenantID).Find(&memories).Error
	return memories, err
}

// GetByNameAndTenant checks if memory exists by name and tenant ID
// Used for duplicate name deduplication
//
// Parameters:
//   - name: Memory name
//   - tenantID: Tenant ID
//
// Returns:
//   - []*model.Memory: Matching memory list (for existence check)
//   - error: Database operation error
func (dao *MemoryDAO) GetByNameAndTenant(ctx context.Context, db *gorm.DB, name string, tenantID string) ([]*entity.Memory, error) {
	var memories []*entity.Memory
	err := db.WithContext(ctx).Where("LOWER(name) = LOWER(?) AND tenant_id = ?", name, tenantID).Find(&memories).Error
	return memories, err
}

// GetByIDs retrieves memories by multiple IDs
//
// Parameters:
//   - ids: Memory ID list
//
// Returns:
//   - []*model.Memory: Memory model pointer array
//   - error: Database operation error
func (dao *MemoryDAO) GetByIDs(ctx context.Context, db *gorm.DB, ids []string) ([]*entity.Memory, error) {
	var memories []*entity.Memory
	err := db.WithContext(ctx).Where("id IN ?", ids).Find(&memories).Error
	return memories, err
}

// UpdateByID updates a memory by ID
// Supports partial updates - only updates passed fields
// Automatically handles field type conversions
//
// Parameters:
//   - id: Memory ID
//   - updates: Fields to update map
//
// Returns:
//   - error: Database operation error
//
// Field type handling:
//   - memory_type: []string converts to bit flags integer
//   - temperature: string converts to float64
//   - name: Uses string value directly
//   - permissions, forgetting_policy: Uses string value directly
//
// Example:
//
//	updates := map[string]interface{}{"name": "NewName", "memory_type": []string{"memory_facts"}}
//	err := dao.UpdateByID("memory123", updates)
func (dao *MemoryDAO) UpdateByID(ctx context.Context, db *gorm.DB, id string, updates map[string]interface{}) error {
	if updates == nil || len(updates) == 0 {
		return nil
	}

	for key, value := range updates {
		switch key {
		case "memory_type":
			if types, ok := value.([]string); ok {
				updates[key] = CalculateMemoryType(types)
			}
		case "temperature":
			if tempStr, ok := value.(string); ok {
				var temp float64
				fmt.Sscanf(tempStr, "%f", &temp)
				updates[key] = temp
			}
		}
	}

	return db.WithContext(ctx).Model(&entity.Memory{}).Where("id = ?", id).Updates(updates).Error
}

// DeleteByID deletes a memory by ID
//
// Parameters:
//   - id: Memory ID
//
// Returns:
//   - error: Database operation error
//
// Example:
//
//	err := dao.DeleteByID("memory123")
func (dao *MemoryDAO) DeleteByID(ctx context.Context, db *gorm.DB, id string) error {
	return db.WithContext(ctx).Where("id = ?", id).Delete(&entity.Memory{}).Error
}

// GetWithOwnerNameByID retrieves a memory with owner name by ID
// Joins with User table to get owner's nickname
//
// Parameters:
//   - id: Memory ID
//
// Returns:
//   - *model.MemoryListItem: Memory detail with owner name populated
//   - error: Database operation error
//
// Example:
//
//	memory, err := dao.GetWithOwnerNameByID("memory123")
func (dao *MemoryDAO) GetWithOwnerNameByID(ctx context.Context, db *gorm.DB, id string) (*entity.MemoryListItem, error) {
	querySQL := `
		SELECT m.id, m.name, m.avatar, m.user_id, m.tenant_id, m.memory_type,
			m.storage_type, m.embd_id, m.tenant_embd_id, m.llm_id, m.tenant_llm_id,
			m.decision_id, m.tenant_decision_id, m.rerank_id, m.tenant_rerank_id,
			m.permissions, m.description, m.memory_size, m.forgetting_policy,
			m.temperature, m.system_prompt, m.user_prompt, m.create_time, m.create_date,
			m.update_time, m.update_date,
			u.nickname as owner_name
		FROM memory m
		LEFT JOIN user u ON COALESCE(NULLIF(m.user_id, ''), m.tenant_id) = u.id
		WHERE m.id = ?
	`

	var rawResult struct {
		entity.Memory
		OwnerName *string `gorm:"column:owner_name"`
	}

	result := db.WithContext(ctx).Raw(querySQL, id).Scan(&rawResult)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}

	return &entity.MemoryListItem{
		Memory:    rawResult.Memory,
		OwnerName: rawResult.OwnerName,
	}, nil
}

// ListByQuery applies memory filters before counting and paginating.
func (dao *MemoryDAO) ListByQuery(query *gorm.DB, ownerIDs, memoryTypes []string, storageType, keywords string, page, pageSize int) ([]*entity.MemoryListItem, int64, error) {
	if len(ownerIDs) > 0 {
		query = query.Where("(memory.user_id IN ? OR (memory.user_id = '' AND memory.tenant_id IN ?))", ownerIDs, ownerIDs)
	}
	if len(memoryTypes) > 0 {
		query = query.Where("(memory.memory_type & ?) > 0", CalculateMemoryType(memoryTypes))
	}
	if storageType != "" {
		query = query.Where("memory.storage_type = ?", storageType)
	}
	if keywords != "" {
		query = query.Where("memory.name LIKE ?", "%"+keywords+"%")
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	query = query.Select(`memory.id, memory.name, memory.avatar, memory.user_id, memory.tenant_id, memory.memory_type,
			memory.storage_type, memory.embd_id, memory.tenant_embd_id, memory.llm_id, memory.tenant_llm_id,
			memory.decision_id, memory.tenant_decision_id, memory.rerank_id, memory.tenant_rerank_id,
			memory.permissions, memory.description, memory.memory_size, memory.forgetting_policy,
			memory.temperature, memory.system_prompt, memory.user_prompt, memory.create_time, memory.create_date,
			memory.update_time, memory.update_date, owner.nickname AS owner_name`).
		Joins("LEFT JOIN user AS owner ON memory.user_id = owner.id").
		Order("memory.create_time DESC")
	if pageSize > 0 {
		query = query.Limit(pageSize).Offset((page - 1) * pageSize)
	}

	memories := make([]*entity.MemoryListItem, 0)
	if err := query.Scan(&memories).Error; err != nil {
		return nil, 0, err
	}
	return memories, total, nil
}
