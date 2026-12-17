package dataset

import (
	"context"
	"errors"
	"slices"
	"strings"

	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/permission"
)

// FindDatasetCandidates projects only the directory fields needed for ranking.
// A tag is evidence about a readable document's vocabulary, not a content hit.
func (d *DatasetService) FindDatasetCandidates(ctx context.Context, terms []string) ([]map[string]any, bool, error) {
	if permission.UserIDFromContext(ctx) == "" {
		return nil, false, permission.ErrUnauthenticated
	}
	if len(terms) == 0 {
		return nil, false, nil
	}
	db := dao.DB.WithContext(ctx)
	scope, err := permission.NewDatabaseChecker(db).QueryScope(ctx, permission.ScopeQuery{Kind: permission.ResourceKindDataset, Operation: permission.OperationRead})
	if err != nil {
		return nil, false, err
	}
	visible := func() *gorm.DB {
		return scope.Apply(db.Model(&entity.Knowledgebase{})).Where("knowledgebase.status = ?", string(entity.StatusValid))
	}
	var patterns []string
	filter := db.Session(&gorm.Session{NewDB: true})
	escape := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")
	for _, term := range terms {
		if strings.TrimSpace(term) == "" {
			return nil, false, errors.New("empty discovery term")
		}
		pattern := "%" + escape.Replace(strings.ToLower(term)) + "%"
		patterns = append(patterns, pattern)
		filter = filter.Or("LOWER(knowledgebase.name) LIKE ? ESCAPE '!' OR LOWER(knowledgebase.description) LIKE ? ESCAPE '!'", pattern, pattern)
	}
	hits, partial, err := d.matchDatasetDocuments(ctx, visible(), terms, patterns)
	if err != nil {
		return nil, false, err
	}
	if len(hits) > 0 {
		ids := make([]string, 0, len(hits))
		for id := range hits {
			ids = append(ids, id)
		}
		filter = filter.Or("knowledgebase.id IN ?", ids)
	}
	const limit = 128
	var rows []struct{ ID, TenantID, Name, Description string }
	err = visible().Select("knowledgebase.id, knowledgebase.tenant_id, knowledgebase.name, knowledgebase.description").Where(filter).Order("knowledgebase.id").Limit(limit + 1).Scan(&rows).Error
	if err != nil {
		return nil, false, err
	}
	if len(rows) > limit {
		rows = rows[:limit]
		partial = true
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{"id": row.ID, "tenant_id": row.TenantID, "name": row.Name, "description": row.Description, "tags": hits[row.ID].tags, "documents": hits[row.ID].documents})
	}
	return out, partial, nil
}

// HasIndexedDocuments verifies a visible candidate against the active engine.
// A tenant-wide index or a directory count alone cannot establish availability.
func (d *DatasetService) HasIndexedDocuments(ctx context.Context, tenantID, id string) (bool, error) {
	if tenantID == "" || id == "" {
		return false, errors.New("missing dataset identity")
	}
	ids := []string{id}
	docs, all, err := permission.ListReadableDocumentScope(ctx, dao.DB, ids, nil)
	if err != nil || len(docs) == 0 {
		return false, err
	}
	filter := map[string]any{"kb_id": id, "available_int": 1}
	if !all {
		filter["doc_id"] = docs
	}
	found, err := d.docEngine.Search(ctx, &types.SearchRequest{
		IndexNames: []string{"ragflow_" + tenantID}, KbIDs: ids, Limit: 1, SelectFields: []string{"id"}, Filter: filter,
	})
	if err != nil {
		return false, err
	}
	return found != nil && len(found.Chunks) > 0, nil
}

type documentEvidence struct{ tags, documents []string }

func (d *DatasetService) matchDatasetDocuments(ctx context.Context, visible *gorm.DB, terms, patterns []string) (map[string]documentEvidence, bool, error) {
	const maxDocs = 512
	const maxSources = 32
	db := dao.DB.WithContext(ctx)
	partial := false

	// Check document readability in batches before the result window, walking
	// matching candidates in id order. Unreadable candidates cannot consume the
	// 512-document window and hide readable matches behind them.
	var docs []struct{ ID, KbID string }
	cursor := ""
	for {
		filter := db.Session(&gorm.Session{NewDB: true})
		if db.Dialector.Name() == "sqlite" {
			filter = filter.Where("CAST(parser_config AS TEXT) LIKE '%tag_file_id%'")
		} else {
			filter = filter.Where("parser_config LIKE '%tag_file_id%'")
		}
		for _, pattern := range patterns {
			filter = filter.Or("LOWER(name) LIKE ? ESCAPE '!'", pattern)
		}
		q := db.Table("document").Select("document.id, document.kb_id").
			Where("document.status = ? AND document.kb_id IN (?)", string(entity.StatusValid), visible.Select("knowledgebase.id"))
		if cursor != "" {
			q = q.Where("document.id > ?", cursor)
		}
		var batch []struct{ ID, KbID string }
		if err := q.Where(filter).Order("document.id").Limit(maxDocs + 1).Scan(&batch).Error; err != nil {
			return nil, false, err
		}
		if len(batch) == 0 {
			break
		}
		hasMoreRows := len(batch) > maxDocs
		if hasMoreRows {
			batch = batch[:maxDocs]
		}
		batchDatasetIDs := make([]string, 0, len(batch))
		batchDocIDs := make([]string, 0, len(batch))
		seenDatasets := make(map[string]bool)
		for _, doc := range batch {
			batchDocIDs = append(batchDocIDs, doc.ID)
			if !seenDatasets[doc.KbID] {
				seenDatasets[doc.KbID] = true
				batchDatasetIDs = append(batchDatasetIDs, doc.KbID)
			}
		}
		readable, err := permission.ListReadableDocumentIDs(ctx, db, batchDatasetIDs, batchDocIDs)
		if err != nil {
			return nil, false, err
		}
		readableSet := make(map[string]struct{}, len(readable))
		for _, id := range readable {
			readableSet[id] = struct{}{}
		}
		for _, doc := range batch {
			if _, ok := readableSet[doc.ID]; !ok {
				continue
			}
			if len(docs) == maxDocs {
				partial = true
				break
			}
			docs = append(docs, doc)
		}
		if partial {
			break
		}
		if len(docs) == maxDocs {
			// The window is full; more candidate rows exist in another batch.
			partial = hasMoreRows
			break
		}
		if !hasMoreRows {
			break
		}
		cursor = batch[len(batch)-1].ID
	}
	if len(docs) == 0 {
		return nil, partial, nil
	}
	var ids, docIDs []string
	seen := make(map[string]bool)
	for _, doc := range docs {
		docIDs = append(docIDs, doc.ID)
		if !seen[doc.KbID] {
			seen[doc.KbID] = true
			ids = append(ids, doc.KbID)
		}
	}
	var sources []struct {
		KbID         string
		TenantID     string
		Name         string
		ParserConfig entity.JSONMap `gorm:"type:longtext"`
	}
	// Read titles and tag sources only after checking document permissions.
	err := db.Table("document").Select("document.kb_id,knowledgebase.tenant_id,document.name,document.parser_config").Joins("JOIN knowledgebase ON knowledgebase.id = document.kb_id").Where("document.id IN ? AND document.kb_id IN ?", docIDs, ids).Order("document.id").Scan(&sources).Error
	if err != nil {
		return nil, false, err
	}
	matches := make(map[string]documentEvidence)
	cache := make(map[[2]string][]string)
	for _, doc := range sources {
		hit := matches[doc.KbID]
		title := strings.ToLower(doc.Name)
		for _, term := range terms {
			if strings.Contains(title, term) && !slices.Contains(hit.documents, term) {
				hit.documents = append(hit.documents, term)
				matches[doc.KbID] = hit
			}
		}
		file := component.TagFileIDFromParserConfig(doc.ParserConfig)
		if file == "" {
			continue
		}
		key := [2]string{doc.TenantID, file}
		matched, ok := cache[key]
		if !ok {
			if len(cache) >= maxSources {
				partial = true
				continue
			}
			counts, err := d.loadTagVocabulary(ctx, file, doc.TenantID)
			if err != nil && !component.IsTagSourceNotFound(err) {
				// A broken tag source must not abort discovery: datasets with
				// healthy sources or direct metadata matches still count.
				partial = true
				cache[key] = nil
				continue
			}
			for _, term := range terms {
				for tag := range counts {
					if strings.Contains(strings.ToLower(tag), term) {
						matched = append(matched, term)
						break
					}
				}
			}
			cache[key] = matched
		}
		if len(matched) > 0 {
			for _, term := range matched {
				if !slices.Contains(hit.tags, term) {
					hit.tags = append(hit.tags, term)
				}
			}
			matches[doc.KbID] = hit
		}
	}
	return matches, partial, nil
}
