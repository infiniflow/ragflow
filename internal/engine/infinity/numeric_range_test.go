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

package infinity

import (
	"strings"
	"testing"
)

func TestBuildFilterRendersNumericRange(t *testing.T) {
	expr := buildFilterFromConditionRaw(map[string]interface{}{
		"valid_at_flt": map[string]interface{}{"gte": float64(100), "lt": float64(200)},
	}, nil)
	if !strings.Contains(expr, "valid_at_flt >= ") || !strings.Contains(expr, "valid_at_flt < ") {
		t.Fatalf("range expression = %q", expr)
	}
}

func TestBuildFilterKeepsUnsupportedRangeOperatorOut(t *testing.T) {
	expr := buildFilterFromConditionRaw(map[string]interface{}{
		"valid_at_flt": map[string]interface{}{"approximately": float64(100)},
	}, nil)
	if strings.Contains(expr, "approximately") {
		t.Fatalf("unsupported operator leaked into the filter: %q", expr)
	}
}

func TestBuildFilterNestsOrAroundMissingCompanion(t *testing.T) {
	expr := buildFilterFromConditionRaw(map[string]interface{}{
		"and": []interface{}{
			map[string]interface{}{"or": []interface{}{
				map[string]interface{}{"valid_at_flt": map[string]interface{}{"lte": float64(100), "gt": 0}},
				map[string]interface{}{"valid_at_flt": map[string]interface{}{"lte": 0}},
			}},
		},
	}, nil)
	if !strings.Contains(expr, " OR ") || !strings.Contains(expr, "valid_at_flt <= 0") {
		t.Fatalf("missing-companion arm lost: %q", expr)
	}
}
