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
