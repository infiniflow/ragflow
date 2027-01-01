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

package contextapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"
)

// scopeIDs reads a dataset-id array argument, validates its shape and returns
// the deduplicated ids in request order. max <= 0 means no upper bound.
func scopeIDs(args map[string]any, key string, max int) ([]string, error) {
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil, badRequest(fmt.Sprintf("%s is required", key))
	}
	ids, err := stringList(raw)
	if err != nil {
		return nil, badRequest(fmt.Sprintf("%s must be an array of strings", key))
	}
	out := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, rawID := range ids {
		id := strings.TrimSpace(rawID)
		if id == "" {
			return nil, badRequest(fmt.Sprintf("%s must not contain empty values", key))
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil, badRequest(fmt.Sprintf("%s must contain at least one dataset id", key))
	}
	if max > 0 && len(out) > max {
		return nil, badRequest(fmt.Sprintf("%s must contain at most %d dataset ids", key, max))
	}
	return out, nil
}

// documentIDs collects document ids named by the given argument keys. Each key
// may hold a single string or an array of strings.
func documentIDs(args map[string]any, keys ...string) ([]string, error) {
	var out []string
	for _, key := range keys {
		raw, ok := args[key]
		if !ok || raw == nil {
			continue
		}
		switch value := raw.(type) {
		case string:
			if id := strings.TrimSpace(value); id != "" {
				out = append(out, id)
			}
		default:
			ids, err := stringList(raw)
			if err != nil {
				return nil, badRequest(fmt.Sprintf("%s must be a string or an array of strings", key))
			}
			for _, rawID := range ids {
				if id := strings.TrimSpace(rawID); id != "" {
					out = append(out, id)
				}
			}
		}
	}
	return out, nil
}

func stringList(raw any) ([]string, error) {
	switch value := raw.(type) {
	case []string:
		return value, nil
	case []any:
		out := make([]string, 0, len(value))
		for _, item := range value {
			str, ok := item.(string)
			if !ok {
				return nil, errors.New("array element is not a string")
			}
			out = append(out, str)
		}
		return out, nil
	default:
		return nil, errors.New("value is not an array")
	}
}

// authorizeDatasets checks use access to every dataset in one batch and
// returns the caller context plus the tenant the tools should run under. A
// caller without an active tenant (standalone MCP credentials) inherits the
// first dataset's owning tenant so the agentic tools have a tenant to run in.
func authorizeDatasets(ctx context.Context, datasetIDs []string) (context.Context, string, error) {
	db := dao.DB
	if db == nil {
		return ctx, "", serverError("database is not initialized")
	}
	refs := make([]permission.ResourceRef, 0, len(datasetIDs))
	for _, id := range datasetIDs {
		refs = append(refs, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: id})
	}
	if err := permission.CheckResources(ctx, permission.NewDatabaseChecker(db), refs, permission.OperationUse); err != nil {
		code, normalized := permissionresponse.Normalize(err)
		return ctx, "", &Error{Status: int(code), Code: code, Message: normalized.Error()}
	}
	kbs, err := dao.NewKnowledgebaseDAO().GetByIDs(ctx, db, datasetIDs)
	if err != nil {
		return ctx, "", serverError(fmt.Sprintf("load datasets: %v", err))
	}
	byID := make(map[string]string, len(kbs)*2)
	for _, kb := range kbs {
		if kb == nil {
			continue
		}
		byID[kb.ID] = kb.TenantID
		if _, exists := byID[strings.ToLower(kb.ID)]; !exists {
			byID[strings.ToLower(kb.ID)] = kb.TenantID
		}
	}
	tenantID := permission.TenantIDFromContext(ctx)
	for _, id := range datasetIDs {
		kbTenant, ok := byID[id]
		if !ok {
			kbTenant, ok = byID[strings.ToLower(id)]
		}
		if !ok {
			return ctx, "", notFound(fmt.Sprintf("dataset %q not found", id))
		}
		if tenantID == "" && strings.TrimSpace(kbTenant) != "" {
			tenantID = strings.TrimSpace(kbTenant)
		}
	}
	if tenantID != "" && permission.TenantIDFromContext(ctx) == "" {
		ctx = permission.WithIdentity(ctx, permission.UserIDFromContext(ctx), tenantID)
	}
	return ctx, tenantID, nil
}

// authorizeDocuments verifies every named document exists and belongs to one
// of the authorized datasets, so a caller cannot read a document outside the
// declared dataset scope by guessing its id.
func authorizeDocuments(ctx context.Context, datasetIDs, docIDs []string) error {
	if len(docIDs) == 0 {
		return nil
	}
	db := dao.DB
	if db == nil {
		return serverError("database is not initialized")
	}
	allowed := make(map[string]struct{}, len(datasetIDs))
	for _, id := range datasetIDs {
		allowed[id] = struct{}{}
	}
	docDAO := dao.NewDocumentDAO()
	seen := make(map[string]struct{}, len(docIDs))
	for _, id := range docIDs {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		doc, err := docDAO.GetByID(ctx, db, id)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return notFound(fmt.Sprintf("document %q not found", id))
			}
			return serverError(fmt.Sprintf("look up document %q: %v", id, err))
		}
		if doc == nil {
			return notFound(fmt.Sprintf("document %q not found", id))
		}
		if _, ok := allowed[doc.KbID]; !ok {
			return forbidden(fmt.Sprintf("document %q is outside the authorized dataset scope", id))
		}
	}
	return nil
}

// withoutKeys returns a shallow copy of args with the named keys removed.
func withoutKeys(args map[string]any, keys ...string) map[string]any {
	out := make(map[string]any, len(args))
	for key, value := range args {
		out[key] = value
	}
	for _, key := range keys {
		delete(out, key)
	}
	return out
}

// invokeTool runs an agentic tool with JSON arguments and wraps its text
// output as a context result.
func invokeTool(ctx context.Context, t tool.InvokableTool, args map[string]any) (Result, error) {
	payload, err := json.Marshal(args)
	if err != nil {
		return Result{}, badRequest(fmt.Sprintf("encode arguments: %v", err))
	}
	out, err := t.InvokableRun(ctx, string(payload))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Result{}, &Error{Status: 504, Code: common.CodeTimeoutError, Message: ctxErr.Error()}
		}
		return Result{}, serverError(err.Error())
	}
	return Result{ContentType: contentTypeOf(out), Content: out}, nil
}

func contentTypeOf(content string) string {
	switch trimmed := strings.TrimSpace(content); {
	case strings.HasPrefix(trimmed, "<"):
		return "text/xml"
	case strings.HasPrefix(trimmed, "{"), strings.HasPrefix(trimmed, "["):
		return "application/json"
	default:
		return "text/plain"
	}
}
