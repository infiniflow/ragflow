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

package document

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/service"
	"ragflow/internal/service/chunkversion"
)

// documentPipelineVersionOutdated reports whether a document pinned pipeline
// version is still the latest of its canvas. Informational only; a non-latest
// version remains usable. Returns false with no pinned pipeline.
func documentPipelineVersionOutdated(ctx context.Context, pipelineID, versionID *string) bool {
	if pipelineID == nil || strings.TrimSpace(*pipelineID) == "" || versionID == nil {
		return false
	}
	latest, err := dao.NewUserCanvasVersionDAO().GetLatest(ctx, dao.DB, strings.TrimSpace(*pipelineID))
	if err != nil || latest == nil {
		return false
	}
	return latest.ID != *versionID
}

// documentPipelineVersionOutdatedBatch is the list-endpoint variant of
// documentPipelineVersionOutdated: it resolves the latest version id from a
// precomputed {canvasID: latestVersionID} map (one query for the whole page)
// instead of a GetLatest per row. A canvas absent from the map (no versions)
// is treated as not-outdated.
func documentPipelineVersionOutdatedBatch(latestByCanvas map[string]string, pipelineID, versionID *string) bool {
	if pipelineID == nil || strings.TrimSpace(*pipelineID) == "" || versionID == nil {
		return false
	}
	latestID, ok := latestByCanvas[strings.TrimSpace(*pipelineID)]
	if !ok {
		return false
	}
	return latestID != *versionID
}

// documentPipelineVersionOutdatedWith picks the batch resolver when a precomputed
// map is supplied (list endpoints) and falls back to the per-document GetLatest
// otherwise (single-document responses).
func documentPipelineVersionOutdatedWith(ctx context.Context, latestByCanvas map[string]string, pipelineID, versionID *string) bool {
	if latestByCanvas != nil {
		return documentPipelineVersionOutdatedBatch(latestByCanvas, pipelineID, versionID)
	}
	return documentPipelineVersionOutdated(ctx, pipelineID, versionID)
}

// latestVersionIDsByCanvasDocs resolves the latest version id per canvas for the
// given documents in one query, so a document list page computes every row's
// outdated flag without an N+1 of GetLatest calls. Returns nil when no document
// pins a pipeline (or on error), letting callers fall back to per-document
// resolution.
func latestVersionIDsByCanvasDocs(ctx context.Context, docs []*entity.Document) map[string]string {
	ids := make([]string, 0, len(docs))
	seen := make(map[string]struct{}, len(docs))
	for _, doc := range docs {
		if doc == nil || doc.PipelineID == nil {
			continue
		}
		id := strings.TrimSpace(*doc.PipelineID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	m, err := dao.NewUserCanvasVersionDAO().LatestIDsByCanvasIDs(ctx, dao.DB, ids)
	if err != nil {
		return nil
	}
	return m
}

// escapeSQLLikePattern escapes the SQL LIKE wildcards ('%', '_') and
// the escape character itself ('!') so a literal user-supplied
// filename can be safely interpolated into a `LIKE ? ESCAPE '!'`
// pattern. Without this, "%.png" would match any string ending in
// ".png" and "_" would match a single character — bypassing the
// filename-specific authorization check.
func escapeSQLLikePattern(s string) string {
	r := strings.NewReplacer(`!`, `!!`, `%`, `!%`, `_`, `!_`)
	return r.Replace(s)
}

// ListDocuments list documents
func (s *DocumentService) ListDocuments(ctx context.Context, page, pageSize int) ([]*DocumentResponse, int64, error) {
	offset := (page - 1) * pageSize
	documents, total, err := s.documentDAO.List(ctx, dao.DB, offset, pageSize)
	if err != nil {
		return nil, 0, err
	}

	docIDs := make([]string, 0, len(documents))
	for _, doc := range documents {
		if doc != nil && doc.ID != "" {
			docIDs = append(docIDs, doc.ID)
		}
	}
	var taskMap map[string]*entity.IngestionTask
	if s.ingestionTaskDAO != nil && len(docIDs) > 0 {
		var err error
		taskMap, err = s.ingestionTaskDAO.GetLatestByDocumentIDs(ctx, dao.DB, docIDs)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to get ingestion tasks for documents: %w", err)
		}
	}
	latestEventsByDocument, err := s.latestIngestionEventsByDocument(ctx, taskMap)
	if err != nil {
		common.Warn(fmt.Sprintf("failed to get latest ingestion events for documents: %v", err))
		latestEventsByDocument = make(map[string]*service.IngestionEventItem)
	}

	latestVersionByCanvas := latestVersionIDsByCanvasDocs(ctx, documents)
	responses := make([]*DocumentResponse, len(documents))
	for i, doc := range documents {
		var task *entity.IngestionTask
		var latestEvent *service.IngestionEventItem
		if taskMap != nil && doc != nil {
			task = taskMap[doc.ID]
			latestEvent = latestEventsByDocument[doc.ID]
		}
		responses[i] = s.toResponseWithTask(ctx, doc, task, latestEvent, latestVersionByCanvas)
	}

	return responses, total, nil
}

func (s *DocumentService) GetThumbnails(ctx context.Context, docIDs []string) (map[string]string, error) {
	if len(docIDs) == 0 {
		return map[string]string{}, nil
	}

	documents, err := s.documentDAO.GetByIDs(ctx, dao.DB, docIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch document thumbnails: %w", err)
	}

	result := make(map[string]string, len(documents))
	for _, document := range documents {
		if document == nil || service.CheckDocumentAccess(ctx, document.ID, document.KbID, permission.OperationRead) != nil {
			continue
		}

		thumbnail := ""
		if document.Thumbnail != nil && *document.Thumbnail != "" {
			if strings.HasPrefix(*document.Thumbnail, imgBase64Prefix) {
				thumbnail = *document.Thumbnail
			} else {
				thumbnail = fmt.Sprintf("/api/v1/documents/%s/thumbnail", document.ID)
			}
		}

		result[document.ID] = thumbnail
	}

	return result, nil
}

// SourceDirectory is one navigable folder inside a zero-copy source.
type SourceDirectory struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Total int64  `json:"total"`
}

// ListSourceDirectories returns the folders directly under parentPath, with the
// number of documents in each subtree, so the dataset page can browse the source
// structure the same way the file page does.
func (s *DocumentService) ListSourceDirectories(ctx context.Context, kbID, parentPath string, accessScope *permission.QueryScope) ([]SourceDirectory, error) {
	counts, err := s.documentDAO.ListSourceDirectoryCounts(ctx, dao.DB, kbID, accessScope)
	if err != nil {
		return nil, err
	}
	prefix := strings.Trim(strings.TrimSpace(parentPath), "/")
	folders := make([]SourceDirectory, 0, 8)
	index := map[string]int{}
	for _, row := range counts {
		rest := row.Dir
		if prefix != "" {
			if !strings.HasPrefix(row.Dir, prefix+"/") {
				continue
			}
			rest = strings.TrimPrefix(row.Dir, prefix+"/")
		}
		name, _, _ := strings.Cut(rest, "/")
		if name == "" {
			continue
		}
		folderPath := name
		if prefix != "" {
			folderPath = prefix + "/" + name
		}
		if position, ok := index[folderPath]; ok {
			folders[position].Total += row.Total
			continue
		}
		index[folderPath] = len(folders)
		folders = append(folders, SourceDirectory{Name: name, Path: folderPath, Total: row.Total})
	}
	sort.Slice(folders, func(i, j int) bool { return folders[i].Name < folders[j].Name })
	return folders, nil
}

// ListDocumentsByDatasetID list documents by knowledge base ID
func (s *DocumentService) ListDocumentsByDatasetID(ctx context.Context, kbID, keywords string, page, pageSize int) ([]*entity.DocumentListItem, int64, error) {
	return s.ListDocumentsByDatasetIDWithOptions(ctx, dao.DocumentListOptions{
		KbID:     kbID,
		Keywords: keywords,
		OrderBy:  "create_time",
		Desc:     true,
	}, page, pageSize)
}

// ListDocumentsByDatasetIDWithOptions lists documents by knowledge base ID with filters.
func (s *DocumentService) ListDocumentsByDatasetIDWithOptions(ctx context.Context, opts dao.DocumentListOptions, page, pageSize int) ([]*entity.DocumentListItem, int64, error) {
	opts.Offset = (page - 1) * pageSize
	opts.Limit = pageSize
	if opts.OrderBy == "" {
		opts.OrderBy = "create_time"
	}
	documents, total, err := s.documentDAO.ListByKBIDWithOptions(ctx, dao.DB, opts)
	if err != nil {
		return nil, 0, err
	}
	responses := make([]*entity.DocumentListItem, len(documents))
	for i, doc := range documents {
		responses[i] = doc
	}

	return responses, total, nil
}

// GetDocumentFiltersByDatasetID returns aggregate filter values for documents in a dataset.
func (s *DocumentService) GetDocumentFiltersByDatasetID(ctx context.Context, opts dao.DocumentListOptions) (map[string]interface{}, int64, error) {
	filters, total, err := s.documentDAO.GetFilterByKBID(ctx, dao.DB, opts)
	if err != nil {
		return nil, 0, err
	}
	docIDs, err := s.documentDAO.ListIDsByKBIDWithOptions(ctx, dao.DB, opts)
	if err != nil {
		return nil, 0, err
	}
	metadataFilter, err := s.getDocumentMetadataFilter(ctx, opts.KbID, docIDs)
	if err != nil {
		return nil, 0, err
	}
	filters["metadata"] = metadataFilter
	if permission.ResourcePermissionFilterEnabled() {
		permissionFilters, err := s.documentPermissionFilterCounts(ctx, opts)
		if err != nil {
			return nil, 0, err
		}
		filters["permission"] = permissionFilters
	}
	return filters, total, nil
}

type documentPermissionFilter struct {
	ID    string `json:"id"`
	Count int64  `json:"count"`
}

func (s *DocumentService) documentPermissionFilterCounts(ctx context.Context, opts dao.DocumentListOptions) ([]documentPermissionFilter, error) {
	filters := make([]documentPermissionFilter, 0, 4)
	checker := permission.NewDatabaseChecker(dao.DB)
	cachedCtx := permission.WithRequestCache(ctx)
	query := permission.ScopeQuery{
		Kind:      permission.ResourceKindDocument,
		Parent:    permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: opts.KbID},
		Operation: permission.OperationRead,
	}
	for _, option := range []struct {
		id         string
		permission int32
	}{
		{"read", permission.ResourcePermissionRead},
		{"write", permission.ResourcePermissionWrite},
		{"manage", permission.ResourcePermissionManage},
		{"owner", permission.ResourcePermissionOwner},
	} {
		filterQuery := query
		filterQuery.PermissionFilter = option.permission
		accessScope, err := checker.QueryScope(cachedCtx, filterQuery)
		if err != nil {
			return nil, err
		}
		filterOpts := opts
		filterOpts.AccessScope = &accessScope
		count, err := s.documentDAO.CountByKBIDWithOptions(cachedCtx, dao.DB, filterOpts)
		if err != nil {
			return nil, err
		}
		filters = append(filters, documentPermissionFilter{ID: option.id, Count: count})
	}
	return filters, nil
}

func (s *DocumentService) getDocumentMetadataFilter(ctx context.Context, kbID string, docIDs []string) (map[string]interface{}, error) {
	metadataByKey, err := s.GetMetadataByKBs(ctx, []string{kbID})
	if err != nil {
		return nil, err
	}
	candidateSet := make(map[string]bool, len(docIDs))
	for _, docID := range docIDs {
		candidateSet[docID] = true
	}

	metadataCounter := map[string]interface{}{}
	docIDsWithMetadata := map[string]bool{}
	for key, rawValues := range metadataByKey {
		values, ok := rawValues.(map[string][]string)
		if !ok {
			continue
		}
		valueCounter := map[string]int64{}
		for value, valueDocIDs := range values {
			for _, docID := range valueDocIDs {
				if !candidateSet[docID] {
					continue
				}
				valueCounter[value]++
				docIDsWithMetadata[docID] = true
			}
		}
		if len(valueCounter) > 0 {
			metadataCounter[key] = valueCounter
		}
	}
	metadataCounter["empty_metadata"] = map[string]int64{"true": int64(len(docIDs) - len(docIDsWithMetadata))}
	return metadataCounter, nil
}

// ListDocumentIDsByDatasetIDWithOptions lists matching document IDs without pagination.
func (s *DocumentService) ListDocumentIDsByDatasetIDWithOptions(ctx context.Context, opts dao.DocumentListOptions) ([]string, error) {
	return s.documentDAO.ListIDsByKBIDWithOptions(ctx, dao.DB, opts)
}

// GetDocumentsByAuthorID get documents by author ID
func (s *DocumentService) GetDocumentsByAuthorID(ctx context.Context, authorID, page, pageSize int) ([]*DocumentResponse, int64, error) {
	offset := (page - 1) * pageSize
	documents, total, err := s.documentDAO.GetByAuthorID(ctx, dao.DB, fmt.Sprintf("%d", authorID), offset, pageSize)
	if err != nil {
		return nil, 0, err
	}

	docIDs := make([]string, 0, len(documents))
	for _, doc := range documents {
		if doc != nil && doc.ID != "" {
			docIDs = append(docIDs, doc.ID)
		}
	}
	var taskMap map[string]*entity.IngestionTask
	if s.ingestionTaskDAO != nil && len(docIDs) > 0 {
		var err error
		taskMap, err = s.ingestionTaskDAO.GetLatestByDocumentIDs(ctx, dao.DB, docIDs)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to get ingestion tasks for documents: %w", err)
		}
	}
	latestEventsByDocument, err := s.latestIngestionEventsByDocument(ctx, taskMap)
	if err != nil {
		common.Warn(fmt.Sprintf("failed to get latest ingestion events for documents: %v", err))
		latestEventsByDocument = make(map[string]*service.IngestionEventItem)
	}

	latestVersionByCanvas := latestVersionIDsByCanvasDocs(ctx, documents)
	responses := make([]*DocumentResponse, len(documents))
	for i, doc := range documents {
		var task *entity.IngestionTask
		var latestEvent *service.IngestionEventItem
		if taskMap != nil && doc != nil {
			task = taskMap[doc.ID]
			latestEvent = latestEventsByDocument[doc.ID]
		}
		responses[i] = s.toResponseWithTask(ctx, doc, task, latestEvent, latestVersionByCanvas)
	}

	return responses, total, nil
}

// toResponse convert model.Document to DocumentResponse
func (s *DocumentService) toResponse(ctx context.Context, doc *entity.Document) (*DocumentResponse, error) {
	if s.ingestionTaskDAO == nil || doc == nil || doc.ID == "" {
		return s.toResponseWithTask(ctx, doc, nil, nil, nil), nil
	}
	task, err := s.ingestionTaskDAO.GetByDocumentID(ctx, dao.DB, doc.ID)
	if err != nil {
		return nil, fmt.Errorf("get ingestion task for document %s: %w", doc.ID, err)
	}
	latestEventsByDocument, err := s.latestIngestionEventsByDocument(ctx, map[string]*entity.IngestionTask{doc.ID: task})
	if err != nil {
		common.Warn(fmt.Sprintf("get latest ingestion event for document %s: %v", doc.ID, err))
		latestEventsByDocument = make(map[string]*service.IngestionEventItem)
	}
	return s.toResponseWithTask(ctx, doc, task, latestEventsByDocument[doc.ID], nil), nil
}

func (s *DocumentService) latestIngestionEventsByDocument(ctx context.Context, tasksByDocument map[string]*entity.IngestionTask) (map[string]*service.IngestionEventItem, error) {
	result := make(map[string]*service.IngestionEventItem)
	if len(tasksByDocument) == 0 {
		return result, nil
	}
	runIDs := make([]string, 0, len(tasksByDocument))
	for _, task := range tasksByDocument {
		if task != nil && task.PipelineLogID != nil && *task.PipelineLogID != "" {
			runIDs = append(runIDs, *task.PipelineLogID)
		}
	}
	if len(runIDs) == 0 {
		return result, nil
	}
	latestByRun, err := s.LatestIngestionEventsByPipelineLogIDs(ctx, runIDs)
	if err != nil {
		return nil, err
	}
	for documentID, task := range tasksByDocument {
		if task == nil || task.PipelineLogID == nil {
			continue
		}
		event := latestByRun[*task.PipelineLogID]
		if event == nil {
			continue
		}
		result[documentID] = event
	}
	return result, nil
}

// LatestIngestionEventsByPipelineLogIDs projects one real latest event for
// every supplied run in a single batch query. Document list mappers receive
// this data from their caller and never perform per-row event lookups.
func (s *DocumentService) LatestIngestionEventsByPipelineLogIDs(ctx context.Context, pipelineLogIDs []string) (map[string]*service.IngestionEventItem, error) {
	eventDAO := s.ingestionTaskLogDAO
	if eventDAO == nil {
		eventDAO = dao.NewIngestionTaskLogDAO()
	}
	latestByRun, err := eventDAO.LatestEventsByPipelineLogIDs(ctx, dao.DB, pipelineLogIDs)
	if err != nil {
		return nil, err
	}
	items := make(map[string]*service.IngestionEventItem, len(latestByRun))
	for runID, event := range latestByRun {
		item := service.IngestionEventItemFromLog(event)
		items[runID] = &item
	}
	return items, nil
}

func (s *DocumentService) toResponseWithTask(ctx context.Context, doc *entity.Document, task *entity.IngestionTask, latestEvent *service.IngestionEventItem, latestByCanvas map[string]string) *DocumentResponse {
	if doc == nil {
		return nil
	}
	createdAt := ""
	if doc.CreateTime != nil {
		// Check if timestamp is in milliseconds (13 digits) or seconds (10 digits)
		var ts int64
		if *doc.CreateTime > 1000000000000 {
			// Milliseconds - convert to seconds
			ts = *doc.CreateTime / 1000
		} else {
			ts = *doc.CreateTime
		}
		createdAt = time.Unix(ts, 0).Format("2006-01-02 15:04:05")
	}
	updatedAt := ""
	if doc.UpdateTime != nil {
		// Accept both historical second-based values and current millisecond-based values.
		ts := *doc.UpdateTime
		if ts > 1000000000000 {
			ts /= 1000
		}
		updatedAt = time.Unix(ts, 0).Format("2006-01-02 15:04:05")
	}
	taskStatus := ""
	if task != nil && task.Status != "" {
		taskStatus = task.Status
	}
	// Only the empty-parse marker distinguishes an empty parse from no parse.
	if doc.RestoredVersion != nil && doc.ChunkNum == 0 {
		if known, err := chunkversion.HasEmptyParseMarker(ctx, dao.DB, doc.ID); err == nil && known {
			doc.RestoredFromParse = true
		}
	}
	ingestionStatus := doc.IngestionStatusWith(taskStatus)
	return &DocumentResponse{
		ID:                doc.ID,
		Name:              doc.Name,
		KbID:              doc.KbID,
		ParserID:          doc.ParserID,
		PipelineID:        doc.PipelineID,
		PipelineVersionID: doc.PipelineVersionID,
		// True when the pinned version is no longer the latest of its canvas.
		// Informational only; never blocks parse.
		PipelineVersionOutdated: documentPipelineVersionOutdatedWith(ctx, latestByCanvas, doc.PipelineID, doc.PipelineVersionID),
		Type:                    doc.Type,
		SourceType:              doc.SourceType,
		CreatedBy:               doc.CreatedBy,
		Location:                doc.Location,
		SourceLocator:           doc.SourceLocator,
		Size:                    doc.Size,
		TokenNum:                doc.TokenNum,
		ChunkNum:                doc.ChunkNum,
		Progress:                doc.Progress,
		ProgressMsg:             doc.ProgressMsg,
		LatestIngestionEvent:    latestEvent,
		ProcessBeginAt:          doc.ProcessBeginAt,
		ProcessDuration:         doc.ProcessDuration,
		Suffix:                  doc.Suffix,
		RestoredVersion:         doc.RestoredVersion,
		IngestionStatus:         ingestionStatus,
		Status:                  doc.Status,
		CreatedAt:               createdAt,
		UpdatedAt:               updatedAt,
	}
}
