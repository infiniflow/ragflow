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
	// TimePrecision is one of the common.MetadataPrecision constants when every
	// dataset that knows the time field declares the same one.
	TimePrecision string `json:"time_precision,omitempty"`
	// ContractMet reports that every stored value of the field was checked and
	// meets the field's contract. For a field with an enum it means the enum is
	// the complete set of stored values.
	ContractMet bool `json:"contract_met"`
	// RangeFilterable reports that the values can be compared by order: the
	// contract is met, and the field is a number or a time with one precision.
	RangeFilterable bool `json:"range_filterable"`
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
	tallies := make(map[string]*metadataTypeTally)
	for _, record := range records {
		fields, err := ExtractMetaFields(record)
		if err != nil {
			continue
		}
		for key, value := range fields {
			if tallies[key] == nil {
				tallies[key] = &metadataTypeTally{}
			}
			tallies[key].add(value)
		}
	}

	out := make(map[string]MetadataFieldType, len(tallies))
	for key, tally := range tallies {
		if fieldType := tally.fieldType(); fieldType != "" {
			out[key] = MetadataFieldType{Type: fieldType}
		}
	}
	return out
}

// metadataTypeTally counts the types one field's stored values have.
type metadataTypeTally struct {
	scalars map[string]int
	list    bool
}

func (t *metadataTypeTally) add(value any) {
	switch fieldType := common.InferMetadataValueType(value); fieldType {
	case "":
	case common.MetadataTypeList:
		t.list = true
	default:
		if t.scalars == nil {
			t.scalars = map[string]int{}
		}
		t.scalars[fieldType]++
	}
}

// fieldType is the type the values give the field, blank when none has a type.
func (t *metadataTypeTally) fieldType() string {
	if t.list {
		return common.MetadataTypeList
	}
	if len(t.scalars) == 0 {
		return ""
	}
	return dominantMetadataType(t.scalars)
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

// declaredMetadataContracts returns the field contracts each of the given
// datasets declares in its parser config. Unknown datasets are left out, and so
// are fields without a usable declaration.
func (s *MetadataService) declaredMetadataContracts(ctx context.Context, kbIDs []string) (map[string]map[string]common.MetadataFieldContract, error) {
	declared := make(map[string]map[string]common.MetadataFieldContract, len(kbIDs))
	if s == nil || s.kbDAO == nil || dao.DB == nil || len(kbIDs) == 0 {
		return declared, nil
	}
	// One batched read for the whole request: this runs on retrieval hot paths,
	// where a per-dataset GetByID would be an N+1. The metadata scan groups the
	// same IDs by tenant through the same DAO, so the rows are already needed.
	kbs, err := s.kbDAO.GetByIDs(ctx, dao.DB, kbIDs)
	if err != nil {
		return nil, err
	}
	for _, kb := range kbs {
		if kb != nil {
			declared[kb.ID] = common.DeclaredMetadataContracts(kb.ParserConfig)
		}
	}
	return declared, nil
}

// GetMetadataFieldTypes returns the type of every metadata field the datasets
// declare or already recorded, without reading the stored values. A key neither
// source knows is left out, and the caller treats it as unknown. A list declared
// or recorded by either source wins, because that is what decides membership vs
// substring. The set spans all requested datasets.
func (s *MetadataService) GetMetadataFieldTypes(ctx context.Context, kbIDs []string) (map[string]MetadataFieldType, error) {
	if len(kbIDs) == 0 {
		return map[string]MetadataFieldType{}, nil
	}

	contracts, err := s.declaredMetadataContracts(ctx, kbIDs)
	if err != nil {
		return nil, err
	}
	// Walk the requested order, not the query's row order, so the same request
	// resolves the same way.
	declared := map[string]string{}
	for _, kbID := range kbIDs {
		for key, contract := range contracts[kbID] {
			mergeDeclaredMetadataType(declared, key, contract.Type)
		}
	}

	// Only declarations and existing rows are read: a declared field becomes a row
	// on its first write, so the registry already covers the fields the datasets
	// have, and the stored values do not have to be scanned. A key neither source
	// knows is left out, which the caller reads as "unknown" and offers every
	// operator for.
	result := map[string]MetadataFieldType{}
	var rows []entity.DatasetMetadataField
	var pending map[string]bool
	if s.metadataFieldDAO != nil {
		// Read before the rows: a check that ends between the two reads then still
		// counts as pending. In the other order its result could be missed while
		// its request is already gone.
		pending, err = s.metadataFieldDAO.PendingChecks(ctx, dao.DB, kbIDs)
		if err != nil {
			return nil, err
		}
		rows, err = s.metadataFieldDAO.ListByKBs(ctx, dao.DB, kbIDs, nil)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			entry := result[row.Key]
			if entry.Type == common.MetadataTypeList {
				continue
			}
			entry.Type = row.Type
			result[row.Key] = entry
		}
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
	markMetContracts(kbIDs, pending, contracts, rows, result)
	return result, nil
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
