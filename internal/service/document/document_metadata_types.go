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

package document

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service"

	"go.uber.org/zap"
)

// resolveMetadataFieldContracts returns the contract of the requested fields,
// in the order the sources are trusted:
//
//  1. the dataset's metadata config, the extraction contract;
//  2. the dataset_metadata_field rows, the contract a hand-added key got;
//  3. the stored values, for keys that predate the registry - those results are
//     written into the registry so the next write reads a row.
//
// A key none of them knows is absent, so the first write decides its type. Only
// the requested keys are resolved, so a dataset whose fields are all declared
// reads neither the registry nor the metadata index.
//
// The tenant comes back with the types: the knowledgebase row is read to get the
// declarations, and a caller that registers a type would otherwise read the same
// row again just for the tenant.
func (s *DocumentService) resolveMetadataFieldContracts(ctx context.Context, datasetID string, keys []string) (map[string]common.MetadataFieldContract, string, error) {
	scope := s.metadataFieldScope(ctx, datasetID)
	contracts := make(map[string]common.MetadataFieldContract, len(keys))
	pending := make([]string, 0, len(keys))
	for _, key := range keys {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if contract, ok := scope.declared[key]; ok {
			contracts[key] = contract
			continue
		}
		pending = append(pending, key)
	}
	if len(pending) == 0 {
		return contracts, scope.tenantID, nil
	}

	registered, err := s.registeredMetadataFields(ctx, datasetID, pending)
	if err != nil {
		return nil, "", fmt.Errorf("failed to read the dataset metadata field types: %w", err)
	}
	unregistered := make([]string, 0, len(pending))
	for _, key := range pending {
		if contract, ok := service.EffectiveMetadataContract(nil, registered[key], key); ok {
			contracts[key] = contract
			continue
		}
		unregistered = append(unregistered, key)
	}
	if len(unregistered) == 0 || s.metadataSvc == nil || !s.metadataSvc.Available() {
		return contracts, scope.tenantID, nil
	}

	searchResult, err := s.metadataSvc.SearchMetadataByKBs(ctx, []string{datasetID}, metadataFieldPresenceLimit)
	if err != nil {
		return nil, "", fmt.Errorf("failed to read the dataset metadata types: %w", err)
	}
	// A read that hit the limit is a slice of the dataset, not the whole of it.
	// The types it answers with are the majority of the sample, which is not the
	// dataset's contract when the cut removed the rarer shape - recording that as
	// one refuses every later write of the other shape, permanently. The presence
	// check refuses to drop a row on the same evidence, so this refuses to create
	// one: an unregistered key keeps being typed by the write that carries it,
	// which stays recoverable.
	if len(searchResult.MetadataRecords) >= metadataFieldPresenceLimit {
		common.Warn("metadata field types: dataset larger than one read, not backfilling",
			zap.String("datasetID", datasetID), zap.Int("limit", metadataFieldPresenceLimit))
		return contracts, scope.tenantID, nil
	}
	stored := service.MetadataFieldTypesFromRecords(searchResult.MetadataRecords)
	backfill := make(map[string]common.MetadataFieldContract, len(unregistered))
	for _, key := range unregistered {
		fieldType, ok := stored[key]
		if !ok || fieldType.Type == "" {
			continue
		}
		contracts[key] = common.MetadataFieldContract{Type: fieldType.Type}
		backfill[key] = contracts[key]
	}
	if len(backfill) > 0 {
		// Keys written before the registry existed become rows on their first
		// write. A storage failure here does not change this write's validation -
		// the type was just observed - so it is reported and retried next time.
		// A lost first-write race is different: the row that won is the dataset's
		// contract, so this write observed a type it is not allowed to use.
		if err := s.registerMetadataFields(ctx, datasetID, scope.tenantID, backfill); err != nil {
			if errors.Is(err, ErrMetadataFieldTypeConflict) {
				return nil, "", err
			}
			common.Warn("metadata field types: backfill failed",
				zap.String("datasetID", datasetID), zap.Error(err))
		}
	}
	return contracts, scope.tenantID, nil
}

// metadataFieldScope is what one dataset contributes to a metadata write: its
// declared fields and the tenant that owns its registry rows.
type metadataFieldScope struct {
	tenantID string
	declared map[string]common.MetadataFieldContract
}

func (s *DocumentService) metadataFieldScope(ctx context.Context, kbID string) metadataFieldScope {
	scope := metadataFieldScope{declared: map[string]common.MetadataFieldContract{}}
	if s.kbDAO == nil || dao.DB == nil || strings.TrimSpace(kbID) == "" {
		return scope
	}
	kb, err := s.kbDAO.GetByID(ctx, dao.DB, kbID)
	if err != nil || kb == nil {
		return scope
	}
	scope.tenantID = kb.TenantID
	scope.declared = common.DeclaredMetadataContracts(kb.ParserConfig)
	return scope
}

// registeredMetadataFieldTypes reads the recorded types of the given keys. An
// unwired DAO or database answers nothing, which is the pre-registry behaviour.
func (s *DocumentService) registeredMetadataFieldTypes(ctx context.Context, kbID string, keys []string) (map[string]string, error) {
	if s.metadataFieldDAO == nil {
		return map[string]string{}, nil
	}
	return s.metadataFieldDAO.GetTypesByKB(ctx, dao.DB, kbID, keys)
}

// registeredMetadataFields reads the recorded rows of the given keys.
func (s *DocumentService) registeredMetadataFields(ctx context.Context, kbID string, keys []string) (map[string]*entity.DatasetMetadataField, error) {
	fields := map[string]*entity.DatasetMetadataField{}
	if s.metadataFieldDAO == nil || strings.TrimSpace(kbID) == "" {
		return fields, nil
	}
	rows, err := s.metadataFieldDAO.ListByKBs(ctx, dao.DB, []string{kbID}, keys)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		fields[rows[i].Key] = &rows[i]
	}
	return fields, nil
}

// registerMetadataFields records the contracts of keys that have none yet and
// verifies the write still matches the surviving type. A row is never rewritten:
// changing a field's type is the dataset settings' job, so a concurrent first
// writer that lost the race is refused instead of writing another shape.
func (s *DocumentService) registerMetadataFields(ctx context.Context, kbID, tenantID string, contracts map[string]common.MetadataFieldContract) error {
	if s.metadataFieldDAO == nil || dao.DB == nil || len(contracts) == 0 {
		return nil
	}
	// A row needs both: the registry is read back by dataset and its primary key
	// is (kb_id, metadata_key), so an unknown dataset or tenant would only record
	// a contract no dataset owns.
	if strings.TrimSpace(kbID) == "" || strings.TrimSpace(tenantID) == "" {
		return fmt.Errorf("cannot record metadata field types: the dataset or its tenant is unknown")
	}
	rows := make([]*entity.DatasetMetadataField, 0, len(contracts))
	for key, contract := range contracts {
		key = strings.TrimSpace(key)
		if key == "" || !common.IsMetadataValueType(contract.Type) {
			continue
		}
		rows = append(rows, &entity.DatasetMetadataField{
			TenantID:      tenantID,
			KBID:          kbID,
			Key:           key,
			Type:          contract.Type,
			TimePrecision: contract.TimePrecision,
		})
	}
	if len(rows) == 0 {
		return nil
	}
	added, err := s.metadataFieldDAO.InsertIfAbsent(ctx, dao.DB, rows)
	if err != nil {
		return err
	}
	if added > 0 {
		// A new row says nothing about values an earlier write left unrecorded, so
		// the stored values decide whether the field meets its contract. Until then
		// it does not count as met, so a lost request costs a filter, not a value.
		if err := s.metadataFieldDAO.RequestCheck(ctx, dao.DB, kbID); err != nil {
			common.Warn("metadata contract: queue a check failed",
				zap.String("datasetID", kbID), zap.Error(err))
		}
	}

	// The insert is silent when another writer declared the key first - the
	// unique index keeps the first row and OnConflict ignores the rest - so read
	// the surviving types back and refuse a write whose type did not win.
	keys := make([]string, 0, len(rows))
	for _, row := range rows {
		keys = append(keys, row.Key)
	}
	stored, err := s.metadataFieldDAO.GetTypesByKB(ctx, dao.DB, kbID, keys)
	if err != nil {
		return fmt.Errorf("failed to read back the dataset metadata field types: %w", err)
	}
	for _, row := range rows {
		if stored[row.Key] != row.Type {
			return fmt.Errorf("%w: metadata field %q is %s in this dataset; %s cannot be written to it",
				ErrMetadataFieldTypeConflict, row.Key, stored[row.Key], row.Type)
		}
	}
	return nil
}

// RecordMetadataFieldTypes records the metadata keys a document write leaves in
// the dataset, whether they came from the extraction pipeline, the document edit
// API or a hand-typed key. A declared key keeps its declared type; an undeclared
// one is typed by the value.
//
// Call it with the keys the write actually produced: a declared field no document
// holds yet must not become a row, so the registry describes the fields the
// dataset really has, not the ones it declared.
func (s *DocumentService) RecordMetadataFieldTypes(ctx context.Context, kbID, tenantID string, meta map[string]any) error {
	if s.metadataFieldDAO == nil || len(meta) == 0 {
		return nil
	}
	declared := s.metadataFieldScope(ctx, kbID).declared
	contracts := make(map[string]common.MetadataFieldContract, len(meta))
	for key, value := range meta {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if contract, ok := declared[key]; ok {
			contracts[key] = contract
			continue
		}
		// Inferred, not observed: a value that only looks like a timestamp must
		// not record a time contract the next value of the key would fail.
		if fieldType := common.InferMetadataValueType(value); fieldType != "" {
			contracts[key] = common.MetadataFieldContract{Type: fieldType}
		}
	}
	// A run holds its values to the declaration it started with, which the user
	// can change while it runs. The values are compared again with the contract
	// of now, so a value from the old one cannot leave the field marked as met.
	defer s.reviewWrittenMetadata(ctx, kbID, []map[string]any{meta}, nil)
	return s.registerMetadataFields(ctx, kbID, tenantID, contracts)
}

// reviewWrittenMetadata keeps the check results true after a write landed. A
// field that now holds a value outside its contract stops counting as met.
//
// written holds the complete metadata each document was written with. A write
// replaces all values of the document, so an unedited one can bring back what
// another write just repaired.
//
// edited names the fields a person changed. Such an edit can be the one that
// repairs a field, so a field that does not count as met is checked again. An
// ingestion run passes none: it would ask for a scan of the dataset per document.
//
// A field that does not count as met has no result to withdraw. So an old invalid
// value costs a scan only while a check runs that may have read the field before.
//
// The values are already stored, so a failure here is reported and not returned.
func (s *DocumentService) reviewWrittenMetadata(ctx context.Context, kbID string, written []map[string]any, edited []string) {
	if s.metadataFieldDAO == nil || dao.DB == nil || strings.TrimSpace(kbID) == "" {
		return
	}
	names := map[string]struct{}{}
	for _, meta := range written {
		for key := range meta {
			names[strings.TrimSpace(key)] = struct{}{}
		}
	}
	for _, key := range edited {
		names[strings.TrimSpace(key)] = struct{}{}
	}
	if len(names) == 0 {
		return
	}
	keys := slices.Collect(maps.Keys(names))
	// Read before the rows: a check that ends in between then still counts as
	// pending.
	pending, err := s.metadataFieldDAO.PendingChecks(ctx, dao.DB, []string{kbID})
	if err != nil {
		common.Warn("metadata contract: read the queued checks failed",
			zap.String("datasetID", kbID), zap.Error(err))
		return
	}
	registered, err := s.registeredMetadataFields(ctx, kbID, keys)
	if err != nil {
		common.Warn("metadata contract: read the recorded fields failed",
			zap.String("datasetID", kbID), zap.Error(err))
		return
	}
	declared := s.metadataFieldScope(ctx, kbID).declared
	violated := map[string]struct{}{}
	for _, meta := range written {
		for key, value := range meta {
			key = strings.TrimSpace(key)
			contract, ok := service.EffectiveMetadataContract(declared, registered[key], key)
			if !ok || common.IsBlankMetadataValue(value) || contract.Holds(value) {
				continue
			}
			if row := registered[key]; pending[kbID] || (row != nil && row.VerifiedContract != "") {
				violated[key] = struct{}{}
			}
		}
	}
	if len(violated) > 0 {
		err = s.metadataFieldDAO.ClearVerified(ctx, dao.DB, kbID, slices.Collect(maps.Keys(violated)))
	} else if slices.ContainsFunc(edited, func(key string) bool {
		key = strings.TrimSpace(key)
		row := registered[key]
		contract, ok := service.EffectiveMetadataContract(declared, row, key)
		return ok && row != nil && row.VerifiedContract != contract.Fingerprint()
	}) {
		err = s.metadataFieldDAO.RequestCheck(ctx, dao.DB, kbID)
	}
	if err != nil {
		common.Warn("metadata contract: queue a check failed",
			zap.String("datasetID", kbID), zap.Error(err))
	}
}

// ErrMetadataFieldTypeConflict reports a write whose type lost the registry's
// first-write race: the row another writer created is the contract, so this
// write must not land with a different shape.
var ErrMetadataFieldTypeConflict = errors.New("metadata field type conflict")

// ErrMetadataValueType reports a value that cannot be represented as the type
// the dataset records for its field. It is the request's data, not a fault of
// the service, so callers answer it as a data error.
var ErrMetadataValueType = errors.New("metadata value type mismatch")

// clearedMetadataKeys returns the keys a whole-document save removed: what the
// document held before and the submitted map no longer carries. Blanks are
// dropped before the write, so a field the user emptied lands here too. The
// order is sorted so the drop and its log line are stable.
func clearedMetadataKeys(before, after map[string]any) []string {
	cleared := make([]string, 0, len(before))
	for key := range before {
		if _, ok := after[key]; !ok {
			cleared = append(cleared, key)
		}
	}
	sort.Strings(cleared)
	return cleared
}

// ConformProducedMetadata holds metadata that no person typed - from a connector
// or an extraction run - to the dataset's field contracts. A value the contract
// cannot represent is dropped rather than failing the document: the source cannot
// be asked to change it, and one unsupported field must not block the rest. Blank
// values are dropped too - absence is how the store represents "no value".
func (s *DocumentService) ConformProducedMetadata(ctx context.Context, datasetID string, meta map[string]any) map[string]any {
	if len(meta) == 0 {
		return nil
	}
	values := make(map[string]any, len(meta))
	keys := make([]string, 0, len(meta))
	for key, value := range meta {
		if strings.TrimSpace(key) == "" || common.IsBlankMetadataValue(value) {
			continue
		}
		// A null item is no value, so it must not cost the valid items.
		if list, ok := value.([]any); ok && slices.Contains(list, nil) {
			value = slices.DeleteFunc(slices.Clone(list), func(item any) bool { return item == nil })
		}
		// The source cannot be asked to change its shape, so an object is dropped
		// like any other value the contract cannot represent: keeping it would
		// store a value with no type and no way to write it again.
		if !common.IsMetadataValueShape(value) {
			common.Warn("produced metadata: dropping a value that is not a value or a list of values",
				zap.String("datasetID", datasetID), zap.String("field", key))
			continue
		}
		values[key] = value
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil
	}
	// Only the declarations and the registry are read: a connector write must not
	// depend on the metadata index, and a key neither source knows keeps the
	// shape the source sent (that write types it).
	declared := s.metadataFieldScope(ctx, datasetID).declared
	registered, err := s.registeredMetadataFields(ctx, datasetID, keys)
	if err != nil {
		common.Warn("produced metadata: read the recorded fields failed",
			zap.String("datasetID", datasetID), zap.Error(err))
	}
	out := make(map[string]any, len(keys))
	for _, key := range keys {
		value := values[key]
		contract, ok := service.EffectiveMetadataContract(declared, registered[key], key)
		if !ok {
			out[key] = value
			continue
		}
		coerced, err := contract.Collapse(value)
		if err != nil {
			common.Warn("produced metadata: dropping a value outside the field's contract",
				zap.String("datasetID", datasetID), zap.String("key", key),
				zap.String("type", contract.Type), zap.Error(err))
			continue
		}
		out[key] = coerced
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// metadataFieldPresenceLimit bounds the dataset-wide reads this file makes: the
// one that decides whether a cleared field is still held by another document and
// the one that infers the types of keys written before the registry existed.
// Hitting the limit makes both answers inconclusive, never negative: the check
// keeps a row it cannot prove stale, and the backfill records no row it cannot
// prove is the dataset's contract.
const metadataFieldPresenceLimit = 10000

// metadataDeleteKeys returns the keys a delete batch names, deduplicated and
// trimmed, in the order they first appear.
func metadataDeleteKeys(deletes []MetadataDelete) []string {
	keys := make([]string, 0, len(deletes))
	seen := make(map[string]struct{}, len(deletes))
	for _, del := range deletes {
		key := strings.TrimSpace(del.Key)
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	return keys
}

// dropClearedMetadataFieldTypes forgets the recorded type of every field a write
// cleared from the whole dataset. Only keys no document still holds are dropped:
// keeping a stale contract is recoverable, dropping a live one is not.
func (s *DocumentService) dropClearedMetadataFieldTypes(ctx context.Context, datasetID string, keys []string) {
	if s.metadataFieldDAO == nil || s.metadataSvc == nil || !s.metadataSvc.Available() || len(keys) == 0 {
		return
	}
	held, conclusive, err := s.metadataFieldPresence(ctx, datasetID, keys)
	if err != nil {
		common.Warn("metadata field types: presence check failed",
			zap.String("datasetID", datasetID), zap.Error(err))
		return
	}
	if !conclusive {
		// The scan could not see every document, so "absent" is not proven. The
		// row stays: keeping a stale contract is recoverable, dropping a live one
		// is not.
		return
	}
	absent := make([]string, 0, len(keys))
	for _, key := range keys {
		if !held[key] {
			absent = append(absent, key)
		}
	}
	if len(absent) == 0 {
		return
	}
	if err := s.metadataFieldDAO.DeleteByKeys(ctx, dao.DB, datasetID, absent); err != nil {
		common.Warn("metadata field types: drop cleared fields failed",
			zap.String("datasetID", datasetID), zap.Strings("keys", absent), zap.Error(err))
	}
}

// metadataFieldPresence reports which of the given keys some document of the
// dataset still holds, and whether the scan could see every one of them.
func (s *DocumentService) metadataFieldPresence(ctx context.Context, datasetID string, keys []string) (map[string]bool, bool, error) {
	result, err := s.metadataSvc.SearchMetadataByKBs(ctx, []string{datasetID}, metadataFieldPresenceLimit)
	if err != nil {
		return nil, false, err
	}
	conclusive := len(result.MetadataRecords) < metadataFieldPresenceLimit
	return metadataKeysHeldInRecords(result.MetadataRecords, keys), conclusive, nil
}

// metadataKeysHeldInRecords reports which wanted keys appear with a non-blank
// value; "" or [] means the document does not have the field.
func metadataKeysHeldInRecords(records []map[string]interface{}, keys []string) map[string]bool {
	held := make(map[string]bool, len(keys))
	for _, key := range keys {
		held[key] = false
	}
	for _, record := range records {
		fields, err := service.ExtractMetaFields(record)
		if err != nil {
			continue
		}
		for key := range held {
			if held[key] {
				continue
			}
			if value, ok := fields[key]; ok && !common.IsBlankMetadataValue(value) {
				held[key] = true
			}
		}
	}
	return held
}

// metadataUpdateContracts reports the contract each update writes, so every field
// the write touches is recorded. A known field keeps its type; an unknown one is
// typed by the request (or by its value), which is what makes the first write the
// declaration.
func metadataUpdateContracts(updates []MetadataUpdate, known map[string]common.MetadataFieldContract) map[string]common.MetadataFieldContract {
	contracts := make(map[string]common.MetadataFieldContract, len(updates))
	for _, update := range updates {
		key := strings.TrimSpace(update.Key)
		if key == "" {
			continue
		}
		if contract, ok := known[key]; ok {
			contracts[key] = contract
			continue
		}
		fieldType := strings.ToLower(strings.TrimSpace(update.ValueType))
		if !common.IsMetadataValueType(fieldType) {
			// A caller that names no type is declaring the shape it sends: a
			// text that looks like a date stays text, so the field it creates
			// keeps accepting text. Only a declared type makes a field time.
			fieldType = common.InferMetadataValueType(update.Value)
		}
		if fieldType == "" {
			continue
		}
		contracts[key] = common.MetadataFieldContract{Type: fieldType}
	}
	return contracts
}

// metadataWriteContracts merges the contracts the dataset already knows with the ones
// this write declares, so an unknown key is validated against the type it is
// about to become. The declaration and the value are one act: a write that says
// "number" and sends "many" must be refused rather than register a number field
// holding text, which every later reader would treat as a number.
func metadataWriteContracts(known, declared map[string]common.MetadataFieldContract) map[string]common.MetadataFieldContract {
	if len(declared) == 0 {
		return known
	}
	merged := make(map[string]common.MetadataFieldContract, len(known)+len(declared))
	for key, contract := range known {
		merged[key] = contract
	}
	for key, contract := range declared {
		if _, ok := merged[key]; !ok {
			merged[key] = contract
		}
	}
	return merged
}

// splitBlankMetadataUpdates separates updates that clear a field from the ones
// that write a value. A blank is the absence of a value, not a value of some
// type, and the store represents absence as a missing key - so clearing is a
// deletion. A blank naming a match clears just that value.
func splitBlankMetadataUpdates(updates []MetadataUpdate) (kept []MetadataUpdate, deletes []MetadataDelete) {
	for _, update := range updates {
		if strings.TrimSpace(update.Key) == "" || !common.IsBlankMetadataValue(update.Value) {
			kept = append(kept, update)
			continue
		}
		del := MetadataDelete{Key: update.Key}
		if update.Match != nil && strings.TrimSpace(fmt.Sprintf("%v", update.Match)) != "" {
			del.Value = update.Match
		}
		deletes = append(deletes, del)
	}
	return kept, deletes
}

// validateMetadataUpdates enforces the dataset's one-type-per-field rule on a
// manual edit: a requested type other than the field's is an error, not a
// conversion (changing the type is the dataset settings' job), and the value is
// normalized to the field's contract. An unknown key keeps the type the request
// asks for, which is what makes the first write the declaration. Blanks never
// reach here: they became deletions first.
func validateMetadataUpdates(updates []MetadataUpdate, contracts map[string]common.MetadataFieldContract) ([]MetadataUpdate, error) {
	if len(updates) == 0 || len(contracts) == 0 {
		return updates, nil
	}
	validated := make([]MetadataUpdate, len(updates))
	copy(validated, updates)
	for i := range validated {
		key := strings.TrimSpace(validated[i].Key)
		contract, ok := contracts[key]
		if !ok {
			continue
		}
		fieldType := contract.Type
		// A caller that names a type is declaring what it wants written, so a
		// mismatch is the type change this path refuses. A caller that names
		// none is only sending a shape, and only the collection/scalar split is
		// held to it: "2024" is a number field's value written the way a text
		// input writes it, while a scalar sent to a list field (or a list sent to
		// a scalar one) is a shape change and stays refused.
		requested := strings.ToLower(strings.TrimSpace(validated[i].ValueType))
		if requested == "" {
			requested = common.MetadataValueType(validated[i].Value)
			if (requested == common.MetadataTypeList) != (fieldType == common.MetadataTypeList) {
				return nil, metadataTypeMismatchError(key, fieldType, requested)
			}
		} else if requested != fieldType {
			return nil, metadataTypeMismatchError(key, fieldType, requested)
		}
		value, err := contract.Coerce(validated[i].Value)
		if err != nil {
			return nil, metadataContractError(key, contract, validated[i].Value, err)
		}
		validated[i].Value = value
		validated[i].ValueType = fieldType
	}
	return validated, nil
}

// coerceDocumentMetadataValues normalizes a whole-document metadata map (the
// document update API replaces it as a unit) to the dataset's field contracts;
// values that cannot be represented fail the update. Blank keys are dropped
// rather than written, since clearing means absence.
//
// stored is what the document holds now. A client that edits one field sends the
// others back as it read them, so a value that did not change is not a new write:
// it is kept even when it is older than the contract. The field stays marked as
// not meeting it.
func (s *DocumentService) coerceDocumentMetadataValues(ctx context.Context, datasetID string, meta, stored map[string]any) error {
	if len(meta) == 0 {
		return nil
	}
	for key, value := range meta {
		if common.IsBlankMetadataValue(value) {
			delete(meta, key)
		}
	}
	if len(meta) == 0 {
		return nil
	}
	keys := make([]string, 0, len(meta))
	for key := range meta {
		keys = append(keys, key)
	}
	contracts, tenantID, err := s.resolveMetadataFieldContracts(ctx, datasetID, keys)
	if err != nil {
		return err
	}
	// Every key this update writes is recorded, declared or not: a known field
	// keeps its type, an unknown one is typed by the value it brings. The value is
	// normalized to that inferred type too, so a boolean lands as the string the
	// incremental path stores and not as the shape this request happened to send.
	written := make(map[string]common.MetadataFieldContract, len(meta))
	for key, value := range meta {
		contract, ok := contracts[strings.TrimSpace(key)]
		if !ok {
			inferred := common.InferMetadataValueType(value)
			if inferred == "" {
				continue
			}
			written[key] = common.MetadataFieldContract{Type: inferred}
			if coerced, ok := common.CoerceMetadataValue(value, inferred); ok {
				meta[key] = coerced
			}
			continue
		}
		written[key] = contract
		coerced, err := contract.Coerce(value)
		if err != nil {
			if held, ok := stored[key]; ok && sameMetadataJSON(held, value) {
				continue
			}
			return metadataContractError(key, contract, value, err)
		}
		meta[key] = coerced
	}
	if len(written) > 0 {
		if err := s.registerMetadataFields(ctx, datasetID, tenantID, written); err != nil {
			return fmt.Errorf("failed to record the dataset metadata field types: %w", err)
		}
	}
	return nil
}

// isMetadataDataError reports whether a metadata write failed because of what the
// request asked for - a value the field's type cannot hold, or a type that lost
// the registry's first-write race - rather than because the registry could not
// be read or written.
func isMetadataDataError(err error) bool {
	return errors.Is(err, ErrMetadataValueType) || errors.Is(err, ErrMetadataFieldTypeConflict)
}

// metadataValueShapeError explains a write whose value is not a shape a field can
// hold at all - an object, or a list of lists. It is the same class of answer as
// a type mismatch: the request carries data the field cannot take.
func metadataValueShapeError(key string) error {
	return fmt.Errorf(
		"%w: metadata field %q must be a value or a list of values; an object has no metadata type",
		ErrMetadataValueType, key)
}

// metadataTypeMismatchError explains a write that asks for a type its field does
// not have. It states the contract and nothing else: the field, the type it has,
// and what was refused.
func metadataTypeMismatchError(key, fieldType, requested string) error {
	return fmt.Errorf(
		"metadata field %q is %s in this dataset, a %s value cannot be written to it.",
		key, fieldType, requested)
}

// metadataContractError explains a value the field's contract refuses. All of
// them are the request's data (see ErrMetadataValueType).
func metadataContractError(key string, contract common.MetadataFieldContract, value any, cause error) error {
	switch {
	case errors.Is(cause, common.ErrMetadataContractPrecision):
		return fmt.Errorf("%w: metadata field %q has %s precision in this dataset; %v is less precise",
			ErrMetadataValueType, key, contract.TimePrecision, value)
	case errors.Is(cause, common.ErrMetadataContractEnum):
		return fmt.Errorf("%w: metadata field %q accepts only its defined values in this dataset; %v is not one of them",
			ErrMetadataValueType, key, value)
	default:
		return metadataValueTypeError(key, contract.Type, value)
	}
}

// metadataValueTypeError explains a write its field's type cannot represent. Kept
// to one clause: the field, the type it has, and what was refused.
func metadataValueTypeError(key, fieldType string, value any) error {
	if common.MetadataValueType(value) == common.MetadataTypeList {
		return fmt.Errorf(
			"%w: metadata field %q is %s in this dataset; multiple values cannot be written to it",
			ErrMetadataValueType, key, fieldType)
	}
	return fmt.Errorf(
		"%w: metadata field %q is %s in this dataset; %v is not a valid %s value",
		ErrMetadataValueType, key, fieldType, value, fieldType)
}

// sameMetadataJSON reports whether two values are the same JSON, which is what a
// client that sends back a value it read produces: 5 and 5.0 are one number.
func sameMetadataJSON(left, right any) bool {
	leftJSON, leftErr := json.Marshal(left)
	rightJSON, rightErr := json.Marshal(right)
	return leftErr == nil && rightErr == nil && bytes.Equal(leftJSON, rightJSON)
}
