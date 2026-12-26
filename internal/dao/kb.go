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
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
	"ragflow/internal/common"
	"ragflow/internal/dao/transaction"
	"ragflow/internal/entity"
	"ragflow/internal/permission"

	"strconv"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// GetTenantIDByKBID is a convenience function that retrieves the tenant ID
// for a given knowledge base ID. It is a package-level helper so both the
// service and engine layers can use it without circular imports.
func GetTenantIDByKBID(ctx context.Context, db *gorm.DB, kbID string) (string, error) {
	kbDAO := NewKnowledgebaseDAO()
	kb, err := kbDAO.GetByID(ctx, db, kbID)
	if err != nil {
		return "", fmt.Errorf("dataset not found: %w", err)
	}
	return kb.TenantID, nil
}

// TenantKBIDs groups knowledge bases stored in the same tenant index/table.
type TenantKBIDs struct {
	TenantID string
	KBIDs    []string
}

// GroupKBIDsByTenant resolves the requested knowledge bases and preserves
// first-seen tenant order. Datasets that no longer exist are skipped: a scope is
// only unusable when the lookup itself fails.
func GroupKBIDsByTenant(ctx context.Context, db *gorm.DB, kbIDs []string) ([]TenantKBIDs, error) {
	if len(kbIDs) == 0 {
		return nil, nil
	}
	kbIDs = common.Deduplicate(kbIDs)
	kbs, err := NewKnowledgebaseDAO().GetByIDs(ctx, db, kbIDs)
	if err != nil {
		return nil, err
	}
	tenants := make(map[string]string, len(kbs))
	for _, kb := range kbs {
		tenants[kb.ID] = kb.TenantID
	}
	groups := make([]TenantKBIDs, 0)
	positions := make(map[string]int)
	missing := make([]string, 0)
	for _, kbID := range kbIDs {
		tenantID, ok := tenants[kbID]
		if !ok || tenantID == "" {
			missing = append(missing, kbID)
			continue
		}
		pos, ok := positions[tenantID]
		if !ok {
			pos = len(groups)
			positions[tenantID] = pos
			groups = append(groups, TenantKBIDs{TenantID: tenantID})
		}
		groups[pos].KBIDs = append(groups[pos].KBIDs, kbID)
	}
	if len(missing) > 0 {
		common.WarnCtx(ctx, "dao: skipping datasets that no longer exist",
			zap.Strings("dataset_ids", missing))
	}
	return groups, nil
}

// KnowledgebaseDAO knowledge base data access object
type KnowledgebaseDAO struct{}

// IsNotFoundErr returns true if the error indicates a record not found
func IsNotFoundErr(err error) bool {
	return errors.Is(err, gorm.ErrRecordNotFound)
}

// IsDuplicateKeyErr returns true if the error is a unique-constraint violation.
func IsDuplicateKeyErr(err error) bool {
	return errors.Is(err, gorm.ErrDuplicatedKey)
}

// NewKnowledgebaseDAO create knowledge base DAO
func NewKnowledgebaseDAO() *KnowledgebaseDAO {
	return &KnowledgebaseDAO{}
}

// EmbeddingBaseName resolves the tenant_model reference of one knowledge base
// to the bare model name (e.g. "BAAI/bge-m3") used to decide whether datasets
// can be selected and searched together. Which column carries the reference is
// a business rule answered by transaction.EmbeddingModelRef; what remains here
// is the read itself, once per call, so callers resolving a batch of datasets
// memoize through transaction.EmbeddingBaseNameResolver. An id that no longer
// resolves returns an empty name; the resolver applies the dataset fallback.
func (dao *KnowledgebaseDAO) EmbeddingBaseName(ctx context.Context, db *gorm.DB, kb *entity.Knowledgebase) string {
	id, raw := transaction.EmbeddingModelRef(kb)
	if id == "" {
		return common.BaseModelName(raw)
	}
	if db != nil {
		if model, err := NewTenantModelDAO().GetByID(ctx, db, id); err == nil && model != nil {
			if base := strings.TrimSpace(model.ModelName); base != "" {
				return base
			}
		}
	}
	return ""
}

// Create creates a new knowledge base record.
//
// The dataset's compilation model references are derived from parser_config in
// the same transaction. Every write of that column goes through this DAO, so
// keeping the references here is what makes them impossible to forget: the
// model library's "how many datasets does this affect" is either derived from
// the config just written or the two disagree.
func (dao *KnowledgebaseDAO) Create(ctx context.Context, db *gorm.DB, kb *entity.Knowledgebase) error {
	if kb.UserID == "" {
		kb.UserID = kb.CreatedBy
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(kb).Error; err != nil {
			return err
		}
		return ReplaceDatasetModelRefs(ctx, tx, kb.ID, kb.TenantID, kb.ParserConfig)
	})
}

// Update updates a knowledge base record.
func (dao *KnowledgebaseDAO) Update(ctx context.Context, db *gorm.DB, kb *entity.Knowledgebase) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(kb).Error; err != nil {
			return err
		}
		return ReplaceDatasetModelRefs(ctx, tx, kb.ID, kb.TenantID, kb.ParserConfig)
	})
}

// UpdateByID updates a knowledge base by ID with the given fields.
//
// A write that carries parser_config also re-derives the dataset's model
// references, because that is the only place the two are guaranteed to move
// together.
func (dao *KnowledgebaseDAO) UpdateByID(ctx context.Context, db *gorm.DB, id string, updates map[string]interface{}) error {
	config, writesConfig := updates["parser_config"]
	if !writesConfig {
		return db.WithContext(ctx).Model(&entity.Knowledgebase{}).Where("id = ?", id).Updates(updates).Error
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&entity.Knowledgebase{}).Where("id = ?", id).Updates(updates).Error; err != nil {
			return err
		}
		var row struct {
			TenantID string `gorm:"column:tenant_id"`
		}
		if err := tx.Model(&entity.Knowledgebase{}).Select("tenant_id").Where("id = ?", id).Take(&row).Error; err != nil {
			return err
		}
		return ReplaceDatasetModelRefs(ctx, tx, id, row.TenantID, config)
	})
}

// GetByID retrieves a knowledge base by ID
func (dao *KnowledgebaseDAO) GetByID(ctx context.Context, db *gorm.DB, id string) (*entity.Knowledgebase, error) {
	var kb entity.Knowledgebase
	err := db.WithContext(ctx).Where("id = ? AND status = ?", id, string(entity.StatusValid)).First(&kb).Error
	if err != nil {
		return nil, err
	}
	return &kb, nil
}

// GetByIDAndTenantID retrieves a knowledge base by ID and tenant ID
func (dao *KnowledgebaseDAO) GetByIDAndTenantID(ctx context.Context, db *gorm.DB, id, tenantID string) (*entity.Knowledgebase, error) {
	var kb entity.Knowledgebase
	err := db.WithContext(ctx).Where("id = ? AND tenant_id = ? AND status = ?", id, tenantID, string(entity.StatusValid)).First(&kb).Error
	if err != nil {
		return nil, err
	}
	return &kb, nil
}

// GetByIDs retrieves multiple knowledge bases by IDs
func (dao *KnowledgebaseDAO) GetByIDs(ctx context.Context, db *gorm.DB, ids []string) ([]*entity.Knowledgebase, error) {
	var kbs []*entity.Knowledgebase
	err := db.WithContext(ctx).Where("id IN ? AND status = ?", ids, string(entity.StatusValid)).Find(&kbs).Error
	return kbs, err
}

// GetByName retrieves a knowledge base by name and tenant ID
func (dao *KnowledgebaseDAO) GetByName(ctx context.Context, db *gorm.DB, name, tenantID string) (*entity.Knowledgebase, error) {
	var kb entity.Knowledgebase
	err := db.WithContext(ctx).Where("LOWER(name) = LOWER(?) AND tenant_id = ? AND status = ?", name, tenantID, string(entity.StatusValid)).First(&kb).Error
	if err != nil {
		return nil, err
	}
	return &kb, nil
}

// NameExists reports whether a valid knowledge base with the given name
// already exists for the tenant, comparing names case-insensitively.
func (dao *KnowledgebaseDAO) NameExists(ctx context.Context, db *gorm.DB, tenantID, name string) (bool, error) {
	var count int64
	err := db.WithContext(ctx).Model(&entity.Knowledgebase{}).
		Where("LOWER(name) = LOWER(?) AND tenant_id = ? AND status = ?", name, tenantID, string(entity.StatusValid)).
		Count(&count).Error
	return count > 0, err
}

// GetByCreatedBy retrieves knowledge bases created by a specific user
func (dao *KnowledgebaseDAO) GetByCreatedBy(ctx context.Context, db *gorm.DB, createdBy string) ([]*entity.Knowledgebase, error) {
	var kbs []*entity.Knowledgebase
	err := db.WithContext(ctx).Where("created_by = ? AND status = ?", createdBy, string(entity.StatusValid)).Find(&kbs).Error
	return kbs, err
}

// Query retrieves knowledge bases with filters
func (dao *KnowledgebaseDAO) Query(ctx context.Context, db *gorm.DB, filters map[string]interface{}) ([]*entity.Knowledgebase, error) {
	var kbs []*entity.Knowledgebase
	query := db.WithContext(ctx).Where("status = ?", string(entity.StatusValid))

	for key, value := range filters {
		if value != nil && value != "" {
			query = query.Where(key+" = ?", value)
		}
	}

	err := query.Find(&kbs).Error
	return kbs, err
}

// QueryOne retrieves a single knowledge base with filters
func (dao *KnowledgebaseDAO) QueryOne(ctx context.Context, db *gorm.DB, filters map[string]interface{}) (*entity.Knowledgebase, error) {
	var kb entity.Knowledgebase
	query := db.WithContext(ctx).Where("status = ?", string(entity.StatusValid))

	for key, value := range filters {
		if value != nil && value != "" {
			query = query.Where(key+" = ?", value)
		}
	}

	err := query.First(&kb).Error
	if err != nil {
		return nil, err
	}
	return &kb, nil
}

// Count returns the count of knowledge bases matching the filters
func (dao *KnowledgebaseDAO) Count(ctx context.Context, db *gorm.DB, filters map[string]interface{}) (int64, error) {
	var count int64
	query := db.WithContext(ctx).Model(&entity.Knowledgebase{}).Where("status = ?", string(entity.StatusValid))

	for key, value := range filters {
		if value != nil && value != "" {
			query = query.Where(key+" = ?", value)
		}
	}

	err := query.Count(&count).Error
	return count, err
}

// ListByResourceIDs retrieves knowledge bases within a permission-filtered ID scope.
func (dao *KnowledgebaseDAO) ListByResourceIDs(ctx context.Context, db *gorm.DB, resourceIDs, ownerIDs []string, pageNumber, itemsPerPage int, terms []OrderTerm, keywords, parserID, name string) ([]*entity.KnowledgebaseListItem, int64, error) {
	if len(resourceIDs) == 0 {
		return []*entity.KnowledgebaseListItem{}, 0, nil
	}
	query := db.WithContext(ctx).Model(&entity.Knowledgebase{}).
		Where("knowledgebase.id IN ?", resourceIDs)
	return dao.ListByQuery(ctx, query, ownerIDs, pageNumber, itemsPerPage, terms, keywords, parserID, name)
}

// SQL TRIM can leave tabs and Unicode spaces in an otherwise blank label.
func datasetOwnerLabel(nickname, teamName, ownerID string) string {
	return cmp.Or(strings.TrimSpace(nickname), strings.TrimSpace(teamName), ownerID)
}

// An owner can have datasets in multiple workspaces. Only use the owner's
// own team for the fallback, and only if the caller has joined it.
func joinDatasetOwner(ctx context.Context, query *gorm.DB) *gorm.DB {
	return query.Joins("LEFT JOIN user AS owner ON knowledgebase.user_id = owner.id").
		Joins(`LEFT JOIN tenant AS owner_team ON owner_team.id = knowledgebase.user_id
			AND owner_team.status = ? AND owner_team.id IN (
				SELECT tenant_id FROM user_tenant WHERE user_id = ? AND status = ?
			)`, string(entity.StatusValid), permission.UserIDFromContext(ctx), entity.TenantMembershipStatusJoined)
}

// ListByQuery lists knowledge bases using an already-scoped base query. The
// caller can apply a permission.QueryScope before calling this method, keeping
// authorization filtering in the same SQL query as count and pagination.
func (dao *KnowledgebaseDAO) ListByQuery(ctx context.Context, query *gorm.DB, ownerIDs []string, pageNumber, itemsPerPage int, terms []OrderTerm, keywords, parserID, name string) ([]*entity.KnowledgebaseListItem, int64, error) {
	if query == nil {
		return nil, 0, errors.New("dataset list query is nil")
	}
	var total int64

	query = query.WithContext(ctx).Where("knowledgebase.status = ?", string(entity.StatusValid))

	if len(ownerIDs) > 0 {
		query = query.Where("knowledgebase.user_id IN ?", ownerIDs)
	}

	if name != "" {
		query = query.Where("knowledgebase.name = ?", name)
	}

	if keywords != "" {
		query = query.Where("LOWER(knowledgebase.name) LIKE ?", "%"+strings.ToLower(keywords)+"%")
	}

	if parserID != "" {
		query = query.Where("knowledgebase.parser_id = ?", parserID)
	}

	// Route the requested terms through knowledgebaseQualifiedOrderClause so a
	// user-supplied query param can never reach Order() verbatim: the helper
	// validates against knowledgebaseOrderableColumns (a closed allowlist) and
	// falls back to "create_time" on a miss.
	// codeql[go/sql-injection] False positive: knowledgebaseQualifiedOrderClause
	query = query.Order(knowledgebaseQualifiedOrderClause(terms))

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// Keep the display-only joins out of the count query.
	query = joinDatasetOwner(ctx, query).
		Select(`knowledgebase.id, knowledgebase.avatar, knowledgebase.user_id, knowledgebase.created_by, knowledgebase.name,
		knowledgebase.language, knowledgebase.description, knowledgebase.tenant_id,
		knowledgebase.permission, knowledgebase.doc_num, knowledgebase.token_num,
		knowledgebase.chunk_num, knowledgebase.similarity_threshold,
		knowledgebase.vector_similarity_weight, knowledgebase.parser_id, knowledgebase.parser_config,
		knowledgebase.pagerank, knowledgebase.embd_id,
		knowledgebase.tenant_embd_id, knowledgebase.pipeline_id, knowledgebase.pipeline_version_id,
		owner.nickname, owner_team.name AS owner_team_name, tenant.avatar as tenant_avatar, knowledgebase.update_time`).
		Joins("LEFT JOIN user AS tenant ON knowledgebase.tenant_id = tenant.id")

	if pageNumber > 0 && itemsPerPage > 0 {
		query = query.Offset((pageNumber - 1) * itemsPerPage).Limit(itemsPerPage)
	}
	var rows []struct {
		entity.KnowledgebaseListItem
		OwnerTeamName string
	}
	if err := query.Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	kbs := make([]*entity.KnowledgebaseListItem, len(rows))
	for i := range rows {
		row := &rows[i]
		row.Nickname = datasetOwnerLabel(row.Nickname, row.OwnerTeamName, row.UserID)
		kbs[i] = &row.KnowledgebaseListItem
	}

	return kbs, total, nil
}

// GetOwnerFilterByQuery groups the datasets matched by query by resource owner.
func (dao *KnowledgebaseDAO) GetOwnerFilterByQuery(ctx context.Context, query *gorm.DB) ([]*entity.DatasetOwnerFilter, error) {
	var rows []struct {
		entity.DatasetOwnerFilter
		OwnerTeamName string
	}
	err := joinDatasetOwner(ctx, query.WithContext(ctx).Model(&entity.Knowledgebase{})).
		Select("knowledgebase.user_id AS id, owner.nickname AS label, owner_team.name AS owner_team_name, COUNT(knowledgebase.id) AS count").
		Where("knowledgebase.status = ?", string(entity.StatusValid)).
		Group("knowledgebase.user_id, owner.nickname, owner_team.name").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	owners := make([]*entity.DatasetOwnerFilter, len(rows))
	for i := range rows {
		row := &rows[i]
		row.Label = datasetOwnerLabel(row.Label, row.OwnerTeamName, row.ID)
		owners[i] = &row.DatasetOwnerFilter
	}
	return owners, nil
}

// GetDetail retrieves detailed knowledge base information with joined pipeline data
// This matches the Python get_detail method
func (dao *KnowledgebaseDAO) GetDetail(ctx context.Context, db *gorm.DB, kbID string) (*entity.KnowledgebaseDetail, error) {
	var detail entity.KnowledgebaseDetail

	err := db.WithContext(ctx).Table("knowledgebase").
		Select(`knowledgebase.id, knowledgebase.embd_id, knowledgebase.avatar, knowledgebase.name,
			knowledgebase.language, knowledgebase.description, knowledgebase.permission,
			knowledgebase.doc_num, knowledgebase.token_num, knowledgebase.chunk_num,
			knowledgebase.parser_id, knowledgebase.pipeline_id,
			user_canvas.title as pipeline_name, user_canvas.avatar as pipeline_avatar,
			knowledgebase.parser_config, knowledgebase.pagerank,
			knowledgebase.graphrag_task_id, knowledgebase.graphrag_task_finish_at,
			knowledgebase.raptor_task_id, knowledgebase.raptor_task_finish_at,
			knowledgebase.mindmap_task_id, knowledgebase.mindmap_task_finish_at,
			knowledgebase.create_time, knowledgebase.update_time`).
		Joins("LEFT JOIN user_canvas ON knowledgebase.pipeline_id = user_canvas.id").
		Where("knowledgebase.id = ? AND knowledgebase.status = ?", kbID, string(entity.StatusValid)).
		Scan(&detail).Error

	if err != nil {
		return nil, err
	}

	return &detail, nil
}

// DuplicateName generates a unique name by appending parentheses if name already exists.
func (dao *KnowledgebaseDAO) DuplicateName(ctx context.Context, db *gorm.DB, name, tenantID string) string {
	const maxRetries = 1000

	currentName := name
	for retries := 0; retries < maxRetries; retries++ {
		var count int64
		err := db.WithContext(ctx).Model(&entity.Knowledgebase{}).
			Where("LOWER(name) = ? AND tenant_id = ? AND status = ?", strings.ToLower(currentName), tenantID, string(entity.StatusValid)).
			Count(&count).Error
		if err != nil || count == 0 {
			return currentName
		}

		suffix := path.Ext(currentName)
		stem := strings.TrimSuffix(currentName, suffix)
		mainPart, counter := splitNameCounter(stem)
		nextCounter := 1
		if counter > 0 {
			nextCounter = counter + 1
		}

		currentName = mainPart + "(" + strconv.Itoa(nextCounter) + ")" + suffix
	}

	return currentName
}

func splitNameCounter(name string) (string, int) {
	if !strings.HasSuffix(name, ")") {
		return name, 0
	}

	leftBracketIndex := strings.LastIndex(name, "(")
	if leftBracketIndex < 0 || leftBracketIndex >= len(name)-1 {
		return name, 0
	}

	counterValue := name[leftBracketIndex+1 : len(name)-1]
	counter, err := strconv.Atoi(counterValue)
	if err != nil {
		return name, 0
	}

	return strings.TrimRight(name[:leftBracketIndex], " "), counter
}

// AtomicIncreaseDocNumByID atomically increments the document count
// This matches the Python atomic_increase_doc_num_by_id method
func (dao *KnowledgebaseDAO) AtomicIncreaseDocNumByID(ctx context.Context, db *gorm.DB, kbID string) error {
	return db.WithContext(ctx).Model(&entity.Knowledgebase{}).
		Where("id = ?", kbID).
		Updates(map[string]interface{}{
			"doc_num": db.Raw("doc_num + 1"),
		}).Error
}

// DecreaseDocumentNum decreases document, chunk, and token counts
// This matches the Python decrease_document_num_in_delete method
func (dao *KnowledgebaseDAO) DecreaseDocumentNum(ctx context.Context, db *gorm.DB, kbID string, docNum, chunkNum, tokenNum int64) error {
	return db.WithContext(ctx).Model(&entity.Knowledgebase{}).
		Where("id = ?", kbID).
		Updates(map[string]interface{}{
			"doc_num":   db.Raw("doc_num - ?", docNum),
			"chunk_num": db.Raw("chunk_num - ?", chunkNum),
			"token_num": db.Raw("token_num - ?", tokenNum),
		}).Error
}

// GetAllIDs retrieves all knowledge base IDs
// This matches the Python get_all_ids method
func (dao *KnowledgebaseDAO) GetAllIDs(ctx context.Context, db *gorm.DB) ([]string, error) {
	var kbIDs []string
	err := db.WithContext(ctx).Model(&entity.Knowledgebase{}).
		Where("status = ?", string(entity.StatusValid)).
		Pluck("id", &kbIDs).Error
	return kbIDs, err
}

// GetFieldMap retrieves field mappings from multiple knowledge bases
// This matches the Python get_field_map method
func (dao *KnowledgebaseDAO) GetFieldMap(ctx context.Context, db *gorm.DB, ids []string) (map[string]interface{}, error) {
	conf := make(map[string]interface{})
	kbs, err := dao.GetByIDs(ctx, db, ids)
	if err != nil {
		return nil, err
	}

	for _, kb := range kbs {
		if kb.ParserConfig != nil {
			if fieldMap, ok := kb.ParserConfig["field_map"]; ok {
				if fm, ok := fieldMap.(map[string]interface{}); ok {
					for k, v := range fm {
						conf[k] = v
					}
				}
			}
		}
	}
	return conf, nil
}

// GetByNameInUserTenants returns dataset candidates whose tenant the user belongs to.
// Callers must authorize each candidate before using it.
func (dao *KnowledgebaseDAO) GetByNameInUserTenants(ctx context.Context, db *gorm.DB, kbName, userID string) ([]*entity.Knowledgebase, error) {
	var kbs []*entity.Knowledgebase
	err := db.WithContext(ctx).Model(&entity.Knowledgebase{}).
		Joins("JOIN user_tenant ON user_tenant.tenant_id = knowledgebase.tenant_id").
		Where("knowledgebase.name = ? AND user_tenant.user_id = ? AND knowledgebase.status = ? AND user_tenant.status = ?",
			kbName, userID, string(entity.StatusValid), string(entity.StatusValid)).
		Order("knowledgebase.create_time ASC").
		Find(&kbs).Error
	return kbs, err
}

// GetKBIDsByTenantIDSimple GetKBIDsByTenantID gets all knowledge base IDs by tenant ID
func (dao *KnowledgebaseDAO) GetKBIDsByTenantIDSimple(ctx context.Context, db *gorm.DB, tenantID string) ([]string, error) {
	var kbIDs []string
	err := db.WithContext(ctx).Model(&entity.Knowledgebase{}).
		Where("tenant_id = ?", tenantID).
		Pluck("id", &kbIDs).Error
	return kbIDs, err
}
