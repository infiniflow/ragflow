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

package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/entity"
)

// metaFilterField is what the filter generator is told about one metadata
// field. The same entry validates what the model answers, so the prompt and the
// check cannot disagree.
type metaFilterField struct {
	Type        string   `json:"type"`
	Description string   `json:"description,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	// Operators are the only operators a generated condition on the field may use.
	Operators []string `json:"operators"`
}

// metaFilterSchema maps a metadata key to what the generator may do with it.
type metaFilterSchema map[string]metaFilterField

// metaFilterEnumLimit caps how many enum values one field may offer. A longer
// list is not cut, because a cut list is no longer the complete domain the
// prompt says it is: the field is offered as free text instead.
const metaFilterEnumLimit = 100

// Operators per field shape. A time field offers only the presence operators:
// the metadata contract does not yet record the precision of a stored time
// ("2025", "2025-07" or "2025-07-01"), so a generated date bound cannot be
// compared with the stored values reliably.
var (
	metaFilterPresenceOperators = []string{"empty", "not empty"}
	metaFilterEnumOperators     = []string{"=", "≠", "in", "not in", "empty", "not empty"}
	metaFilterNumberOperators   = []string{"=", "≠", ">", "<", "≥", "≤", "in", "not in", "empty", "not empty"}
	metaFilterListOperators     = []string{"contains", "not contains", "=", "≠", "in", "not in", "empty", "not empty"}
	metaFilterStringOperators   = []string{"contains", "not contains", "start with", "end with", "=", "≠", "in", "not in", "empty", "not empty"}
)

func metaFilterOperators(fieldType string, closed bool) []string {
	switch {
	case fieldType == common.MetadataTypeTime:
		return metaFilterPresenceOperators
	case closed:
		return metaFilterEnumOperators
	case fieldType == common.MetadataTypeNumber:
		return metaFilterNumberOperators
	case fieldType == common.MetadataTypeList:
		return metaFilterListOperators
	default:
		return metaFilterStringOperators
	}
}

// metaFilterSchema resolves the filter schema of the datasets from what they
// declare and record, never from the stored values: one batched dataset read
// and one registry read.
func (s *MetadataService) metaFilterSchema(ctx context.Context, kbIDs []string) (metaFilterSchema, error) {
	found, declared, err := s.declaredMetadataFieldsByKB(ctx, kbIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to read the dataset metadata declarations: %w", err)
	}
	rows, err := s.recordedMetadataFields(ctx, kbIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to read the dataset metadata field types: %w", err)
	}
	return buildMetaFilterSchema(found, declared, rows), nil
}

// metaFilterEnum collects the enum of one key across datasets. An open enum
// accepts any value, so it collects nothing more.
type metaFilterEnum struct {
	values []string
	open   bool
}

func (e *metaFilterEnum) add(values []string) {
	added := false
	for _, value := range values {
		if e.open {
			return
		}
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		added = true
		if slices.Contains(e.values, value) {
			continue
		}
		if len(e.values) == metaFilterEnumLimit {
			e.open = true
			return
		}
		e.values = append(e.values, value)
	}
	if !added {
		e.open = true
	}
}

// buildMetaFilterSchema folds the declarations and registry rows of the found
// datasets into one entry per key.
//
//   - A key is offered when a found dataset declares it or records a type for it.
//   - The type is the one GetMetadataFieldTypes resolves; a key declared
//     without a type is a string field, the default every reader applies.
//   - A key that has different scalar types in the datasets is left out, unless a
//     list wins: no single type fits its values, and the first one would depend on
//     the order of the datasets or of the rows. The type a dataset declares counts,
//     or else the one it recorded.
//   - The first non-empty description wins, capped like every prompt field.
//   - The enum is trimmed and de-duplicated, and it is the union of the declared
//     ones only while every dataset that knows the key declares one: a dataset
//     that declares the key without an enum, or only records it, accepts any
//     value, so the union would wrongly present itself as complete. Only string
//     and list fields carry an enum.
func buildMetaFilterSchema(found []string, declared map[string][]common.MetadataFieldDef, rows []entity.DatasetMetadataField) metaFilterSchema {
	recorded := make(map[string][]entity.DatasetMetadataField, len(found))
	for _, row := range rows {
		recorded[row.KBID] = append(recorded[row.KBID], row)
	}
	// A row of a dataset that was not found must not set a type.
	foundRows := make([]entity.DatasetMetadataField, 0, len(rows))
	for _, kbID := range found {
		foundRows = append(foundRows, recorded[kbID]...)
	}
	types := mergeMetadataFieldTypes(foundRows, mergeDeclaredMetadataTypes(found, declared))

	enums := make(map[string]*metaFilterEnum)
	enumOf := func(key string) *metaFilterEnum {
		if enums[key] == nil {
			enums[key] = &metaFilterEnum{}
		}
		return enums[key]
	}
	descriptions := make(map[string]string)
	scalarTypes := make(map[string]string)
	conflicting := make(map[string]bool)
	addType := func(key, fieldType string) bool {
		if !common.IsMetadataValueType(fieldType) {
			return false
		}
		if fieldType != common.MetadataTypeList {
			if first := scalarTypes[key]; first == "" {
				scalarTypes[key] = fieldType
			} else if first != fieldType {
				conflicting[key] = true
			}
		}
		return true
	}
	for _, kbID := range found {
		declaredHere := make(map[string]bool)
		typedHere := make(map[string]bool)
		for _, field := range declared[kbID] {
			key := strings.TrimSpace(field.Key)
			if key == "" {
				continue
			}
			declaredHere[key] = true
			if description := strings.TrimSpace(field.Description); description != "" && descriptions[key] == "" {
				descriptions[key] = description
			}
			if addType(key, strings.ToLower(strings.TrimSpace(field.Type))) {
				typedHere[key] = true
			}
			enumOf(key).add(field.Enum)
		}
		for _, row := range recorded[kbID] {
			if !declaredHere[row.Key] {
				enumOf(row.Key).open = true
			}
			if !typedHere[row.Key] {
				addType(row.Key, row.Type)
			}
		}
	}

	schema := make(metaFilterSchema, len(enums))
	for key, enum := range enums {
		fieldType := types[key].Type
		if fieldType == "" {
			fieldType = common.MetadataTypeString
		}
		if conflicting[key] && fieldType != common.MetadataTypeList {
			continue
		}
		field := metaFilterField{Type: fieldType, Description: capMetaFilterDescription(descriptions[key])}
		closed := !enum.open && len(enum.values) > 0
		if closed && (fieldType == common.MetadataTypeString || fieldType == common.MetadataTypeList) {
			field.Enum = enum.values
		}
		field.Operators = metaFilterOperators(fieldType, len(field.Enum) > 0)
		schema[key] = field
	}
	return schema
}

// fieldTypes is the {key: type} view normalization and push-down take, so a
// generated condition is evaluated with the types the model was shown.
func (schema metaFilterSchema) fieldTypes() map[string]string {
	out := make(map[string]string, len(schema))
	for key, field := range schema {
		out[key] = field.Type
	}
	return out
}

// narrow keeps the selected keys of a semi_auto filter, in the shape the user
// chose. A constraint pins the key to one operator; a key the datasets do not
// know, or whose constraint its type cannot take, is dropped and reported.
func (schema metaFilterSchema) narrow(selected []string, constraints map[string]string) (metaFilterSchema, []string) {
	out := make(metaFilterSchema, len(selected))
	var dropped []string
	for _, key := range selected {
		field, ok := schema[key]
		if !ok {
			dropped = append(dropped, key)
			continue
		}
		if op := common.NormalizeOperator(strings.TrimSpace(constraints[key])); op != "" {
			if !slices.Contains(field.Operators, op) {
				dropped = append(dropped, key)
				continue
			}
			field.Operators = []string{op}
		}
		out[key] = field
	}
	return out, dropped
}

// validateGeneratedMetaFilter checks the generated conditions against the
// schema the model was shown, before anything is evaluated: the key must be
// offered, the operator must be one the field allows, an enum value must belong
// to the field's domain, and a number must be a number. Enum values are
// rewritten to their declared spelling. Any invalid condition rejects the whole
// filter, because dropping one condition can widen an "and" or narrow an "or".
// The errors are logged, so they never repeat what the model answered, which can
// be text from the question: only a key or an operator the schema offers is named.
func validateGeneratedMetaFilter(schema metaFilterSchema, filters *MetaFilterResult) ([]MetaFilterCondition, string, error) {
	logic := strings.ToLower(strings.TrimSpace(filters.Logic))
	switch logic {
	case "":
		logic = "and"
	case "and", "or":
	default:
		return nil, "", errors.New("the logic is not \"and\" or \"or\"")
	}

	out := make([]MetaFilterCondition, 0, len(filters.Conditions))
	for i, condition := range filters.Conditions {
		field, ok := schema[condition.Key]
		if !ok {
			return nil, "", fmt.Errorf("condition %d: the metadata key was not offered", i+1)
		}
		op := common.NormalizeOperator(strings.TrimSpace(condition.Op))
		if !slices.Contains(field.Operators, op) {
			return nil, "", fmt.Errorf("condition %d: the operator is not allowed on %s field %q", i+1, field.Type, condition.Key)
		}
		condition.Op = op

		switch {
		case op == "empty" || op == "not empty":
			condition.Value = nil
		case len(field.Enum) > 0:
			value, err := enumMetaFilterValue(field.Enum, op, condition.Value)
			if err != nil {
				return nil, "", fmt.Errorf("condition %d on %q: %w", i+1, condition.Key, err)
			}
			condition.Value = value
		case field.Type == common.MetadataTypeNumber:
			value, err := numberMetaFilterValue(op, condition.Value)
			if err != nil {
				return nil, "", fmt.Errorf("condition %d on %q: %w", i+1, condition.Key, err)
			}
			condition.Value = value
		}
		out = append(out, condition)
	}
	return out, logic, nil
}

// metaFilterValueMembers lists the members of a set value, or the single value
// of any other operator. Nothing is dropped: the caller checks every member.
func metaFilterValueMembers(op string, value interface{}) []interface{} {
	if op == "in" || op == "not in" {
		switch v := value.(type) {
		case []interface{}:
			return v
		case string:
			parts := metaFilterValues(v)
			members := make([]interface{}, len(parts))
			for i, part := range parts {
				members[i] = part
			}
			return members
		}
	}
	return []interface{}{value}
}

// metaFilterMemberText is the trimmed text of a scalar JSON value. A blank
// string, null, an array or an object has none.
func metaFilterMemberText(member interface{}) (string, bool) {
	switch v := member.(type) {
	case string:
		text := strings.TrimSpace(v)
		return text, text != ""
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(v), true
	}
	return "", false
}

// resolveMetaFilterValue checks every member of a generated value with resolve
// and returns the value rebuilt from the results. One invalid member rejects the
// value, because dropping it would change what the condition selects.
func resolveMetaFilterValue(op string, value interface{}, resolve func(member interface{}, text string) (interface{}, error)) (interface{}, error) {
	members := metaFilterValueMembers(op, value)
	if len(members) == 0 {
		return nil, fmt.Errorf("operator %q requires a value", op)
	}
	resolved := make([]interface{}, len(members))
	for i, member := range members {
		text, ok := metaFilterMemberText(member)
		if !ok {
			return nil, fmt.Errorf("operator %q requires non-empty scalar values", op)
		}
		out, err := resolve(member, text)
		if err != nil {
			return nil, err
		}
		resolved[i] = out
	}
	if op == "in" || op == "not in" {
		return resolved, nil
	}
	return resolved[0], nil
}

// enumMetaFilterValue maps the generated value onto the enum, matching case
// insensitively and answering with the declared spelling.
func enumMetaFilterValue(enum []string, op string, value interface{}) (interface{}, error) {
	return resolveMetaFilterValue(op, value, func(_ interface{}, text string) (interface{}, error) {
		index := slices.Index(enum, text)
		if index < 0 {
			index = slices.IndexFunc(enum, func(allowed string) bool { return strings.EqualFold(allowed, text) })
		}
		if index < 0 {
			return nil, fmt.Errorf("a value is not in the field's enum")
		}
		return enum[index], nil
	})
}

// numberMetaFilterValue accepts numbers and numeric strings, and keeps each one
// in the form the model gave it.
func numberMetaFilterValue(op string, value interface{}) (interface{}, error) {
	return resolveMetaFilterValue(op, value, func(member interface{}, text string) (interface{}, error) {
		number, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
			return nil, fmt.Errorf("a value is not a number")
		}
		if _, isString := member.(string); isString {
			return text, nil
		}
		return member, nil
	})
}
