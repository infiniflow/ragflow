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
	"fmt"
	"ragflow/internal/common"
	"ragflow/internal/dao/transaction"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// idQueryBatchSize bounds the ids per IN query to stay under SQL placeholder limits.
const idQueryBatchSize = 400

// forEachIDBatch invokes fn with slices of at most idQueryBatchSize ids.
func forEachIDBatch(ids []string, fn func(batch []string) error) error {
	for start := 0; start < len(ids); start += idQueryBatchSize {
		end := start + idQueryBatchSize
		if end > len(ids) {
			end = len(ids)
		}
		if err := fn(ids[start:end]); err != nil {
			return err
		}
	}
	return nil
}

// DocumentDAO document data access object
type DocumentDAO struct{}

// NewDocumentDAO create document DAO
func NewDocumentDAO() *DocumentDAO {
	return &DocumentDAO{}
}

// Create document
func (dao *DocumentDAO) Create(ctx context.Context, db *gorm.DB, document *entity.Document) error {
	return db.WithContext(ctx).Create(document).Error
}

// GetByID get document by ID
func (dao *DocumentDAO) GetByID(ctx context.Context, db *gorm.DB, id string) (*entity.Document, error) {
	var document entity.Document
	err := db.WithContext(ctx).Take(&document, "id = ?", id).Error
	if err != nil {
		return nil, err
	}
	return &document, nil
}

// GetByIDForUpdate fetches a document while holding the row lock used to
// serialize creation of its ingestion-run identity. Callers must use a short
// transaction and perform no external I/O while holding the lock.
func (dao *DocumentDAO) GetByIDForUpdate(ctx context.Context, db *gorm.DB, id string) (*entity.Document, error) {
	var document entity.Document
	err := db.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).Take(&document, "id = ?", id).Error
	if err != nil {
		return nil, err
	}
	return &document, nil
}

// GetByAuthorID get documents by author ID
func (dao *DocumentDAO) GetByAuthorID(ctx context.Context, db *gorm.DB, authorID string, offset, limit int) ([]*entity.Document, int64, error) {
	var documents []*entity.Document
	var total int64

	query := db.WithContext(ctx).Model(&entity.Document{}).Where("created_by = ?", authorID)
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	err := query.Preload("Author").Offset(offset).Limit(limit).Find(&documents).Error
	return documents, total, err
}

// Update update document
func (dao *DocumentDAO) Update(ctx context.Context, db *gorm.DB, document *entity.Document) error {
	return db.WithContext(ctx).Save(document).Error
}

// UpdateByID updates document by ID with the given fields
func (dao *DocumentDAO) UpdateByID(ctx context.Context, db *gorm.DB, id string, updates map[string]interface{}) error {
	return db.WithContext(ctx).Model(&entity.Document{}).Where("id = ?", id).Updates(updates).Error
}

// IncrementCounts atomically increments chunk_num, token_num, and process_duration for a document
func (dao *DocumentDAO) IncrementCounts(ctx context.Context, db *gorm.DB, id string, kbID string, chunkNum int64, tokenNum int64, duration float64) error {
	return db.WithContext(ctx).Model(&entity.Document{}).
		Where("id = ? AND kb_id = ?", id, kbID).
		Updates(map[string]interface{}{
			"chunk_num":        gorm.Expr("chunk_num + ?", chunkNum),
			"token_num":        gorm.Expr("token_num + ?", tokenNum),
			"process_duration": gorm.Expr("process_duration + ?", duration),
		}).Error
}

// Delete hard-deletes document by ID. Returns rows affected.
func (dao *DocumentDAO) Delete(ctx context.Context, db *gorm.DB, id string) (int64, error) {
	result := db.WithContext(ctx).Where("id = ?", id).Delete(&entity.Document{})
	return result.RowsAffected, result.Error
}

// List documents
func (dao *DocumentDAO) List(ctx context.Context, db *gorm.DB, offset, limit int) ([]*entity.Document, int64, error) {
	var documents []*entity.Document
	var total int64

	if err := db.WithContext(ctx).Model(&entity.Document{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	err := db.WithContext(ctx).Preload("Author").Offset(offset).Limit(limit).Find(&documents).Error
	return documents, total, err
}

// DocumentListOptions contains filters for listing documents in a dataset.
type DocumentListOptions struct {
	KbID               string
	Keywords           string
	RunStatuses        []string
	Types              []string
	Suffixes           []string
	Name               string
	DocIDs             []string
	DocIDFilterApplied bool
	// ParentPath, when non-nil, restricts the list to documents whose source
	// directory is exactly this folder ("" = the source root). It is only set
	// for folder navigation over a zero-copy source.
	ParentPath     *string
	AccessScope    *permission.QueryScope
	CreateTimeFrom int64
	CreateTimeTo   int64
	OrderBy        string
	Desc           bool
	Offset         int
	Limit          int
}

// SourceDirectoryCount is one distinct source folder and how many documents it
// (directly) holds.
type SourceDirectoryCount struct {
	Dir   string `gorm:"column:source_dir"`
	Total int64  `gorm:"column:total"`
}

// ListSourceDirectoryCounts groups a dataset's documents by their source folder.
func (dao *DocumentDAO) ListSourceDirectoryCounts(ctx context.Context, db *gorm.DB, kbID string, accessScope *permission.QueryScope) ([]SourceDirectoryCount, error) {
	var rows []SourceDirectoryCount
	query := db.WithContext(ctx).Model(&entity.Document{}).
		Select("source_dir, COUNT(*) AS total").
		Where("document.kb_id = ? AND document.source_dir IS NOT NULL AND document.source_dir <> ''", kbID)
	if accessScope != nil {
		query = accessScope.Apply(query)
	}
	err := query.Group("source_dir").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// ListByKBID list documents by knowledge base ID
func (dao *DocumentDAO) ListByKBID(ctx context.Context, db *gorm.DB, kbID, keywords string, offset, limit int) ([]*entity.DocumentListItem, int64, error) {
	return dao.ListByKBIDWithOptions(ctx, db, DocumentListOptions{
		KbID:     kbID,
		Keywords: keywords,
		OrderBy:  "create_time",
		Desc:     true,
		Offset:   offset,
		Limit:    limit,
	})
}

const latestIngestionTaskJoin = `LEFT JOIN ingestion_task ON ingestion_task.document_id = document.id
	AND NOT EXISTS (
		SELECT 1
		FROM ingestion_task newer_ingestion_task
		WHERE newer_ingestion_task.document_id = ingestion_task.document_id
		  AND (
			COALESCE(newer_ingestion_task.create_time, 0) > COALESCE(ingestion_task.create_time, 0)
			OR (
				COALESCE(newer_ingestion_task.create_time, 0) = COALESCE(ingestion_task.create_time, 0)
				AND newer_ingestion_task.id > ingestion_task.id
			)
		  )
	)`

// buildDocumentListIngestionStatusExpression is the status a document row shows.
//
// It is the latest run's status, with one exception: content a restore put back.
// A restore does not run the pipeline, so the task row still describes whatever
// ran last - a parse that failed after the version being restored, or one whose
// output the restore replaced. For those documents the marker the restore writes
// decides the terminal status, because it is the only signal a parse never sets:
// chunks came back means COMPLETED, none came back means UNSTART.
//
// A live run still wins over the marker, and every document no restore touched
// falls through to the run's own status, so the parse paths are untouched: the
// marker is null there and the expression reduces to what it always was.
//
// An empty parse has no chunk count, so its history marker also reads as COMPLETED.
func buildDocumentListIngestionStatusExpression(db *gorm.DB) string {
	return `CASE
		WHEN ingestion_task.status IN ('` + common.CREATED + `', '` + common.SCHEDULED + `', '` + common.RUNNING + `', '` + common.STOPPING + `') THEN ingestion_task.status
		WHEN document.restored_version IS NOT NULL AND (document.chunk_num > 0 OR ` + restoredParseMarkerExpression(db) + `) THEN '` + common.COMPLETED + `'
		WHEN document.restored_version IS NOT NULL THEN 'UNSTART'
		ELSE ` + runStatusExpression(db) + `
	END`
}

// restoredParseMarkerExpression falls back to false where chunk_version is not
// in the schema, so no document query fails on a table it does not use.
func restoredParseMarkerExpression(db *gorm.DB) string {
	if !db.Migrator().HasTable("chunk_version") {
		return "1 = 0"
	}
	return restoredParseMarkerExists
}

// A running or queued parse without an ingestion task cannot resume.
// Report it as failed so the user can start a new parse.
func runStatusExpression(db *gorm.DB) string {
	const taskStatus = "COALESCE(NULLIF(ingestion_task.status, ''), 'UNSTART')"
	if !db.Migrator().HasColumn(&entity.Document{}, "run") {
		return taskStatus
	}

	return `CASE
		WHEN ingestion_task.id IS NOT NULL THEN ` + taskStatus + `
		WHEN document.run = '2' THEN 'STOPPED'
		WHEN document.run = '3' THEN 'COMPLETED'
		WHEN document.run IN ('1', '4', '5') THEN 'FAILED'
		ELSE 'UNSTART'
	END`
}

// documentCircuit projects opts onto the query circuit so every document query
// agrees on what "this request can match nothing" means.
func (opts DocumentListOptions) documentCircuit() transaction.DocumentQueryCircuit {
	return transaction.NewDocumentQueryCircuit(opts.DocIDFilterApplied, opts.DocIDs)
}

// ListByKBIDWithOptions lists documents by knowledge base ID with filters.
func (dao *DocumentDAO) ListByKBIDWithOptions(ctx context.Context, db *gorm.DB, opts DocumentListOptions) ([]*entity.DocumentListItem, int64, error) {
	if opts.documentCircuit().IsCircuitOpen() {
		return nil, 0, nil
	}

	var documents []*entity.DocumentListItem
	var total int64
	ingestionStatus := buildDocumentListIngestionStatusExpression(db)

	// Historical retries can leave multiple ingestion tasks per document. Keep
	// only the newest row, with ID as a deterministic tie-breaker for equal
	// create times. This ordering must match IngestionTaskDAO's task lookups.
	listQuery := db.WithContext(ctx).Table("document").
		Select(`document.*, user_canvas.title as pipeline_name, user.nickname, ` + ingestionStatus + ` as ingestion_status, ingestion_task.pipeline_log_id as pipeline_log_id`).
		Joins("JOIN file2document ON file2document.document_id = document.id").
		Joins("JOIN file ON file.id = file2document.file_id").
		Joins("LEFT JOIN user_canvas ON document.pipeline_id = user_canvas.id").
		Joins("LEFT JOIN user ON document.created_by = user.id").
		Joins(latestIngestionTaskJoin)

	countQuery := db.WithContext(ctx).Table("document").
		Joins("JOIN file2document ON file2document.document_id = document.id").
		Joins("JOIN file ON file.id = file2document.file_id")
	if len(opts.RunStatuses) > 0 {
		countQuery = countQuery.Joins(latestIngestionTaskJoin)
	}

	listQuery = applyDocumentListFilters(listQuery, opts, true, ingestionStatus)
	countQuery = applyDocumentListFilters(countQuery, opts, true, ingestionStatus)

	if err := countQuery.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	orderBy := documentListOrderColumn(opts.OrderBy, ingestionStatus)
	if opts.Desc {
		orderBy += " DESC"
	} else {
		orderBy += " ASC"
	}

	err := listQuery.
		Order(orderBy).
		Offset(opts.Offset).
		Limit(opts.Limit).
		Scan(&documents).Error
	return documents, total, err
}

// CountByKBIDWithOptions counts the same joined document rows used by the
// paginated list, including its access scope and filters.
func (dao *DocumentDAO) CountByKBIDWithOptions(ctx context.Context, db *gorm.DB, opts DocumentListOptions) (int64, error) {
	if opts.documentCircuit().IsCircuitOpen() {
		return 0, nil
	}

	var total int64
	query := db.WithContext(ctx).Table("document").
		Joins("JOIN file2document ON file2document.document_id = document.id").
		Joins("JOIN file ON file.id = file2document.file_id")
	var ingestionStatus string
	if len(opts.RunStatuses) > 0 {
		ingestionStatus = buildDocumentListIngestionStatusExpression(db)
		query = query.Joins(latestIngestionTaskJoin)
	}
	query = applyDocumentListFilters(query, opts, true, ingestionStatus)
	if err := query.Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

// GetFilterByKBID returns aggregate filter counts for documents in a dataset.
//
// The counters only need group totals, so the database groups them rather than
// handing every row back to be tallied here: the result has one row per
// (suffix, status) pair, however many documents the dataset holds.
func (dao *DocumentDAO) GetFilterByKBID(ctx context.Context, db *gorm.DB, opts DocumentListOptions) (map[string]interface{}, int64, error) {
	if circuit := opts.documentCircuit(); circuit.IsCircuitOpen() {
		return circuit.CircuitOpenFilters(), 0, nil
	}

	var groups []struct {
		IngestionStatus *string `gorm:"column:ingestion_status"`
		Suffix          string  `gorm:"column:suffix"`
		DocCount        int64   `gorm:"column:doc_count"`
	}
	ingestionStatus := buildDocumentListIngestionStatusExpression(db)

	// The status expression reads ingestion_task.status, so the counters must be
	// aggregated in SQL - but the grouping cannot reference that expression
	// directly: under ONLY_FULL_GROUP_BY MySQL rejects both a GROUP BY on the
	// alias (the unqualified name resolves against the FROM tables, not the
	// SELECT list) and a GROUP BY on the repeated CASE text. Compute the status
	// per row in a derived table instead, then aggregate over its columns,
	// which MySQL groups on safely.
	rows := db.WithContext(ctx).Table("document").
		Select("document.suffix AS suffix, " + ingestionStatus + " AS ingestion_status").
		Joins("JOIN file2document ON file2document.document_id = document.id").
		Joins("JOIN file ON file.id = file2document.file_id").
		Joins(latestIngestionTaskJoin)
	rows = applyDocumentListFilters(rows, opts, true, ingestionStatus)

	query := db.WithContext(ctx).Table("(?) AS doc_rows", rows).
		Select("doc_rows.suffix AS suffix, doc_rows.ingestion_status AS ingestion_status, COUNT(*) AS doc_count").
		Group("doc_rows.suffix, doc_rows.ingestion_status")

	if err := query.Scan(&groups).Error; err != nil {
		return nil, 0, err
	}

	suffixCounter := map[string]int64{}
	statusCounter := map[string]int64{}
	var total int64
	for _, group := range groups {
		total += group.DocCount
		if group.Suffix != "" {
			suffixCounter[group.Suffix] += group.DocCount
		}
		status := "UNSTART"
		if group.IngestionStatus != nil && *group.IngestionStatus != "" {
			status = *group.IngestionStatus
		}
		statusCounter[status] += group.DocCount
	}

	return map[string]interface{}{
		"suffix":           suffixCounter,
		"ingestion_status": statusCounter,
		"metadata":         map[string]interface{}{},
	}, total, nil
}

// ListIDsByKBIDWithOptions lists matching document IDs without pagination.
func (dao *DocumentDAO) ListIDsByKBIDWithOptions(ctx context.Context, db *gorm.DB, opts DocumentListOptions) ([]string, error) {
	if opts.documentCircuit().IsCircuitOpen() {
		return nil, nil
	}

	var ids []string
	var ingestionStatus string
	query := db.WithContext(ctx).Table("document").
		Select("document.id").
		Joins("JOIN file2document ON file2document.document_id = document.id").
		Joins("JOIN file ON file.id = file2document.file_id")
	if len(opts.RunStatuses) > 0 {
		ingestionStatus = buildDocumentListIngestionStatusExpression(db)
		query = query.Joins(latestIngestionTaskJoin)
	}
	query = applyDocumentListFilters(query, opts, true, ingestionStatus)
	if err := query.Scan(&ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

// FilterCompletedDocumentIDs returns enabled candidates whose current content
// is complete. A document can have compiled rows before its ingestion succeeds.
// Use the document list's latest-task and restore rules without requiring a file.
func (dao *DocumentDAO) FilterCompletedDocumentIDs(ctx context.Context, db *gorm.DB, kbID string, candidates []string) ([]string, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	var ids []string
	err := db.WithContext(ctx).Table("document").Joins(latestIngestionTaskJoin).
		Where("document.kb_id = ? AND document.id IN ?", kbID, candidates).
		Where("document.status IS NULL OR document.status <> ?", "0").
		Where("("+buildDocumentListIngestionStatusExpression(db)+") = ?", common.COMPLETED).
		Pluck("document.id", &ids).Error
	return ids, err
}

// ListValidDocumentIDsByKBID pages the enabled documents of one dataset in
// ascending id order.
//
// It deliberately does not join file2document: a resync must cover documents
// that carry no file attachment, which the list-with-options query would drop.
func (dao *DocumentDAO) ListValidDocumentIDsByKBID(ctx context.Context, db *gorm.DB, kbID string, offset, limit int) ([]string, error) {
	var ids []string
	query := db.WithContext(ctx).Table("document").
		Select("document.id").
		Where("document.kb_id = ? AND document.status = ?", kbID, string(entity.StatusValid)).
		Order("document.id ASC")
	if limit > 0 {
		query = query.Offset(offset).Limit(limit)
	}
	if err := query.Scan(&ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

func applyDocumentListFilters(query *gorm.DB, opts DocumentListOptions, qualified bool, ingestionStatus string) *gorm.DB {
	column := func(name string) string {
		if qualified {
			return "document." + name
		}
		return name
	}

	query = query.Where(column("kb_id")+" = ?", opts.KbID)
	if opts.AccessScope != nil {
		query = opts.AccessScope.Apply(query)
	}
	if strings.TrimSpace(opts.Keywords) != "" {
		query = query.Where("LOWER("+column("name")+") LIKE ?", "%"+strings.ToLower(strings.TrimSpace(opts.Keywords))+"%")
	}
	if len(opts.RunStatuses) > 0 {
		query = query.Where("("+ingestionStatus+") IN ?", opts.RunStatuses)
	}
	if len(opts.Types) > 0 {
		query = query.Where(column("type")+" IN ?", opts.Types)
	}
	if len(opts.Suffixes) > 0 {
		query = query.Where(column("suffix")+" IN ?", opts.Suffixes)
	}
	if opts.Name != "" {
		query = query.Where(column("name")+" = ?", opts.Name)
	}
	if opts.ParentPath != nil {
		if strings.TrimSpace(*opts.ParentPath) == "" {
			query = query.Where("(" + column("source_dir") + " IS NULL OR " + column("source_dir") + " = '')")
		} else {
			query = query.Where(column("source_dir")+" = ?", strings.TrimSpace(*opts.ParentPath))
		}
	}
	// The document ID clause is not gated on DocIDFilterApplied here: with the
	// flag false and IDs present, applying them narrows the query instead of
	// silently widening it, which is the safe direction to fail in.
	if len(opts.DocIDs) > 0 {
		query = query.Where(column("id")+" IN ?", opts.DocIDs)
	}
	// Note: create_time_from / create_time_to are NOT applied at DB level.
	// They are filtered post-query in the handler so total reflects the
	// unfiltered count, matching the Python API contract.
	return query
}

func documentListOrderColumn(orderBy, ingestionStatus string) string {
	switch orderBy {
	case "update_time":
		return "document.update_time"
	case "name":
		return "document.name"
	case "size":
		return "document.size"
	case "type":
		return "document.type"
	case "run", "ingestion_status":
		return ingestionStatus
	default:
		return "document.create_time"
	}
}

// GetByKBID retrieves all documents in a knowledge base ordered by create time.
func (dao *DocumentDAO) GetByKBID(ctx context.Context, db *gorm.DB, kbID string) ([]*entity.Document, int64, error) {
	var documents []*entity.Document
	var total int64

	query := db.WithContext(ctx).Model(&entity.Document{}).Where("kb_id = ?", kbID)
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	err := query.Order("create_time ASC").Find(&documents).Error
	return documents, total, err
}

// GetChunkingConfig returns the document, dataset, and tenant fields used to
// build a parsing task digest, mirroring DocumentService.get_chunking_config.
func (dao *DocumentDAO) GetChunkingConfig(ctx context.Context, db *gorm.DB, docID string) (map[string]interface{}, error) {
	var row struct {
		ID           string         `gorm:"column:id"`
		KbID         string         `gorm:"column:kb_id"`
		ParserID     string         `gorm:"column:parser_id"`
		ParserConfig entity.JSONMap `gorm:"column:parser_config;type:longtext"`
		Size         int64          `gorm:"column:size"`
		ContentHash  *string        `gorm:"column:content_hash"`
		Language     *string        `gorm:"column:language"`
		EmbdID       string         `gorm:"column:embd_id"`
		TenantID     string         `gorm:"column:tenant_id"`
		Img2TxtID    string         `gorm:"column:img2txt_id"`
		ASRID        string         `gorm:"column:asr_id"`
		LLMID        string         `gorm:"column:llm_id"`
	}

	err := db.WithContext(ctx).Table("document").
		Select(`
			document.id,
			document.kb_id,
			document.parser_id,
			document.parser_config,
			document.size,
			document.content_hash,
			knowledgebase.language,
			knowledgebase.embd_id,
			tenant.id AS tenant_id,
			user_tenant.img2txt_id,
			user_tenant.asr_id,
			user_tenant.llm_id
		`).
		Joins("JOIN knowledgebase ON document.kb_id = knowledgebase.id").
		Joins("JOIN tenant ON knowledgebase.tenant_id = tenant.id").
		Joins("LEFT JOIN user_tenant ON user_tenant.id = (SELECT id FROM user_tenant WHERE tenant_id = tenant.id AND status = '1' AND (role = 'owner' OR user_id = tenant.id) ORDER BY CASE WHEN role = 'owner' THEN 0 ELSE 1 END LIMIT 1)").
		Where("document.id = ?", docID).
		Take(&row).Error
	if err != nil {
		return nil, err
	}

	config := map[string]interface{}{
		"id":            row.ID,
		"kb_id":         row.KbID,
		"parser_id":     row.ParserID,
		"parser_config": row.ParserConfig,
		"size":          row.Size,
		"embd_id":       row.EmbdID,
		"tenant_id":     row.TenantID,
		"img2txt_id":    row.Img2TxtID,
		"asr_id":        row.ASRID,
		"llm_id":        row.LLMID,
	}
	if row.ContentHash != nil {
		config["content_hash"] = *row.ContentHash
	} else {
		config["content_hash"] = nil
	}
	if row.Language != nil {
		config["language"] = *row.Language
	} else {
		config["language"] = nil
	}
	return config, nil
}

// GetAllDocIDsByKBIDs gets all document IDs by knowledge base IDs
func (dao *DocumentDAO) GetAllDocIDsByKBIDs(ctx context.Context, db *gorm.DB, kbIDs []string) ([]map[string]string, error) {
	var docs []struct {
		ID   string `gorm:"column:id"`
		KbID string `gorm:"column:kb_id"`
	}
	err := db.WithContext(ctx).Model(&entity.Document{}).Select("id, kb_id").Where("kb_id IN ?", kbIDs).Find(&docs).Error
	if err != nil {
		return nil, err
	}

	result := make([]map[string]string, len(docs))
	for i, doc := range docs {
		result[i] = map[string]string{"id": doc.ID, "kb_id": doc.KbID}
	}
	return result, nil
}

// ListParserConfigsByKBIDs returns each readable document's distinct
// parser_config that declares a tag source file, keyed by dataset ID.
//
// Because parser_config is a LONGTEXT column and also carries per-document
// state such as page ranges, an unconstrained DISTINCT across all documents
// forces disk temporary tables and filesort over large JSON blobs. Filtering
// by `parser_config LIKE '%tag_file_id%'` drops the vast majority of
// documents that carry no tag configuration before distinct deduplication,
// avoiding OOM and slow queries on large datasets.
func (dao *DocumentDAO) ListParserConfigsByKBIDs(ctx context.Context, db *gorm.DB, kbIDs, documentIDs []string) (map[string][]entity.JSONMap, error) {
	if len(kbIDs) == 0 {
		return nil, nil
	}
	if len(documentIDs) == 0 {
		return map[string][]entity.JSONMap{}, nil
	}
	var rows []struct {
		KbID         string         `gorm:"column:kb_id"`
		ParserConfig entity.JSONMap `gorm:"column:parser_config;type:longtext"`
	}
	query := db.WithContext(ctx).Table("document").
		Distinct("kb_id", "parser_config").
		Where("kb_id IN ? AND id IN ?", kbIDs, documentIDs)
	if db.Dialector.Name() == "sqlite" {
		query = query.Where("CAST(parser_config AS TEXT) LIKE '%tag_file_id%'")
	} else {
		query = query.Where("parser_config LIKE '%tag_file_id%'")
	}
	if err := query.Find(&rows).Error; err != nil {
		return nil, err
	}

	result := make(map[string][]entity.JSONMap, len(kbIDs))
	for _, row := range rows {
		if len(row.ParserConfig) == 0 {
			continue
		}
		result[row.KbID] = append(result[row.KbID], row.ParserConfig)
	}
	return result, nil
}

// GetByIDs retrieves documents by multiple IDs in batches.
func (dao *DocumentDAO) GetByIDs(ctx context.Context, db *gorm.DB, ids []string) ([]*entity.Document, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	unique := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return nil, nil
	}
	var documents []*entity.Document
	if err := forEachIDBatch(unique, func(batch []string) error {
		var rows []*entity.Document
		if err := db.WithContext(ctx).Model(&entity.Document{}).Where("id IN ?", batch).Find(&rows).Error; err != nil {
			return err
		}
		documents = append(documents, rows...)
		return nil
	}); err != nil {
		return nil, err
	}
	return documents, nil
}

// GetByDocumentIDAndDatasetID retrieves a document by document ID and dataset/KB ID.
func (dao *DocumentDAO) GetByDocumentIDAndDatasetID(ctx context.Context, db *gorm.DB, documentID, datasetID string) (*entity.Document, error) {
	var document entity.Document
	err := db.WithContext(ctx).Where("id = ? AND kb_id = ?", documentID, datasetID).First(&document).Error
	return &document, err
}

// CountByTenantID counts documents belonging to datasets owned by a tenant.
func (dao *DocumentDAO) CountByTenantID(ctx context.Context, db *gorm.DB, tenantID string) (int64, error) {
	var count int64
	err := db.WithContext(ctx).Model(&entity.Document{}).
		Joins("JOIN knowledgebase ON knowledgebase.id = document.kb_id").
		Where("knowledgebase.tenant_id = ?", tenantID).
		Count(&count).Error
	return count, err
}

// CountByUserID counts documents attributed to a user. created_by may contain
// either a user ID or a tenant ID, so it is not a reliable user scope.
func (dao *DocumentDAO) CountByUserID(ctx context.Context, db *gorm.DB, userID string) (int64, error) {
	var count int64
	err := db.WithContext(ctx).Model(&entity.Document{}).
		Where("user_id = ?", userID).
		Count(&count).Error
	return count, err
}

// CountByKBAndSourceTypes counts documents from the selected sources in one dataset.
func (dao *DocumentDAO) CountByKBAndSourceTypes(ctx context.Context, db *gorm.DB, kbID string, sourceTypes []string) (int64, error) {
	if len(sourceTypes) == 0 {
		return 0, nil
	}

	var count int64
	err := db.WithContext(ctx).Model(&entity.Document{}).
		Where("kb_id = ? AND source_type IN ?", kbID, sourceTypes).
		Count(&count).Error
	return count, err
}

// SumSizeByDatasetID returns the total document size for a dataset.
func (dao *DocumentDAO) SumSizeByDatasetID(ctx context.Context, db *gorm.DB, datasetID string) (int64, error) {
	var total int64
	err := db.WithContext(ctx).Model(&entity.Document{}).
		Select("COALESCE(SUM(size), 0)").
		Where("kb_id = ?", datasetID).
		Scan(&total).Error
	return total, err
}

// GetParsingStatusByKBID aggregates document parsing status counts for a
// dataset, mirroring DocumentService.get_parsing_status_by_kb_ids in Python.
func (dao *DocumentDAO) GetParsingStatusByKBID(ctx context.Context, db *gorm.DB, kbID string) (map[string]int64, error) {
	result := map[string]int64{
		"unstart_count": 0,
		"running_count": 0,
		"cancel_count":  0,
		"done_count":    0,
		"fail_count":    0,
	}

	var rows []struct {
		Status *string `gorm:"column:status"`
		Cnt    int64   `gorm:"column:cnt"`
	}
	err := db.WithContext(ctx).Table("document").
		Select("ingestion_task.status, COUNT(document.id) as cnt").
		Joins(latestIngestionTaskJoin).
		Where("document.kb_id = ?", kbID).
		Group("ingestion_task.status").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	for _, row := range rows {
		if row.Status == nil || *row.Status == "" {
			result["unstart_count"] += row.Cnt
			continue
		}
		switch *row.Status {
		case common.CREATED, common.SCHEDULED:
			result["unstart_count"] += row.Cnt
		case common.RUNNING, common.STOPPING:
			result["running_count"] += row.Cnt
		case common.STOPPED:
			result["cancel_count"] += row.Cnt
		case common.COMPLETED:
			result["done_count"] += row.Cnt
		case common.FAILED:
			result["fail_count"] += row.Cnt
		default:
			common.Warn(fmt.Sprintf("GetParsingStatusByKBID: unrecognized task status %q for dataset %s (count: %d)", *row.Status, kbID, row.Cnt))
		}
	}
	return result, nil
}

// GetParsingStatusByKBIDs counts each dataset's documents by the status the
// dataset's document list shows for them (buildDocumentListIngestionStatusExpression):
// the latest ingestion task's status, or the legacy run column for documents
// that have no task. Every requested dataset gets all five counters, so a
// dataset without documents reports zeros.
func (dao *DocumentDAO) GetParsingStatusByKBIDs(ctx context.Context, db *gorm.DB, kbIDs []string) (map[string]map[string]int64, error) {
	result := make(map[string]map[string]int64, len(kbIDs))
	for _, kbID := range kbIDs {
		result[kbID] = map[string]int64{
			"unstart_count": 0,
			"running_count": 0,
			"cancel_count":  0,
			"done_count":    0,
			"fail_count":    0,
		}
	}
	if len(kbIDs) == 0 {
		return result, nil
	}

	var rows []struct {
		KbID   string `gorm:"column:kb_id"`
		Status string `gorm:"column:ingestion_status"`
		Cnt    int64  `gorm:"column:cnt"`
	}
	// Derive the status per document first, then group on the derived column;
	// see GetFilterByKBID for why MySQL needs the derived table.
	docRows := db.WithContext(ctx).Table("document").
		Select("document.kb_id AS kb_id, "+buildDocumentListIngestionStatusExpression(db)+" AS ingestion_status").
		Joins(latestIngestionTaskJoin).
		Where("document.kb_id IN ?", kbIDs)
	err := db.WithContext(ctx).Table("(?) AS doc_rows", docRows).
		Select("doc_rows.kb_id AS kb_id, doc_rows.ingestion_status AS ingestion_status, COUNT(*) AS cnt").
		Group("doc_rows.kb_id, doc_rows.ingestion_status").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	for _, row := range rows {
		counts, ok := result[row.KbID]
		if !ok {
			continue
		}
		switch row.Status {
		case common.UNSTART, common.CREATED, common.SCHEDULED:
			counts["unstart_count"] += row.Cnt
		case common.RUNNING, common.STOPPING:
			counts["running_count"] += row.Cnt
		case common.STOPPED:
			counts["cancel_count"] += row.Cnt
		case common.COMPLETED:
			counts["done_count"] += row.Cnt
		case common.FAILED:
			counts["fail_count"] += row.Cnt
		default:
			common.Warn(fmt.Sprintf("GetParsingStatusByKBIDs: unrecognized document status %q for dataset %s (count: %d)", row.Status, row.KbID, row.Cnt))
		}
	}
	return result, nil
}

// NameExistsInKB reports whether a document with the given name already
// exists in the dataset, comparing names case-insensitively.
func (dao *DocumentDAO) NameExistsInKB(ctx context.Context, db *gorm.DB, kbID, name string) (bool, error) {
	var hit int
	err := db.WithContext(ctx).Model(&entity.Document{}).
		Select("1").
		Where("kb_id = ? AND LOWER(name) = LOWER(?)", kbID, name).
		Limit(1).
		Take(&hit).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
