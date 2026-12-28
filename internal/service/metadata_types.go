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
	"sort"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

// MetadataFieldType is the value type of one metadata field, as the retrieval
// filter UI needs it: the operators it may offer depend on the type.
type MetadataFieldType struct {
	// Type is one of common.MetadataTypeString/Number/Time/List, merged from the
	// dataset's declarations and its recorded rows. A list from either source
	// wins, because that is what decides membership vs substring. Empty means the
	// field is unknown, and the caller may offer every operator.
	Type string `json:"type"`
}

// MetadataFieldTypesFromRecords infers each field's type from stored metadata
// records. A field with any list value is a list - a list can hold the scalar
// values a legacy row wrote, so the collection side wins. Scalar types keep the
// most common one, with an alphabetical tie-break for determinism.
//
// The answer becomes a recorded type when it is backfilled into the registry, so
// it is an inference (common.InferMetadataValueType), not an observation: a value
// that only looks like a timestamp counts as text, because a text field declared
// time would refuse every later value of the key that is not a timestamp. A field
// that really holds dates is declared as time, and the declaration - not the
// stored values - is what types it.
func MetadataFieldTypesFromRecords(records []map[string]interface{}) map[string]MetadataFieldType {
	counts := make(map[string]map[string]int)
	multi := make(map[string]bool)

	for _, record := range records {
		fields, err := ExtractMetaFields(record)
		if err != nil || len(fields) == 0 {
			continue
		}
		for key, value := range fields {
			if value == nil {
				continue
			}
			// Inferred, not observed: these answers are written into the registry
			// by the backfill, so a value that only looks like a timestamp must
			// not become a time contract the key's next value would fail.
			switch fieldType := common.InferMetadataValueType(value); fieldType {
			case "":
				continue
			case common.MetadataTypeList:
				multi[key] = true
			default:
				if counts[key] == nil {
					counts[key] = make(map[string]int)
				}
				counts[key][fieldType]++
			}
		}
	}

	out := make(map[string]MetadataFieldType, len(counts)+len(multi))
	for key, fieldCounts := range counts {
		fieldType := dominantMetadataType(fieldCounts)
		if multi[key] {
			fieldType = common.MetadataTypeList
		}
		out[key] = MetadataFieldType{Type: fieldType}
	}
	for key := range multi {
		if _, ok := out[key]; !ok {
			out[key] = MetadataFieldType{Type: common.MetadataTypeList}
		}
	}
	return out
}

// dominantMetadataType picks the most frequent type, alphabetically first on a
// tie so two requests over the same records answer the same thing.
func dominantMetadataType(counts map[string]int) string {
	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	sort.Strings(names)
	best := common.MetadataTypeString
	maxCount := 0
	for _, name := range names {
		if counts[name] > maxCount {
			maxCount = counts[name]
			best = name
		}
	}
	return best
}

// declaredMetadataFieldsByKB reads the fields each dataset declares in its
// parser config, in one batched read: this runs on retrieval hot paths, where a
// per-dataset GetByID would be an N+1. found lists the datasets that exist, in
// the requested order, so the same request resolves the same way; an unknown
// dataset is skipped.
func (s *MetadataService) declaredMetadataFieldsByKB(ctx context.Context, kbIDs []string) ([]string, map[string][]common.MetadataFieldDef, error) {
	declared := make(map[string][]common.MetadataFieldDef)
	if s == nil || s.kbDAO == nil || dao.DB == nil || len(kbIDs) == 0 {
		return nil, declared, nil
	}
	kbs, err := s.kbDAO.GetByIDs(ctx, dao.DB, kbIDs)
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[string]*entity.Knowledgebase, len(kbs))
	for _, kb := range kbs {
		if kb != nil {
			byID[kb.ID] = kb
		}
	}
	found := make([]string, 0, len(byID))
	for _, kbID := range kbIDs {
		kb, ok := byID[kbID]
		if !ok {
			continue
		}
		if _, seen := declared[kbID]; seen {
			continue
		}
		found = append(found, kbID)
		declared[kbID] = common.DeclaredMetadataFieldsFromParserConfig(kb.ParserConfig)
	}
	return found, declared, nil
}

// recordedMetadataFields reads the registry rows of the given datasets, the
// types their metadata fields were recorded with on the first write.
func (s *MetadataService) recordedMetadataFields(ctx context.Context, kbIDs []string) ([]entity.DatasetMetadataField, error) {
	if s == nil || s.metadataFieldDAO == nil || dao.DB == nil || len(kbIDs) == 0 {
		return nil, nil
	}
	return s.metadataFieldDAO.ListByKBs(ctx, dao.DB, kbIDs, nil)
}

// declaredMetadataTypes merges the metadata types the given datasets declare in
// their parser config, walking the requested order. Unknown datasets are
// skipped and fields without a usable declaration are omitted.
func (s *MetadataService) declaredMetadataTypes(ctx context.Context, kbIDs []string) (map[string]string, error) {
	found, declared, err := s.declaredMetadataFieldsByKB(ctx, kbIDs)
	if err != nil {
		return nil, err
	}
	return mergeDeclaredMetadataTypes(found, declared), nil
}

// mergeDeclaredMetadataTypes folds the declarations of the found datasets into
// one type per key, in the order the datasets were requested.
func mergeDeclaredMetadataTypes(found []string, declared map[string][]common.MetadataFieldDef) map[string]string {
	merged := make(map[string]string)
	for _, kbID := range found {
		for _, field := range declared[kbID] {
			fieldType := strings.ToLower(strings.TrimSpace(field.Type))
			if !common.IsMetadataValueType(fieldType) {
				continue
			}
			mergeDeclaredMetadataType(merged, field.Key, fieldType)
		}
	}
	return merged
}

// mergeMetadataFieldTypes combines the recorded rows with the merged
// declarations. A list declared or recorded by either source wins, because
// that is what decides membership vs substring.
func mergeMetadataFieldTypes(rows []entity.DatasetMetadataField, declared map[string]string) map[string]MetadataFieldType {
	result := map[string]MetadataFieldType{}
	for _, row := range rows {
		entry := result[row.Key]
		if entry.Type == common.MetadataTypeList {
			continue
		}
		entry.Type = row.Type
		result[row.Key] = entry
	}
	for key, fieldType := range declared {
		// A declared scalar loses to a list an older row still holds, because
		// that is what decides membership vs substring.
		entry := result[key]
		if entry.Type != common.MetadataTypeList {
			entry.Type = fieldType
		}
		result[key] = entry
	}
	return result
}

// GetMetadataFieldTypes returns the type of every metadata field the datasets
// declare or already recorded, without reading the stored values. A key neither
// source knows is left out, and the caller treats it as unknown. A list declared
// or recorded by either source wins, because that is what decides membership vs
// substring. The set spans all requested datasets.
//
// Only declarations and existing rows are read: a declared field becomes a row
// on its first write, so the registry already covers the fields the datasets
// have, and the stored values do not have to be scanned.
func (s *MetadataService) GetMetadataFieldTypes(ctx context.Context, kbIDs []string) (map[string]MetadataFieldType, error) {
	if len(kbIDs) == 0 {
		return map[string]MetadataFieldType{}, nil
	}
	declared, err := s.declaredMetadataTypes(ctx, kbIDs)
	if err != nil {
		return nil, err
	}
	rows, err := s.recordedMetadataFields(ctx, kbIDs)
	if err != nil {
		return nil, err
	}
	return mergeMetadataFieldTypes(rows, declared), nil
}

// GetMetadataFieldTypeNames is the filter-facing view of GetMetadataFieldTypes.
// Agents and services that only need operator selection use this shape so they
// do not have to depend on the HTTP response type.
func (s *MetadataService) GetMetadataFieldTypeNames(ctx context.Context, kbIDs []string) (map[string]string, error) {
	fields, err := s.GetMetadataFieldTypes(ctx, kbIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(fields))
	for key, field := range fields {
		if field.Type != "" {
			out[key] = field.Type
		}
	}
	return out, nil
}

// pushdownUnknownUnsafeOps are negative operators that require a known field
// type. An unregistered key may still be multi-valued in historical data, so
// there is no proof that push-down and the in-memory filter agree.
var pushdownUnknownUnsafeOps = map[string]bool{
	"≠":            true,
	"not in":       true,
	"not contains": true,
}

// pushdownListUnsafeOps are negative operators whose in-memory meaning differs
// on a list. NormalizeMetaConditions has already rewritten list equality to
// not in, so this normally only guards defensively. "not in" and
// "not contains" are set-level complements in both memory and the engines and
// are therefore safe for a known list.
var pushdownListUnsafeOps = map[string]bool{
	"≠": true,
}

// metaFiltersNeedFieldTypes reports whether any condition's push-down safety
// depends on the declared field type, i.e. whether the type table has to be read
// at all. Positive operators never need it, so the common filter costs no extra
// query.
func metaFiltersNeedFieldTypes(filters []map[string]interface{}) bool {
	for _, filter := range filters {
		op, _ := filter["op"].(string)
		if pushdownUnknownUnsafeOps[common.NormalizeOperator(op)] {
			return true
		}
	}
	return false
}

// canPushDownMetaFiltersWithTypes is the type-checked half of
// canPushDownMetaFilters: negative operators need a known type, and only the
// per-value "≠" additionally requires a non-list field. fieldTypes may be nil
// when no condition needed it (metaFiltersNeedFieldTypes said false).
func canPushDownMetaFiltersWithTypes(filters []map[string]interface{}, fieldTypes map[string]string) bool {
	for _, filter := range filters {
		op, _ := filter["op"].(string)
		op = common.NormalizeOperator(op)
		if !pushdownUnknownUnsafeOps[op] {
			continue
		}
		key, _ := filter["key"].(string)
		fieldType, known := fieldTypes[key]
		if !known || (fieldType == common.MetadataTypeList && pushdownListUnsafeOps[op]) {
			return false
		}
	}
	return true
}

// metaFilterMatchesRowlessDocs reports whether a document the metadata index
// holds no row for satisfies the filter, which is what tells the push-down how
// many documents it still owes the caller.
//
// Such a document has no value for any key, so every operator but `empty` is
// false for it: an AND is satisfied only when every condition is `empty`, an OR
// as soon as one is. That answer is the same for every row-less document, which
// is why the whole set can be added as one.
func metaFilterMatchesRowlessDocs(filters []map[string]any, logic string) bool {
	if len(filters) == 0 {
		return false
	}
	or := logic == "or"
	matched := false
	for _, filter := range filters {
		op, _ := filter["op"].(string)
		if common.NormalizeOperator(op) != "empty" {
			if or {
				continue
			}
			return false
		}
		matched = true
	}
	return matched
}

// mergeDeclaredMetadataType folds one dataset's declaration into the merged
// map. A declared list absorbs a scalar declaration (the list can hold those
// values); two scalar declarations keep the first one, so the answer stays
// stable across request ordering.
func mergeDeclaredMetadataType(merged map[string]string, key, fieldType string) {
	existing, ok := merged[key]
	if !ok {
		merged[key] = fieldType
		return
	}
	if existing == common.MetadataTypeList || fieldType == common.MetadataTypeList {
		merged[key] = common.MetadataTypeList
	}
}
