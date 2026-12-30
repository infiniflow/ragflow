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
	"fmt"
	"math"
	"strings"

	"ragflow/internal/engine/types"
)

// CheckBulkResult validates an HTTP 200 _bulk response body. Every submitted
// document must be acknowledged with a 2xx status and no error object, and the
// response must carry a boolean `errors` field and at least expectedItems items.
func CheckBulkResult(engineName string, bulkResponse map[string]interface{}, indexName string, expectedItems int) error {
	hasErrs, ok := bulkResponse["errors"].(bool)
	if !ok {
		return fmt.Errorf("%s bulk response missing boolean errors field (index %s)", engineName, indexName)
	}
	items, itemsOK := bulkResponse["items"].([]interface{})
	if !itemsOK {
		return fmt.Errorf("%s bulk response missing items array (index %s)", engineName, indexName)
	}

	failed, failures := collectBulkItemFailures(items)
	if failed > 0 {
		shown := failures
		if len(shown) > 5 {
			shown = shown[:5]
		}
		return fmt.Errorf("%s bulk request had %d item errors (index %s); first failures: %v",
			engineName, failed, indexName, shown)
	}
	if hasErrs {
		return fmt.Errorf("%s bulk request reported errors (index %s)", engineName, indexName)
	}
	if expectedItems > 0 && len(items) < expectedItems {
		return fmt.Errorf("%s bulk response incomplete (index %s): expected %d items, got %d",
			engineName, indexName, expectedItems, len(items))
	}
	return nil
}

func collectBulkItemFailures(items []interface{}) (int, []string) {
	var failures []string
	failed := 0
	for _, it := range items {
		itemFailed, itemFailures := inspectBulkItem(it)
		failed += itemFailed
		failures = append(failures, itemFailures...)
	}
	return failed, failures
}

func inspectBulkItem(it interface{}) (int, []string) {
	im, ok := it.(map[string]interface{})
	if !ok || len(im) == 0 {
		return 1, []string{"malformed bulk item"}
	}
	var failures []string
	failed := 0
	for _, op := range im {
		om, ok := op.(map[string]interface{})
		if !ok {
			failed++
			failures = append(failures, "malformed bulk item operation")
			continue
		}
		errObj, hasErrObj := om["error"]
		status := int64Field(om, "status")
		if !hasErrObj && status >= 200 && status < 300 {
			continue
		}
		failed++
		failures = append(failures, formatBulkItemFailure(om, status, errObj))
	}
	return failed, failures
}

func formatBulkItemFailure(om map[string]interface{}, status int64, errObj interface{}) string {
	docID, _ := om["_id"].(string)
	var reason string
	switch e := errObj.(type) {
	case map[string]interface{}:
		if r, ok := e["reason"].(string); ok && r != "" {
			reason = r
		} else if t, ok := e["type"].(string); ok && t != "" {
			reason = t
		}
	case string:
		reason = e
	}
	if status > 0 && reason != "" {
		reason = fmt.Sprintf("%s (status=%d)", reason, status)
	} else if status > 0 {
		reason = fmt.Sprintf("status=%d", status)
	}
	switch {
	case docID != "" && reason != "":
		return docID + ": " + reason
	case docID != "":
		return docID
	case reason != "":
		return reason
	default:
		return "unknown item error"
	}
}

// CheckByQueryResult rejects an HTTP 200 _update_by_query response whose body
// reports a timeout, version conflicts, or per-document failures. When both a
// timeout/conflict and failures[] are present, the failure summary is appended
// so callers keep the failed document ID, status, and reason.
//
// When a response reports version conflicts with zero updated/deleted documents
// and no timeout or failures, the returned error wraps types.ErrVersionConflict
// so callers know this write lost a version race without modifying the target.
func CheckByQueryResult(engineName string, result map[string]interface{}, indexName, operation string) error {
	return checkByQueryResult(engineName, result, indexName, operation, true)
}

// CheckDeleteByQueryResult validates an HTTP 200 _delete_by_query response for
// timeouts and per-document failures while preserving conflicts=proceed delete
// behavior for multi-document batches.
func CheckDeleteByQueryResult(engineName string, result map[string]interface{}, indexName, operation string) error {
	return checkByQueryResult(engineName, result, indexName, operation, false)
}

func checkByQueryResult(engineName string, result map[string]interface{}, indexName, operation string, failOnConflicts bool) error {
	prefix := operation
	if engineName != "" {
		prefix = engineName + " " + operation
	}
	failureSummary := formatByQueryFailureSummary(result, indexName)

	if timedOut, _ := result["timed_out"].(bool); timedOut {
		if failureSummary != "" {
			return fmt.Errorf("%s timed out on %s; %s", prefix, indexName, failureSummary)
		}
		return fmt.Errorf("%s timed out on %s", prefix, indexName)
	}
	if failOnConflicts {
		if conflicts := int64Field(result, "version_conflicts"); conflicts > 0 {
			if failureSummary != "" {
				return fmt.Errorf("%s reported %d version conflicts on %s; %s", prefix, conflicts, indexName, failureSummary)
			}
			if isExplicitZeroWrites(result) {
				return fmt.Errorf("%w: %s reported %d version conflicts on %s", types.ErrVersionConflict, prefix, conflicts, indexName)
			}
			return fmt.Errorf("%s reported %d version conflicts on %s", prefix, conflicts, indexName)
		}
	}
	if failureSummary != "" {
		return fmt.Errorf("%s %s", prefix, failureSummary)
	}
	return nil
}

func formatByQueryFailureSummary(result map[string]interface{}, indexName string) string {
	failures, ok := result["failures"].([]interface{})
	if !ok || len(failures) == 0 {
		return ""
	}
	if detail := formatByQueryFailure(failures[0]); detail != "" {
		return fmt.Sprintf("reported %d failures on %s (%s)", len(failures), indexName, detail)
	}
	return fmt.Sprintf("reported %d failures on %s", len(failures), indexName)
}

func exactInt64Field(m map[string]interface{}, key string) (int64, bool) {
	raw, exists := m[key]
	if !exists || raw == nil {
		return 0, false
	}
	switch v := raw.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
			return 0, false
		}
		return int64(v), true
	case int:
		return int64(v), true
	case int64:
		return v, true
	default:
		return 0, false
	}
}

func isExplicitZeroWrites(m map[string]interface{}) bool {
	updated, ok := exactInt64Field(m, "updated")
	if !ok || updated != 0 {
		return false
	}
	if raw, exists := m["deleted"]; exists && raw != nil {
		deleted, ok := exactInt64Field(m, "deleted")
		if !ok || deleted != 0 {
			return false
		}
	}
	return true
}

func int64Field(m map[string]interface{}, key string) int64 {
	switch v := m[key].(type) {
	case float64:
		return int64(v)
	case int:
		return int64(v)
	case int64:
		return v
	default:
		return 0
	}
}

func formatByQueryFailure(raw interface{}) string {
	item, ok := raw.(map[string]interface{})
	if !ok {
		return ""
	}
	var parts []string
	if id, ok := item["id"].(string); ok && id != "" {
		parts = append(parts, "id="+id)
	}
	if status := int64Field(item, "status"); status > 0 {
		parts = append(parts, fmt.Sprintf("status=%d", status))
	}
	switch cause := item["cause"].(type) {
	case map[string]interface{}:
		reason, _ := cause["reason"].(string)
		errType, _ := cause["type"].(string)
		switch {
		case reason != "":
			parts = append(parts, reason)
		case errType != "":
			parts = append(parts, errType)
		}
	case string:
		if cause != "" {
			parts = append(parts, cause)
		}
	}
	return strings.Join(parts, ", ")
}
