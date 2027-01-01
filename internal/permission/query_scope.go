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

package permission

import (
	"context"
	"database/sql"
	"strings"

	"ragflow/internal/entity"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// QueryScope applies an authorization predicate to a database query. It is
// intended for resource listings so authorization, counting, and pagination
// happen in the database query rather than after materializing every resource
// ID.
//
// The zero value denies all rows.
type QueryScope struct {
	apply func(*gorm.DB) *gorm.DB
}

// Apply adds this authorization predicate to query. A zero-value scope fails
// closed by adding a predicate that matches no rows.
func (s QueryScope) Apply(query *gorm.DB) *gorm.DB {
	if query == nil {
		return nil
	}
	if s.apply == nil {
		return query.Where("1 = 0")
	}
	return s.apply(query)
}

// SyncLogQueryScope returns the SQL authorization scope for linked sync logs
// when the active policy can construct it. An empty connector ID selects the visible connectors.
func (c *Checker) SyncLogQueryScope(ctx context.Context, connectorID string) (QueryScope, bool, error) {
	if c == nil || c.policy == nil {
		return QueryScope{}, false, ErrSourceUnavailable
	}
	policy, ok := c.policy.(interface {
		syncLogQueryScope(context.Context, string) (QueryScope, error)
	})
	if !ok {
		return QueryScope{}, false, nil
	}
	scope, err := policy.syncLogQueryScope(ctx, connectorID)
	return scope, true, err
}

// Intersect returns a scope that admits only rows allowed by both scopes.
func (s QueryScope) Intersect(other QueryScope) QueryScope {
	return QueryScope{apply: func(query *gorm.DB) *gorm.DB {
		return other.Apply(s.Apply(query))
	}}
}

// Bound the number of parameters per statement and leave room for the
// dataset and permission predicates on SQLite and MySQL.
const documentCandidateBatchSize = 10000

type readableDocument struct {
	ID   string
	KbID string
}

func scanReadableDocuments(query *gorm.DB, candidates []string) ([]readableDocument, error) {
	query = query.Select("document.id, document.kb_id")
	if len(candidates) <= documentCandidateBatchSize {
		if candidates != nil {
			query = query.Where("document.id IN ?", candidates)
		}
		var rows []readableDocument
		err := query.Scan(&rows).Error
		return rows, err
	}

	// A single IN returns each matching row once, even for repeated ids.
	// Deduplicate the actual matches across statements, not just the input.
	seen := make(map[string]struct{})
	var rows []readableDocument
	for len(candidates) > 0 {
		n := min(len(candidates), documentCandidateBatchSize)
		batch := candidates[:n]
		candidates = candidates[n:]
		var part []readableDocument
		// Start from the original scope each time, without earlier IN clauses.
		if err := query.Session(&gorm.Session{}).Where("document.id IN ?", batch).Scan(&part).Error; err != nil {
			return nil, err
		}
		for _, row := range part {
			if _, ok := seen[row.ID]; !ok {
				seen[row.ID] = struct{}{}
				rows = append(rows, row)
			}
		}
	}
	return rows, nil
}

// ListReadableDocumentIDs returns the requested documents visible to the
// current user in the given datasets. A nil candidate list means all readable
// documents; a non-nil empty list matches no documents.
func ListReadableDocumentIDs(ctx context.Context, db *gorm.DB, datasetIDs, candidateIDs []string) ([]string, error) {
	if len(candidateIDs) <= documentCandidateBatchSize {
		return queryReadableDocumentIDs(ctx, db, datasetIDs, candidateIDs)
	}

	// A wide selection takes multiple statements. Reuse the caller's
	// snapshot when one exists instead of opening a savepoint per read.
	var ids []string
	err := db.WithContext(ctx).Session(&gorm.Session{DisableNestedTransaction: true}).Transaction(func(tx *gorm.DB) error {
		var err error
		ids, err = queryReadableDocumentIDs(ctx, tx, datasetIDs, candidateIDs)
		return err
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

func queryReadableDocumentIDs(ctx context.Context, db *gorm.DB, datasetIDs, candidateIDs []string) ([]string, error) {
	ids := make([]string, 0, len(datasetIDs))
	for _, id := range datasetIDs {
		ids = append(ids, strings.TrimSpace(id))
	}
	ids = uniqueStringValues(ids)
	if len(ids) == 0 {
		if candidateIDs != nil && len(candidateIDs) == 0 {
			return []string{}, nil
		}
		return nil, nil
	}

	checker := NewDatabaseChecker(db)
	if batch, ok := checker.policy.(interface {
		documentReadScope(context.Context, []string) (QueryScope, error)
	}); ok {
		scope, err := batch.documentReadScope(ctx, ids)
		if err != nil {
			return nil, err
		}
		if candidateIDs != nil && len(candidateIDs) == 0 {
			return []string{}, nil
		}
		query := scope.Apply(db.WithContext(ctx).Table("document")).Where("document.status = ?", string(entity.StatusValid))
		rows, err := scanReadableDocuments(query, candidateIDs)
		if err != nil {
			return nil, err
		}
		return documentsInDatasetOrder(ids, rows), nil
	}
	return readableDocumentsByDataset(ctx, checker, db, ids, candidateIDs)
}

func documentsInDatasetOrder(datasetIDs []string, rows []readableDocument) []string {
	byDataset := make(map[string][]string, len(datasetIDs))
	for _, row := range rows {
		byDataset[row.KbID] = append(byDataset[row.KbID], row.ID)
	}
	var results []string
	for _, id := range datasetIDs {
		results = append(results, byDataset[id]...)
	}
	return results
}

func readableDocumentsByDataset(ctx context.Context, checker *Checker, db *gorm.DB, datasetIDs, candidateIDs []string) ([]string, error) {
	if candidateIDs != nil && len(candidateIDs) == 0 {
		for _, datasetID := range datasetIDs {
			if err := checker.CheckResource(ctx, ResourceRef{Kind: ResourceKindDataset, ID: datasetID}, OperationRead); err != nil {
				return nil, err
			}
		}
		return []string{}, nil
	}
	seenDocuments := make(map[string]struct{})
	var documentIDs []string
	for _, datasetID := range datasetIDs {
		scope, err := checker.QueryScope(ctx, ScopeQuery{
			Kind:      ResourceKindDocument,
			Parent:    ResourceRef{Kind: ResourceKindDataset, ID: datasetID},
			Operation: OperationRead,
		})
		if err != nil {
			return nil, err
		}
		query := db.WithContext(ctx).Table("document").
			Where("document.kb_id = ? AND document.status = ?", datasetID, string(entity.StatusValid))
		rows, err := scanReadableDocuments(scope.Apply(query), candidateIDs)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			id := row.ID
			if _, exists := seenDocuments[id]; exists {
				continue
			}
			seenDocuments[id] = struct{}{}
			documentIDs = append(documentIDs, id)
		}
	}
	return documentIDs, nil
}

// DocumentScopeCoverageThreshold is the readable-document count at which the
// coverage check starts running. Below it a caller keeps sending the explicit
// id list: a list that small cannot exceed a stock terms-query limit, so the
// extra COUNT on every search is not worth paying.
const DocumentScopeCoverageThreshold = 65536

// ListReadableDocumentScope returns the readable document ids of datasetIDs
// together with whether they provably cover every document row of those
// datasets.
//
// Both reads happen inside one repeatable-read transaction, so the list and the
// row count describe the same state. That matters because coverage is what lets
// a search drop its doc_id filter: with the two reads in separate
// transactions, a document deleted between them could shrink the row count
// onto a partial grant, and the search would then scope by kb_id alone and
// return documents the caller cannot read.
//
// A candidate list narrows the result, so it never proves coverage.
func ListReadableDocumentScope(ctx context.Context, db *gorm.DB, datasetIDs, candidateIDs []string) ([]string, bool, error) {
	return listReadableDocumentScope(ctx, db, datasetIDs, candidateIDs, DocumentScopeCoverageThreshold)
}

func listReadableDocumentScope(ctx context.Context, db *gorm.DB, datasetIDs, candidateIDs []string, minCount int) ([]string, bool, error) {
	var (
		ids     []string
		covered bool
	)
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		ids, err = ListReadableDocumentIDs(ctx, tx, datasetIDs, candidateIDs)
		if err != nil {
			return err
		}
		if candidateIDs != nil {
			return nil
		}
		covered, err = documentScopeCoversAllDocuments(ctx, tx, datasetIDs, ids, minCount)
		return err
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, false, err
	}
	return ids, covered, nil
}

// documentScopeCoversAllDocuments reports whether readableIDs provably equals
// every document row in datasetIDs.
//
// readableIDs comes from ListReadableDocumentIDs, so every id is a valid
// document belonging to one of datasetIDs: the list is a subset of those rows.
// Comparing its length with the unfiltered row count therefore proves set
// equality, and equality is what lets a caller drop the doc_id filter and scope
// by kb_id alone without widening what the user can see.
//
// The two reads have to describe the same state, which is why callers go through
// ListReadableDocumentScope: a row deleted between the id read and this count
// could otherwise make a partial grant look complete.
//
// The count deliberately omits the status predicate the read scope applies. A
// dataset holding any non-valid document can never reach the total, so coverage
// is refused and the caller keeps the explicit id list. That is the
// conservative outcome: a non-valid document's chunks may still be available in
// the doc engine, so kb_id alone would surface them.
func documentScopeCoversAllDocuments(ctx context.Context, db *gorm.DB, datasetIDs, readableIDs []string, minCount int) (bool, error) {
	if len(readableIDs) < minCount {
		return false, nil
	}

	ids := make([]string, 0, len(datasetIDs))
	for _, id := range datasetIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			ids = append(ids, trimmed)
		}
	}
	ids = uniqueStringValues(ids)
	if len(ids) == 0 {
		return false, nil
	}

	seen := make(map[string]struct{}, len(readableIDs))
	for _, id := range readableIDs {
		if id != "" {
			seen[id] = struct{}{}
		}
	}

	var total int64
	if err := db.WithContext(ctx).Table("document").
		Where("document.kb_id IN ?", ids).
		Count(&total).Error; err != nil {
		return false, err
	}
	return int64(len(seen)) == total, nil
}

func queryScopeForIDs(kind ResourceKind, ids []string) QueryScope {
	table, ok := resourceTable(kind)
	if !ok {
		return QueryScope{}
	}
	resourceIDs := append([]string(nil), ids...)
	return QueryScope{apply: func(query *gorm.DB) *gorm.DB {
		if len(resourceIDs) == 0 {
			return query.Where("1 = 0")
		}
		values := make([]interface{}, len(resourceIDs))
		for i, id := range resourceIDs {
			values[i] = id
		}
		return query.Where(clause.IN{
			Column: clause.Column{Table: table, Name: "id"},
			Values: values,
		})
	}}
}

func resourceTable(kind ResourceKind) (string, bool) {
	switch kind {
	case ResourceKindDataset:
		return "knowledgebase", true
	case ResourceKindDocument:
		return "document", true
	case ResourceKindCanvas:
		return "user_canvas", true
	case ResourceKindAgentSession:
		return "api_4_conversation", true
	case ResourceKindMemory:
		return "memory", true
	case ResourceKindFile, ResourceKindFolder:
		return "file", true
	case ResourceKindSearchApp:
		return "search", true
	case ResourceKindChat:
		return "dialog", true
	case ResourceKindChatSession:
		return "conversation", true
	case ResourceKindChatChannel:
		return "chat_channel", true
	case ResourceKindConnector:
		return "connector", true
	case ResourceKindSyncTask:
		return "sync_logs", true
	case ResourceKindModelProvider:
		return "tenant_model_provider", true
	case ResourceKindModelInstance:
		return "tenant_model_instance", true
	case ResourceKindModel:
		return "tenant_model", true
	case ResourceKindMCPServer:
		return "mcp_server", true
	case ResourceKindSkillSpace:
		return "skill_spaces", true
	default:
		return "", false
	}
}
