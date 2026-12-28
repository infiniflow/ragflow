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

package esoscommon

import (
	"context"
	"encoding/json"
	"fmt"

	"ragflow/internal/common"
	"ragflow/internal/engine/types"

	"go.uber.org/zap"
)

// IndexExistsForDelete logs the delete operation, checks index existence via
// checkExists, wraps lookup errors, and warns before skipping when absent.
func IndexExistsForDelete(
	ctx context.Context,
	logMsg, indexName string,
	condition map[string]interface{},
	checkExists func(context.Context, string) (bool, error),
) (bool, error) {
	common.Info(logMsg, zap.String("index_name", indexName), zap.Any("condition", condition))
	exists, err := checkExists(ctx, indexName)
	if err != nil {
		return false, fmt.Errorf("failed to check index existence: %w", err)
	}
	if !exists {
		common.Warn(fmt.Sprintf("Index %s does not exist, skipping delete", indexName))
		return false, nil
	}
	return true, nil
}

// BuildDeleteChunksBody validates and serializes the delete_by_query request
// body shared by Elasticsearch and OpenSearch chunk deletion.
func BuildDeleteChunksBody(
	condition map[string]interface{},
	indexName, datasetID, abortPrefix string,
	buildCompound func(map[string]interface{}) map[string]interface{},
	buildMustNot func(interface{}) []map[string]interface{},
) ([]byte, error) {
	scoped := CopyFields(condition)
	if err := validateDeleteIDCondition(scoped, indexName, abortPrefix); err != nil {
		return nil, err
	}
	scoped["kb_id"] = datasetID
	scoped = types.CompilationFilter(scoped)

	mustClauses := appendDeleteIDClause(nil, scoped["id"])
	filterClauses := appendDeleteKBClause(nil, scoped["kb_id"])
	var mustNotClauses []map[string]interface{}

	for k, v := range scoped {
		filterClauses, mustClauses, mustNotClauses = appendDeleteConditionClause(
			k, v, filterClauses, mustClauses, mustNotClauses, buildCompound, buildMustNot,
		)
	}

	qry, err := assembleDeleteQuery(scoped, indexName, filterClauses, mustClauses, mustNotClauses)
	if err != nil {
		return nil, err
	}
	bodyBytes, err := json.Marshal(map[string]interface{}{"query": qry})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal delete body: %w", err)
	}
	return bodyBytes, nil
}

func validateDeleteIDCondition(condition map[string]interface{}, indexName, abortPrefix string) error {
	idVal, ok := condition["id"]
	if !ok {
		return nil
	}
	items, isList := ConditionTermsList(idVal)
	if idVal == nil || (isList && len(items) == 0) {
		return fmt.Errorf("%s delete aborted: empty id list on index %s", abortPrefix, indexName)
	}
	return nil
}

func appendDeleteIDClause(mustClauses []map[string]interface{}, idVal interface{}) []map[string]interface{} {
	if idVal == nil {
		return mustClauses
	}
	if id, ok := idVal.(string); ok {
		return append(mustClauses, map[string]interface{}{
			"term": map[string]interface{}{"id": id},
		})
	}
	items, isList := ConditionTermsList(idVal)
	if !isList {
		return mustClauses
	}
	ids := make([]interface{}, 0, len(items))
	for _, item := range items {
		if id, ok := item.(string); ok {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return mustClauses
	}
	return append(mustClauses, map[string]interface{}{
		"terms": map[string]interface{}{"id": ids},
	})
}

func appendDeleteKBClause(filterClauses []map[string]interface{}, kbVal interface{}) []map[string]interface{} {
	if kbID, ok := kbVal.(string); ok && kbID != "" {
		return append(filterClauses, map[string]interface{}{
			"term": map[string]interface{}{"kb_id": kbID},
		})
	}
	return filterClauses
}

func appendDeleteConditionClause(
	k string,
	v interface{},
	filterClauses, mustClauses, mustNotClauses []map[string]interface{},
	buildCompound func(map[string]interface{}) map[string]interface{},
	buildMustNot func(interface{}) []map[string]interface{},
) ([]map[string]interface{}, []map[string]interface{}, []map[string]interface{}) {
	switch k {
	case "id", "kb_id":
		return filterClauses, mustClauses, mustNotClauses
	case "and", "or":
		return append(filterClauses, buildCompound(map[string]interface{}{k: v})), mustClauses, mustNotClauses
	case "exists":
		return append(filterClauses, map[string]interface{}{"exists": map[string]interface{}{"field": v}}), mustClauses, mustNotClauses
	case "must_not":
		return filterClauses, mustClauses, append(mustNotClauses, buildMustNot(v)...)
	default:
		return filterClauses, appendDeleteScalarOrTermsClause(mustClauses, k, v), mustNotClauses
	}
}

func appendDeleteScalarOrTermsClause(mustClauses []map[string]interface{}, k string, v interface{}) []map[string]interface{} {
	if v == nil {
		return mustClauses
	}
	if items, ok := ConditionTermsList(v); ok {
		return append(mustClauses, map[string]interface{}{"terms": map[string]interface{}{k: items}})
	}
	switch v.(type) {
	case string, int:
		return append(mustClauses, map[string]interface{}{"term": map[string]interface{}{k: v}})
	default:
		return mustClauses
	}
}

func assembleDeleteQuery(
	condition map[string]interface{},
	indexName string,
	filterClauses, mustClauses, mustNotClauses []map[string]interface{},
) (map[string]interface{}, error) {
	if len(filterClauses) == 0 && len(mustClauses) == 0 && len(mustNotClauses) == 0 {
		if len(condition) > 0 {
			return nil, fmt.Errorf("ES delete aborted: non-empty condition yielded match_all query on index %s", indexName)
		}
		return map[string]interface{}{"match_all": map[string]interface{}{}}, nil
	}
	boolMap := map[string]interface{}{}
	if len(filterClauses) > 0 {
		boolMap["filter"] = filterClauses
	}
	if len(mustClauses) > 0 {
		boolMap["must"] = mustClauses
	}
	if len(mustNotClauses) > 0 {
		boolMap["must_not"] = mustNotClauses
	}
	return map[string]interface{}{"bool": boolMap}, nil
}

// ParseDeleteByQueryResult extracts the deleted chunk count and surfaces
// partial failures or timeouts from a 200 delete_by_query response.
func ParseDeleteByQueryResult(result map[string]interface{}, indexName, engineLabel string) (int64, error) {
	deleted := int64(0)
	if d, ok := result["deleted"].(float64); ok {
		deleted = int64(d)
	}
	if timedOut, _ := result["timed_out"].(bool); timedOut {
		return deleted, fmt.Errorf("%s delete by query timed out after deleting %d chunks from %s", engineLabel, deleted, indexName)
	}
	if failures, ok := result["failures"].([]interface{}); ok && len(failures) > 0 {
		return deleted, fmt.Errorf("%s delete by query reported %d failures after deleting %d chunks from %s", engineLabel, len(failures), deleted, indexName)
	}
	return deleted, nil
}
