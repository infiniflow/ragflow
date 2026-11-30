//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package permission

import (
	"context"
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
	apply                func(*gorm.DB) *gorm.DB
	coversValidDocuments func(*gorm.DB) (bool, error)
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

// Intersect returns a scope that admits only rows allowed by both scopes.
func (s QueryScope) Intersect(other QueryScope) QueryScope {
	return QueryScope{apply: func(query *gorm.DB) *gorm.DB {
		return other.Apply(s.Apply(query))
	}}
}

// ListReadableDocumentIDs returns the requested documents visible to the
// current user in the given datasets. A nil candidate list means all readable
// documents; a non-nil empty list matches no documents.
//
// all reports that the index can be searched without a document ID filter.
// Callers must recheck the returned source documents before using the results,
// because the index and the database can change independently.
func ListReadableDocumentIDs(ctx context.Context, db *gorm.DB, datasetIDs, candidateIDs []string) (documentIDs []string, all bool, err error) {
	checker := NewDatabaseChecker(db)
	datasetIDs = uniqueTrimmed(datasetIDs)
	if candidateIDs != nil && len(candidateIDs) == 0 {
		for _, datasetID := range datasetIDs {
			if err := checker.CheckResource(ctx, ResourceRef{Kind: ResourceKindDataset, ID: datasetID}, OperationRead); err != nil {
				return nil, false, err
			}
		}
		return []string{}, false, nil
	}

	scopes := make([]QueryScope, len(datasetIDs))
	validDocuments := func(datasetID string) *gorm.DB {
		query := db.WithContext(ctx).Table("document").
			Where("document.kb_id = ? AND document.status = ?", datasetID, string(entity.StatusValid))
		if candidateIDs != nil {
			query = query.Where("document.id IN ?", candidateIDs)
		}
		return query
	}
	all = candidateIDs == nil && len(datasetIDs) > 0
	for i, datasetID := range datasetIDs {
		scopes[i], err = checker.QueryScope(ctx, ScopeQuery{
			Kind:      ResourceKindDocument,
			Parent:    ResourceRef{Kind: ResourceKindDataset, ID: datasetID},
			Operation: OperationRead,
		})
		if err != nil {
			return nil, false, err
		}
		if !all {
			continue
		}
		if scopes[i].coversValidDocuments == nil {
			all = false
			continue
		}
		all, err = scopes[i].coversValidDocuments(validDocuments(datasetID))
		if err != nil {
			return nil, false, err
		}
	}
	if all {
		return nil, true, nil
	}

	seenDocuments := make(map[string]struct{})
	for i, datasetID := range datasetIDs {
		var accessibleIDs []string
		if err := scopes[i].Apply(validDocuments(datasetID).Select("document.id")).Pluck("document.id", &accessibleIDs).Error; err != nil {
			return nil, false, err
		}
		for _, id := range accessibleIDs {
			if _, exists := seenDocuments[id]; exists {
				continue
			}
			seenDocuments[id] = struct{}{}
			documentIDs = append(documentIDs, id)
		}
	}
	return documentIDs, false, nil
}

func uniqueTrimmed(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	unique := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		unique = append(unique, value)
	}
	return unique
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
