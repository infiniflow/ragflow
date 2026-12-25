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
	"strings"
)

// CheckByQueryResult rejects an HTTP 200 _update_by_query or _delete_by_query
// response whose body reports a timeout, version conflicts, or per-document
// failures. Without this check, callers treat an incomplete write as success
// while documents retain stale values or leftover rows.
func CheckByQueryResult(engineName string, result map[string]interface{}, indexName, operation string) error {
	if timedOut, _ := result["timed_out"].(bool); timedOut {
		return fmt.Errorf("%s %s timed out on %s", engineName, operation, indexName)
	}
	if conflicts := int64Field(result, "version_conflicts"); conflicts > 0 {
		return fmt.Errorf("%s %s reported %d version conflicts on %s", engineName, operation, conflicts, indexName)
	}
	if failures, ok := result["failures"].([]interface{}); ok && len(failures) > 0 {
		if detail := formatByQueryFailure(failures[0]); detail != "" {
			return fmt.Errorf("%s %s reported %d failures on %s (%s)", engineName, operation, len(failures), indexName, detail)
		}
		return fmt.Errorf("%s %s reported %d failures on %s", engineName, operation, len(failures), indexName)
	}
	return nil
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
