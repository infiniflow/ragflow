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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"
	"ragflow/internal/service"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"ragflow/internal/common"

	"go.uber.org/zap"
)

// GetMetadataSummary get metadata summary for documents
func (s *DocumentService) GetMetadataSummary(ctx context.Context, kbID string, docIDs []string) (map[string]interface{}, error) {
	tenantID, err := s.metadataSvc.GetTenantIDByKBID(ctx, kbID)
	if err != nil {
		return nil, err
	}

	searchResult, err := s.metadataSvc.SearchMetadata(ctx, kbID, tenantID, docIDs, 1000)
	if err != nil {
		return nil, err
	}

	// Aggregate metadata from results. The dataset's declared field types win
	// over what the values happen to look like, so a field the dataset declares
	// as a list is shown (and edited) as one everywhere.
	return aggregateMetadataWithTypes(searchResult.MetadataRecords, s.metadataFieldSummaryTypes(ctx, kbID)), nil
}

// metadataFieldSummaryTypes is the type of every field the dataset knows: the
// recorded types of the fields it holds, overlaid by its declarations, which win
// because they are the contract a write must meet. The recorded types answer for
// a field whose current values no longer show the type - a list holding a single
// string would otherwise be summarised as a scalar.
func (s *DocumentService) metadataFieldSummaryTypes(ctx context.Context, kbID string) map[string]string {
	declared := s.declaredMetadataTypes(ctx, kbID)
	registered, err := s.registeredMetadataFieldTypes(ctx, kbID, nil)
	if err != nil {
		common.Warn("metadata summary: read the recorded field types failed",
			zap.String("datasetID", kbID), zap.Error(err))
		return declared
	}
	if len(registered) == 0 {
		return declared
	}
	types := make(map[string]string, len(declared)+len(registered))
	for key, fieldType := range registered {
		types[key] = fieldType
	}
	for key, fieldType := range declared {
		types[key] = fieldType
	}
	return types
}

// declaredMetadataTypes returns the metadata types the dataset declares in its
// parser_config, keyed by field name. A dataset that cannot be read declares
// nothing: the summary then falls back to the observed value types.
func (s *DocumentService) declaredMetadataTypes(ctx context.Context, kbID string) map[string]string {
	if s.kbDAO == nil || strings.TrimSpace(kbID) == "" {
		return nil
	}
	kb, err := s.kbDAO.GetByID(ctx, dao.DB, kbID)
	if err != nil || kb == nil {
		return nil
	}
	return common.DeclaredMetadataTypes(kb.ParserConfig)
}

// SetDocumentMetadata sets metadata for a document in the document engine.
//
// A connector's view of a document is a change of its own, not a step of a flow
// that records one version later (see Upsert), so this records the version that
// makes the values restorable. The metadata store has no transaction to join, so
// the write follows the same three steps as the document edit: the intent goes
// in first, the values second, and the version that describes them last. A
// process that dies before the version leaves the intent for the sweep, which
// puts the previous values back (see document_metadata_intent.go).
func (s *DocumentService) SetDocumentMetadata(ctx context.Context, docID string, meta map[string]interface{}) error {
	doc, tenantID, err := s.documentMetadataScope(ctx, docID)
	if err != nil {
		return err
	}

	// A write a dead process left unfinished is part of what the document holds,
	// so it is repaired before the values it replaced are read: otherwise the
	// pre-image would carry a change nobody recorded.
	s.sweepMetadataIntentsForDocuments(ctx, []string{docID})
	before, tracked, err := s.documentMetadataBeforeWrite(ctx, docID)
	if err != nil {
		return fmt.Errorf("failed to read the metadata the write replaces: %w", err)
	}

	meta = splitCombinedDocumentMetadataValues(meta)
	after := cloneDocumentMetadata(meta)

	var intents []string
	if tracked {
		intents, err = s.beginMetadataIntents(ctx, doc.KbID, tenantID, []metadataWrite{{
			docID:  docID,
			before: before,
			after:  after,
		}})
		if err != nil {
			return fmt.Errorf("failed to record the metadata write intent: %w", err)
		}
	}

	// Ensure the metadata store exists before writing (service-layer
	// create-on-first-write logic; the engine layer assumes it exists).
	if err := s.metadataSvc.EnsureMetadataStore(ctx, tenantID); err != nil {
		s.discardMetadataIntents(ctx, intents)
		return fmt.Errorf("failed to ensure metadata store: %w", err)
	}

	if err = s.docEngine.UpdateMetadata(ctx, docID, doc.KbID, meta, tenantID); err != nil {
		// The engine offers nothing to roll back to, so the values read before the
		// write are what puts them back.
		cause := fmt.Errorf("failed to update metadata: %w", err)
		if !tracked {
			return cause
		}
		return s.failDocumentMetadataWrite(ctx, docID, before, intents, cause)
	}
	if !tracked {
		return nil
	}
	if !metadataValuesMoved(before, after) {
		// A write that repeats the values is not a moment: nothing moved, so there
		// is nothing to record and the intent has nothing left to repair.
		s.discardMetadataIntents(ctx, intents)
		return nil
	}

	// The store keeps only the current values, so the history is the only place a
	// restore can read them back from. A history that cannot be recorded fails the
	// call and puts the values back: a change the timeline cannot name is a state
	// no restore can reach.
	if err := recordDocumentMetadataEditEE(ctx, doc.KbID, doc, before, after, intents); err != nil {
		cause := fmt.Errorf("failed to record the metadata history: %w", err)
		return s.failDocumentMetadataWrite(ctx, docID, before, intents, cause)
	}

	return nil
}

// DeleteDocumentMetadata deletes metadata keys for a document in the document engine.
//
// The delete leaves a smaller map behind, and that map is the state a restore to
// a later version has to put back - so it is recorded as the document's newest
// one, through the same intent-then-version order as an overwrite (see
// SetDocumentMetadata). The values the delete leaves are computed from the
// pre-image instead of read back: a read that failed after the keys were gone
// used to drop the history silently, and a map nobody read is no basis for a
// version.
func (s *DocumentService) DeleteDocumentMetadata(ctx context.Context, docID string, keys []string) error {
	doc, tenantID, err := s.documentMetadataScope(ctx, docID)
	if err != nil {
		return err
	}

	s.sweepMetadataIntentsForDocuments(ctx, []string{docID})
	before, tracked, err := s.documentMetadataBeforeWrite(ctx, docID)
	if err != nil {
		return fmt.Errorf("failed to read the metadata the delete replaces: %w", err)
	}

	after := cloneDocumentMetadata(before)
	for _, key := range keys {
		delete(after, key)
	}

	var intents []string
	if tracked {
		intents, err = s.beginMetadataIntents(ctx, doc.KbID, tenantID, []metadataWrite{{
			docID:  docID,
			before: before,
			after:  after,
		}})
		if err != nil {
			return fmt.Errorf("failed to record the metadata write intent: %w", err)
		}
	}

	// Delete metadata using the document engine
	err = s.docEngine.DeleteMetadataKeys(ctx, docID, doc.KbID, keys, tenantID)
	if err != nil {
		cause := fmt.Errorf("failed to delete metadata: %w", err)
		if !tracked {
			return cause
		}
		return s.failDocumentMetadataWrite(ctx, docID, before, intents, cause)
	}
	if !tracked {
		return nil
	}
	if !metadataValuesMoved(before, after) {
		// Every key named was already absent: the delete moved nothing, so it is
		// not a moment of the history.
		s.discardMetadataIntents(ctx, intents)
		return nil
	}

	if err := recordDocumentMetadataEditEE(ctx, doc.KbID, doc, before, after, intents); err != nil {
		cause := fmt.Errorf("failed to record the metadata history: %w", err)
		return s.failDocumentMetadataWrite(ctx, docID, before, intents, cause)
	}

	return nil
}

// metadataValuesMoved reports whether a write leaves the document with values
// other than the ones it held. A key added, changed or removed all count: the
// snapshot a version stores is the whole map, so a deletion is as much a change
// as an edit.
func metadataValuesMoved(before, after map[string]interface{}) bool {
	if len(before) != len(after) {
		return true
	}
	return !reflect.DeepEqual(before, after)
}

// DeleteDocumentAllMetadata deletes all metadata for a document in the document engine
func (s *DocumentService) DeleteDocumentAllMetadata(ctx context.Context, docID string) error {
	// Get document to find kb_id
	doc, err := s.documentDAO.GetByID(ctx, dao.DB, docID)
	if err != nil {
		return fmt.Errorf("document not found: %w", err)
	}
	return s.deleteDocumentAllMetadataInKB(ctx, docID, doc.KbID)
}

// deleteDocumentAllMetadataInKB is the same removal for a caller that already knows
// the dataset id. The removal paths need it: their document row is committed gone
// before the engine is cleaned up, so looking the row up here would answer
// "document not found" and leave the metadata behind for good.
func (s *DocumentService) deleteDocumentAllMetadataInKB(ctx context.Context, docID, kbID string) error {
	if s.metadataSvc == nil || s.docEngine == nil {
		return nil
	}
	tenantID, err := s.metadataSvc.GetTenantIDByKBID(ctx, kbID)
	if err != nil {
		return fmt.Errorf("failed to get tenant ID: %w", err)
	}

	// Build condition to match the document
	condition := map[string]interface{}{
		"id":    docID,
		"kb_id": kbID,
	}

	// Delete entire document metadata
	if _, err = s.docEngine.DeleteMetadata(ctx, condition, tenantID); err != nil {
		return fmt.Errorf("failed to delete document metadata: %w", err)
	}
	// Nothing is recorded: this is only called while the document itself is being
	// removed, and the delete version already says the document is gone. A state
	// row here would name a document that no longer exists - and, once its id is
	// reused, describe the next document with the previous one's values.
	return nil
}

// GetDocumentMetadataByID get metadata for a specific document
func (s *DocumentService) GetDocumentMetadataByID(ctx context.Context, docID string) (map[string]interface{}, error) {
	// Get document to find kb_id
	doc, err := s.documentDAO.GetByID(ctx, dao.DB, docID)
	if err != nil {
		return nil, fmt.Errorf("document not found: %w", err)
	}

	tenantID, err := s.metadataSvc.GetTenantIDByKBID(ctx, doc.KbID)
	if err != nil {
		return nil, err
	}

	searchResult, err := s.metadataSvc.SearchMetadata(ctx, doc.KbID, tenantID, []string{docID}, 1)
	if err != nil {
		return nil, err
	}

	// Return metadata if found
	if len(searchResult.MetadataRecords) > 0 {
		metadata := searchResult.MetadataRecords[0]
		return service.ExtractMetaFields(metadata)
	}

	return make(map[string]interface{}), nil
}

// GetDocumentMetadataByIDs returns metadata for a batch of documents in one
// dataset, sharing the tenant and index lookups across all of them.
func (s *DocumentService) GetDocumentMetadataByIDs(ctx context.Context, kbID string, docIDs []string) (map[string]map[string]interface{}, error) {
	out := make(map[string]map[string]interface{}, len(docIDs))
	if len(docIDs) == 0 {
		return out, nil
	}
	// Retry the whole tenant-lookup + index-search unit once: a transient
	// failure in either step would otherwise clear metadata for every doc in
	// the batch.
	search := func() (*service.SearchMetadataResponse, error) {
		tenantID, err := s.metadataSvc.GetTenantIDByKBID(ctx, kbID)
		if err != nil {
			return nil, err
		}
		return s.metadataSvc.SearchMetadata(ctx, kbID, tenantID, docIDs, len(docIDs))
	}
	result, err := search()
	if err != nil {
		result, err = search()
		if err != nil {
			return out, err
		}
	}
	seen := make(map[string]bool, len(result.MetadataRecords))
	for _, record := range result.MetadataRecords {
		docID, ok := service.ExtractDocumentID(record)
		if !ok || docID == "" || seen[docID] {
			continue
		}
		seen[docID] = true
		fields, err := service.ExtractMetaFields(record)
		if err != nil {
			fields = map[string]interface{}{}
		}
		out[docID] = fields
	}
	return out, nil
}

// GetMetadataByKBs get metadata for knowledge bases
func (s *DocumentService) GetMetadataByKBs(ctx context.Context, kbIDs []string) (map[string]interface{}, error) {
	if len(kbIDs) == 0 {
		return make(map[string]interface{}), nil
	}

	searchResult, err := s.metadataSvc.SearchMetadataByKBs(ctx, kbIDs, 10000)
	if err != nil {
		return nil, err
	}

	flattenedMeta := make(map[string]map[string][]string)
	numMetadata := len(searchResult.MetadataRecords)

	var allMetaFields []map[string]interface{}
	if numMetadata > 1 && len(searchResult.MetadataRecords) > 0 {
		firstMetadata := searchResult.MetadataRecords[0]
		if metaFieldsVal := firstMetadata["meta_fields"]; metaFieldsVal != nil {
			if v, ok := metaFieldsVal.([]byte); ok {
				allMetaFields = service.ParseAllLengthPrefixedJSON(v)
			}
		}
	}

	for idx, metadata := range searchResult.MetadataRecords {
		docID, ok := service.ExtractDocumentID(metadata)
		if !ok {
			continue
		}

		var metaFields map[string]interface{}
		var metaFieldsVal interface{}

		if len(allMetaFields) > 0 && idx < len(allMetaFields) {
			// Use pre-parsed meta_fields from concatenated data
			metaFields = allMetaFields[idx]
		} else {
			// Normal case - get from chunk
			metaFieldsVal = metadata["meta_fields"]
			if metaFieldsVal != nil {
				switch v := metaFieldsVal.(type) {
				case string:
					if err := common.UnmarshalJSONWithNumber([]byte(v), &metaFields); err != nil {
						continue
					}
				case []byte:
					// Try direct JSON parse first
					if err := common.UnmarshalJSONWithNumber(v, &metaFields); err != nil {
						// Try to parse as concatenated JSON objects
						metaFields = service.ParseLengthPrefixedJSON(v)
					}
				case map[string]interface{}:
					metaFields = v
				default:
					continue
				}
			}
		}

		if metaFields == nil {
			continue
		}

		// Process each metadata field
		for fieldName, fieldValue := range metaFields {
			if fieldName == "kb_id" || fieldName == "id" {
				continue
			}

			if _, ok := flattenedMeta[fieldName]; !ok {
				flattenedMeta[fieldName] = make(map[string][]string)
			}

			// Handle list and single values
			var values []interface{}
			switch v := fieldValue.(type) {
			case []interface{}:
				values = v
			default:
				values = []interface{}{v}
			}

			for _, val := range values {
				if val == nil {
					continue
				}
				strVal := common.MetadataValueString(val)
				flattenedMeta[fieldName][strVal] = append(flattenedMeta[fieldName][strVal], docID)
			}
		}
	}

	// Convert to map[string]interface{} for return
	var metaResult map[string]interface{} = make(map[string]interface{})
	for k, v := range flattenedMeta {
		metaResult[k] = v
	}

	return metaResult, nil
}

// aggregateMetadataWithTypes aggregates metadata from search results. A field
// the dataset declares in declaredTypes keeps that declared type - it is the
// contract a write must meet - and only an undeclared field takes the dominant
// type of its stored values. A mixed key therefore keeps reporting its declared
// scalar here while its list values are still listed, so the edit dialog never
// offers a shape the write path would refuse.
func aggregateMetadataWithTypes(chunks []map[string]interface{}, declaredTypes map[string]string) map[string]interface{} {
	// summary: map[fieldName]map[value]valueInfo
	summary := make(map[string]map[string]valueInfo)
	typeCounter := make(map[string]map[string]int)
	// A single list value makes the dataset's write rule resolve the field as a
	// list (MetadataFieldTypesFromRecords), whatever the scalar counts say.
	hasListValue := make(map[string]bool)
	orderCounter := 0

	for _, chunk := range chunks {
		// For metadata table, the actual metadata is in the "meta_fields" JSON field
		// Extract it first
		metaFieldsVal := chunk["meta_fields"]
		if metaFieldsVal == nil {
			continue
		}

		// Parse meta_fields - could be a string (JSON) or a map
		var metaFields map[string]interface{}
		switch v := metaFieldsVal.(type) {
		case string:
			// Parse JSON string
			if err := common.UnmarshalJSONWithNumber([]byte(v), &metaFields); err != nil {
				continue
			}
		case []byte:
			// Handle byte slice - Infinity returns concatenated JSON objects with length prefixes
			rawBytes := v

			// Try to detect and handle length-prefixed format
			// Format: [4-byte length][JSON][4-byte length][JSON]...
			parsedMetaFields := make(map[string]interface{})
			offset := 0
			for offset < len(rawBytes) {
				// Need at least 4 bytes for length prefix
				if offset+4 > len(rawBytes) {
					break
				}

				// Read 4-byte length (little-endian, not big-endian!)
				length := uint32(rawBytes[offset]) | uint32(rawBytes[offset+1])<<8 |
					uint32(rawBytes[offset+2])<<16 | uint32(rawBytes[offset+3])<<24

				// Check if length looks valid (not too large)
				if length > 10000 || length == 0 {
					// Try to find next '{' from current position
					nextBrace := -1
					for i := offset; i < len(rawBytes) && i < offset+100; i++ {
						if rawBytes[i] == '{' {
							nextBrace = i
							break
						}
					}
					if nextBrace > offset {
						// Skip to the next '{'
						offset = nextBrace
						continue
					}
					break
				}

				// Extract JSON data
				jsonStart := offset + 4
				jsonEnd := jsonStart + int(length)
				if jsonEnd > len(rawBytes) {
					jsonEnd = len(rawBytes)
				}

				jsonBytes := rawBytes[jsonStart:jsonEnd]

				// Try to parse this JSON
				var singleMeta map[string]interface{}
				if err := common.UnmarshalJSONWithNumber(jsonBytes, &singleMeta); err == nil {
					// Merge metadata from this document
					for k, vv := range singleMeta {
						if existing, ok := parsedMetaFields[k]; ok {
							// Combine values
							if existList, ok := existing.([]interface{}); ok {
								if newList, ok := vv.([]interface{}); ok {
									parsedMetaFields[k] = append(existList, newList...)
								} else {
									parsedMetaFields[k] = append(existList, vv)
								}
							} else {
								parsedMetaFields[k] = []interface{}{existing, vv}
							}
						} else {
							parsedMetaFields[k] = vv
						}
					}
				}

				offset = jsonEnd
			}

			// If we successfully parsed multiple JSON objects, use the merged result
			if len(parsedMetaFields) > 0 {
				metaFields = parsedMetaFields
			} else {
				// Fallback: try the original parsing method
				startIdx := -1
				for i, b := range rawBytes {
					if b == '{' {
						startIdx = i
						break
					}
				}
				if startIdx > 0 {
					strVal := string(rawBytes[startIdx:])
					if err := common.UnmarshalJSONWithNumber([]byte(strVal), &metaFields); err != nil {
						metaFields = map[string]interface{}{"raw": strVal}
					}
				} else if err := common.UnmarshalJSONWithNumber(rawBytes, &metaFields); err != nil {
					metaFields = map[string]interface{}{"raw": string(rawBytes)}
				}
			}
		case map[string]interface{}:
			metaFields = v
		default:
			continue
		}

		// Now iterate over the extracted metadata fields
		for k, v := range metaFields {
			// Skip nil values
			if v == nil {
				continue
			}

			// Determine value type
			valueType := getMetaValueType(v)

			// Track type counts
			if valueType != "" {
				if _, ok := typeCounter[k]; !ok {
					typeCounter[k] = make(map[string]int)
				}
				typeCounter[k][valueType] = typeCounter[k][valueType] + 1
			}
			if valueType == common.MetadataTypeList {
				hasListValue[k] = true
			}

			// Aggregate value counts. Flatten nested arrays so malformed values do
			// not surface in the UI as the literal string "[]".
			values := flattenMetadataSummaryValues(v)
			for _, vv := range values {
				if vv == nil {
					continue
				}
				sv := common.MetadataValueString(vv)

				if _, ok := summary[k]; !ok {
					summary[k] = make(map[string]valueInfo)
				}

				if existing, ok := summary[k][sv]; ok {
					// Already exists, just increment count
					existing.count++
					summary[k][sv] = existing
				} else {
					// First time seeing this value - record order
					summary[k][sv] = valueInfo{count: 1, firstOrder: orderCounter}
					orderCounter++
				}
			}
		}
	}

	// Build result with type information and sorted values
	result := make(map[string]interface{})
	for k, v := range summary {
		// Sort by count descending, then by firstOrder ascending (to match Python stable sort)
		// values: [value, count, firstOrder]
		values := make([][3]interface{}, 0, len(v))
		for val, info := range v {
			values = append(values, [3]interface{}{val, info.count, info.firstOrder})
		}
		// Use stable sort - sort by count descending, then by firstOrder
		sort.SliceStable(values, func(i, j int) bool {
			cntI := values[i][1].(int)
			cntJ := values[j][1].(int)
			if cntI != cntJ {
				return cntI > cntJ // count descending
			}
			// If counts equal, use firstOrder ascending (earlier appearance first)
			return values[i][2].(int) < values[j][2].(int)
		})

		// The field's type is the write contract: a declared type wins even when
		// historical values still hold a list (they are still listed below), and
		// an undeclared key reports the type the write path resolves - one list
		// value makes it a list, not a scalar writes would then be refused for.
		typeCounts := typeCounter[k]
		valueType := ""
		if declared, ok := declaredTypes[k]; ok {
			valueType = declared
		} else if hasListValue[k] {
			valueType = common.MetadataTypeList
		} else {
			// Deterministic tie-break: walk the type names in order, so a count
			// tie keeps the alphabetically first type instead of flickering
			// between requests.
			valueType = "string"
			maxCount := 0
			types := make([]string, 0, len(typeCounts))
			for t := range typeCounts {
				types = append(types, t)
			}
			sort.Strings(types)
			for _, t := range types {
				if typeCounts[t] > maxCount {
					maxCount = typeCounts[t]
					valueType = t
				}
			}
		}

		// Convert from [value, count, firstOrder] to [value, count] for output
		outputValues := make([][2]interface{}, len(values))
		for i, val := range values {
			outputValues[i] = [2]interface{}{val[0], val[1]}
		}

		result[k] = map[string]interface{}{
			"type":   valueType,
			"values": outputValues,
		}
	}

	return result
}

// getMetaValueType determines the type of a metadata value. The type vocabulary
// lives in the common package because the ingestion pipeline and the dataset
// metadata config use the same one.
func getMetaValueType(value interface{}) string {
	return common.MetadataValueType(value)
}

func flattenMetadataSummaryValues(value interface{}) []interface{} {
	switch typed := value.(type) {
	case []interface{}:
		result := make([]interface{}, 0, len(typed))
		for _, item := range typed {
			result = append(result, flattenMetadataSummaryValues(item)...)
		}
		return result
	case []string:
		result := make([]interface{}, 0, len(typed))
		for _, item := range typed {
			result = append(result, item)
		}
		return result
	case nil:
		return nil
	default:
		return []interface{}{typed}
	}
}

// isTimeString checks if a string is an ISO 8601 datetime.
func isTimeString(s string) bool {
	return common.IsMetadataTimeString(s)
}

// documentMetadataScope resolves the document and the tenant whose metadata
// store holds its values.
func (s *DocumentService) documentMetadataScope(ctx context.Context, docID string) (*entity.Document, string, error) {
	doc, err := s.documentDAO.GetByID(ctx, dao.DB, docID)
	if err != nil {
		return nil, "", fmt.Errorf("document not found: %w", err)
	}
	tenantID, err := s.metadataSvc.GetTenantIDByKBID(ctx, doc.KbID)
	if err != nil {
		return nil, "", fmt.Errorf("failed to get tenant ID: %w", err)
	}
	return doc, tenantID, nil
}

// clearDocumentMetadataStore drops every value a document holds.
func (s *DocumentService) clearDocumentMetadataStore(ctx context.Context, doc *entity.Document, tenantID string) error {
	if _, err := s.docEngine.DeleteMetadata(ctx,
		map[string]interface{}{"id": doc.ID, "kb_id": doc.KbID}, tenantID); err != nil {
		return fmt.Errorf("failed to delete document metadata: %w", err)
	}
	return nil
}

// writeDocumentMetadataStore writes the values a document is left with. An
// empty map writes nothing: the callers clear the row first when they mean to
// remove every key, so a write of nothing has nothing to do.
func (s *DocumentService) writeDocumentMetadataStore(ctx context.Context, doc *entity.Document, tenantID string, meta map[string]interface{}) error {
	if len(meta) == 0 {
		return nil
	}
	if err := s.docEngine.UpdateMetadata(ctx, doc.ID, doc.KbID,
		splitCombinedDocumentMetadataValues(meta), tenantID); err != nil {
		return fmt.Errorf("failed to update metadata: %w", err)
	}
	return nil
}

// writeDocumentMetadataSnapshot replaces a document's stored metadata with the
// given values and reports the dataset the document belongs to.
//
// It is the store half of a metadata write: no history row is appended, so a
// caller whose write has several steps records the state once, when it is
// final. The values are replaced as a whole - a snapshot says what the document
// holds, so a key it does not mention is a key the document does not have. A
// service without a document engine answers with no dataset and writes nothing,
// which is what the unit tests of the callers run against.
func (s *DocumentService) writeDocumentMetadataSnapshot(ctx context.Context, docID string, meta map[string]interface{}) (string, error) {
	if s.docEngine == nil || s.metadataSvc == nil {
		return "", nil
	}
	doc, tenantID, err := s.documentMetadataScope(ctx, docID)
	if err != nil {
		return "", err
	}
	// An empty snapshot is the one case the write cannot express on its own:
	// UpdateMetadata replaces the stored map, but writeDocumentMetadataStore
	// skips an empty one, so removing the last key is the delete's job.
	//
	// A snapshot that still holds values skips the delete: the engine's replace
	// already drops the keys the snapshot does not mention, while clearing first
	// would leave the document with no metadata at all whenever the write that
	// follows fails.
	if len(meta) == 0 {
		if err := s.clearDocumentMetadataStore(ctx, doc, tenantID); err != nil {
			return "", err
		}
		return doc.KbID, nil
	}
	if err := s.metadataSvc.EnsureMetadataStore(ctx, tenantID); err != nil {
		return "", fmt.Errorf("failed to ensure metadata store: %w", err)
	}
	if err := s.writeDocumentMetadataStore(ctx, doc, tenantID, meta); err != nil {
		return "", err
	}
	return doc.KbID, nil
}

func (s *DocumentService) replaceDocumentMetadata(ctx context.Context, docID string, meta map[string]any) error {
	// The state itself is recorded by the caller under the version that records
	// the change (see UpdateDatasetDocument): one record, keyed by that number.
	_, err := s.writeDocumentMetadataSnapshot(ctx, docID, meta)
	return err
}

// patchDocumentMetadata writes the new values and reports the document's display
// name, which the caller puts in the dataset timeline's change set. The name
// comes from the read the write already needs, so reporting it costs no extra
// lookup; a document that is not found answers with no name rather than failing
// a write that the caller has already decided to make.
func (s *DocumentService) patchDocumentMetadata(ctx context.Context, docID string, before, after map[string]interface{}) (string, error) {
	if s.docEngine == nil || s.metadataSvc == nil {
		return "", nil
	}

	deleteKeys := make([]string, 0)
	for key := range before {
		if _, ok := after[key]; !ok {
			deleteKeys = append(deleteKeys, key)
		}
	}

	// Check if anything actually changed.
	changed := false
	for key, value := range after {
		if !reflect.DeepEqual(before[key], value) {
			changed = true
			break
		}
	}
	if !changed && len(deleteKeys) == 0 {
		return "", nil
	}

	doc, tenantID, err := s.documentMetadataScope(ctx, docID)
	if err != nil {
		return "", err
	}
	if len(after) == 0 && len(deleteKeys) > 0 {
		if err := s.docEngine.DeleteMetadataKeys(ctx, docID, doc.KbID, deleteKeys, tenantID); err != nil {
			return "", fmt.Errorf("failed to delete metadata: %w", err)
		}
	}
	if len(after) > 0 {
		if err := s.metadataSvc.EnsureMetadataStore(ctx, tenantID); err != nil {
			return "", fmt.Errorf("failed to ensure metadata store: %w", err)
		}
	}
	// Send the complete 'after' map — UpdateMetadata replaces the stored
	// meta_fields wholesale on every engine, so a write carrying only the
	// delta would drop untouched keys. The delete above stays a separate step
	// for the empty-'after' case: writeDocumentMetadataStore skips empty maps,
	// so removing the last keys is the delete's job.
	if err := s.writeDocumentMetadataStore(ctx, doc, tenantID, after); err != nil {
		return "", err
	}
	// The values are recorded by the caller under the version that records the
	// change (see BatchUpdateDocumentMetadatas): one record, keyed by its number.
	return documentNameOf(doc), nil
}

// FilterDocumentIDsByMetadataCondition returns the IDs of the dataset's documents
// that match an API metadata_condition. The caller authorizes the dataset.
// An empty list means that no document matches. MetaFilter answers nil for a
// condition that every document meets, but only without a document universe; with
// the one read below the documents are listed. Callers must read nil as "do not
// narrow", never as "no match".
func (s *DocumentService) FilterDocumentIDsByMetadataCondition(ctx context.Context, datasetID string, condition map[string]interface{}) ([]string, common.ErrorCode, error) {
	// ParseAndConvert parses incoming {name, comparison_operator, value}
	// conditions, normalizes the operator, and preserves the (possibly
	// non-string) value. NormalizeMetaConditions then enforces
	// field-type/value-shape rules before MetaFilter runs. Both run before
	// the metadata read so an invalid condition is answered without touching
	// the store.
	filterInput := common.ParseAndConvert(condition)
	if filterInput == nil {
		return nil, common.CodeDataError, fmt.Errorf("metadata_condition has no usable conditions")
	}
	fieldTypes, typeErr := s.metadataSvc.GetMetadataFieldTypeNames(ctx, []string{datasetID})
	if typeErr != nil {
		return nil, common.CodeServerError, fmt.Errorf("failed to load metadata field types: %w", typeErr)
	}
	normalized, normErr := common.NormalizeMetaConditions(filterInput.Conditions, fieldTypes)
	if normErr != nil {
		return nil, common.CodeDataError, fmt.Errorf("invalid metadata_condition: %w", normErr)
	}
	filterInput.Conditions = normalized

	// Only `empty` / `not empty` consult the document universe (documents
	// without a metadata row); the other operators are answered from the
	// flattened metadata buckets, so the document-table read is skipped for
	// them.
	needUniverse := common.MetaConditionsNeedDocUniverse(normalized)
	flattedMeta, universe, err := s.metadataSvc.GetFlattedMetaForFilter(ctx, []string{datasetID}, needUniverse)
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("failed to get flattened metadata: %w", err)
	}
	filterInput.DocIDs = universe
	return common.MetaFilter(flattedMeta, filterInput), common.CodeSuccess, nil
}

// BatchUpdateDocumentMetadatas implements the shared logic for
// PATCH /datasets/:dataset_id/documents/metadatas  and
// POST  /datasets/:dataset_id/metadata/update.
func (s *DocumentService) BatchUpdateDocumentMetadatas(
	ctx context.Context,
	datasetID string,
	selector *MetadataSelector,
	updates []MetadataUpdate,
	deletes []MetadataDelete,
) (*BatchUpdateMetadatasResponse, common.ErrorCode, error) {
	if selector == nil {
		selector = &MetadataSelector{}
	}
	// Clearing a field is a deletion, not a write of "" or []: a blank carries no
	// value and no type, and storing it would pin a text mapping on a number or
	// time field and hide the key from the "is empty" filter. The split runs
	// before the validation and the type checks, so a cleared field is never a
	// missing value or a type error.
	updates, blankDeletes := splitBlankMetadataUpdates(updates)
	if len(blankDeletes) > 0 {
		deletes = append(append([]MetadataDelete{}, deletes...), blankDeletes...)
	}
	if code, err := validateBatchUpdateDocumentMetadatasRequest(selector, updates, deletes); err != nil {
		return nil, code, err
	}

	// The dataset is authorized before anything is written for it. The type rows
	// below belong to the dataset rather than to a document, so a request that
	// names no document - no selector, or a filter that matched none - would
	// otherwise write them with nothing checked: the per-document check after the
	// target lookup has no document to look up in that case.
	if err := service.CheckDatasetWriteAccess(ctx, datasetID, permission.OperationUpdate); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}

	// Resolve which document IDs to target.
	targetDocIDs := make(map[string]struct{})

	if len(selector.DocumentIDs) > 0 {
		// Validate that supplied IDs actually belong to this dataset.
		allRows, err := s.documentDAO.GetAllDocIDsByKBIDs(ctx, dao.DB, []string{datasetID})
		if err != nil {
			return nil, common.CodeServerError, fmt.Errorf("failed to list dataset documents: %w", err)
		}
		kbDocIDSet := make(map[string]struct{}, len(allRows))
		for _, row := range allRows {
			kbDocIDSet[row["id"]] = struct{}{}
		}
		var invalidIDs []string
		for _, id := range selector.DocumentIDs {
			if _, ok := kbDocIDSet[id]; !ok {
				invalidIDs = append(invalidIDs, id)
			}
		}
		if len(invalidIDs) > 0 {
			return nil, common.CodeDataError, fmt.Errorf("these documents do not belong to dataset %s: %s",
				datasetID, strings.Join(invalidIDs, ", "))
		}
		for _, id := range selector.DocumentIDs {
			targetDocIDs[id] = struct{}{}
		}
	}

	// Apply metadata_condition filter.
	if len(selector.MetadataCondition) > 0 {
		filteredIDs, code, err := s.FilterDocumentIDsByMetadataCondition(ctx, datasetID, selector.MetadataCondition)
		if err != nil {
			return nil, code, err
		}
		if filteredIDs != nil {
			filteredSet := make(map[string]struct{}, len(filteredIDs))
			for _, id := range filteredIDs {
				filteredSet[id] = struct{}{}
			}

			if len(targetDocIDs) > 0 {
				// Intersect with the document_ids restriction.
				for id := range targetDocIDs {
					if _, ok := filteredSet[id]; !ok {
						delete(targetDocIDs, id)
					}
				}
			} else {
				targetDocIDs = filteredSet
			}

			// Early-exit when conditions given but nothing matched.
			rawConds, _ := selector.MetadataCondition["conditions"]
			if rawConds != nil && len(targetDocIDs) == 0 {
				return &BatchUpdateMetadatasResponse{Updated: 0, MatchedDocs: 0}, common.CodeSuccess, nil
			}
		}
	}

	ids := make([]string, 0, len(targetDocIDs))
	for id := range targetDocIDs {
		ids = append(ids, id)
	}
	checkWrite := service.PrepareDocumentWriteCheck(ctx, datasetID, ids, permission.OperationUpdate, "")
	for _, docID := range ids {
		if err := checkWrite(docID); err != nil {
			code, permissionErr := permissionresponse.Normalize(err)
			return nil, code, permissionErr
		}
	}

	// Phase zero - repair. A write another process left unfinished is part of what
	// these documents currently hold: reading it as the pre-image would put a
	// change nobody recorded underneath the new values and write it back for good.
	// Repairing first is also what makes the pre-image the values the history
	// agrees with.
	s.sweepMetadataIntentsForDocuments(ctx, ids)

	// Phase one - the type contract. A metadata field has one type per dataset, so
	// the requested types are checked against it before any document is touched: a
	// batch must not write a
	// different type to some of the documents and fail on the others. This runs
	// after the authorization on purpose - recording a type is a write of its own,
	// and a batch that targeted no document writes none, exactly like the values.
	if len(ids) > 0 {
		updatedKeys := make([]string, 0, len(updates))
		for _, update := range updates {
			updatedKeys = append(updatedKeys, update.Key)
		}
		fieldTypes, tenantID, err := s.resolveMetadataFieldTypes(ctx, datasetID, updatedKeys)
		if err != nil {
			// A lost first-write race is a conflict with the dataset's contract,
			// not a server failure: the request is what cannot land, the same way
			// the register and validate steps report it.
			if errors.Is(err, ErrMetadataFieldTypeConflict) {
				return nil, common.CodeDataError, err
			}
			return nil, common.CodeServerError, err
		}
		// A key none of the sources knows is typed by this write, and the value it
		// carries is held to that type: the declaration and the value are one
		// act, so a first write cannot register "number" and store "many".
		declaredTypes := metadataUpdateFieldTypes(updates, fieldTypes)
		updates, err = validateMetadataUpdates(updates, metadataWriteTypes(fieldTypes, declaredTypes))
		if err != nil {
			return nil, common.CodeDataError, err
		}
		// Every field this batch writes is recorded before the values land: the
		// type of a known key is the contract a later write is held to even if the
		// metadata index has not refreshed yet, and an unknown key is declared by
		// this write.
		if len(declaredTypes) > 0 {
			if err := s.registerMetadataFieldTypes(ctx, datasetID, tenantID, declaredTypes); err != nil {
				// A lost type race is the request's data; a registry that cannot
				// be written is the service's problem.
				err = fmt.Errorf("failed to record the metadata field types: %w", err)
				if isMetadataDataError(err) {
					return nil, common.CodeDataError, err
				}
				return nil, common.CodeServerError, err
			}
		}
	}

	// Phase two - plan. The values live in the document engine, which has no
	// transaction to roll back, so the batch undoes itself from pre-images: every
	// document is read before anything is written, and the read is one call for
	// the whole batch rather than one per document.
	currentMetaByID, err := s.GetDocumentMetadataByIDs(ctx, datasetID, ids)
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("failed to read the metadata of the batch: %w", err)
	}
	planned := make([]metadataWrite, 0, len(ids))
	// The delete keys this batch asks for, and the ones none of the targeted
	// documents holds any more once the batch has been applied. A key that drops
	// out here is only a candidate for its type row to be dropped: another
	// document outside the target set may still hold it (see
	// dropClearedMetadataFieldTypes).
	clearedKeys := make(map[string]struct{}, len(deletes))
	for _, key := range metadataDeleteKeys(deletes) {
		clearedKeys[key] = struct{}{}
	}
	for _, docID := range ids {
		before := cloneDocumentMetadata(currentMetaByID[docID])
		after := cloneDocumentMetadata(before)
		// Apply batch metadata update and delete semantics per document so
		// list-valued fields are handled properly rather than overwritten by a
		// plain map merge-then-delete.
		changed := applyDocumentMetadataUpdates(after, updates)
		if applyDocumentMetadataDeletes(after, deletes) {
			changed = true
		}
		// A document that still holds one of the keys is proof the field exists;
		// it keeps the key out of the drop set regardless of what the others did.
		for key := range clearedKeys {
			if value, ok := after[key]; ok && !blankValue(value) {
				delete(clearedKeys, key)
			}
		}
		if !changed || reflect.DeepEqual(before, after) {
			continue
		}
		planned = append(planned, metadataWrite{docID: docID, before: before, after: after})
	}
	if len(planned) == 0 {
		// A save that repeated the previous values is not a moment: nothing moved,
		// so there is nothing to write and nothing to record.
		return &BatchUpdateMetadatasResponse{Updated: 0, MatchedDocs: len(ids)}, common.CodeSuccess, nil
	}

	// Phase three - intent. The compensation below can only run inside this
	// process: if it dies between the engine write and the version, nothing here
	// puts the values back. These rows are what the sweep can act on later, so
	// they are written before the first value leaves the metadata database.
	intents, err := s.beginMetadataIntentsForBatch(ctx, datasetID, planned)
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("failed to record the metadata write intent: %w", err)
	}

	// Phase four - apply. Each value lands in the engine as it goes, together with
	// the values it replaced; a document whose write fails takes the batch with
	// it, and the writes that already landed are put back.
	applied := make([]metadataWrite, 0, len(planned))
	// The documents whose values moved, gathered for the dataset timeline and
	// recorded once at the end: one batch update is one moment, so it appends one
	// version rather than a row per document it touched.
	metadataChanges := make([]entity.DatasetVersionChange, 0, len(planned))
	// The values each document came to hold, kept beside the change set: the
	// version row says who moved, and this is what a replay of that version puts
	// back when a later edit lands in the same millisecond.
	metaByDocument := make(map[string]map[string]interface{}, len(planned))
	for _, write := range planned {
		docName, patchErr := s.patchDocumentMetadata(ctx, write.docID, write.before, write.after)
		if patchErr != nil {
			cause := fmt.Errorf("failed to save the metadata of document %s: %w", write.docID, patchErr)
			return nil, common.CodeServerError, s.failMetadataWrites(ctx, applied, intents, cause)
		}
		applied = append(applied, write)
		metaByDocument[write.docID] = write.after
		metadataChanges = append(metadataChanges, entity.DatasetVersionChange{
			DocID:       write.docID,
			Entity:      entity.DatasetVersionChangeEntityDocument,
			Action:      entity.DatasetVersionChangeActionUpdate,
			Name:        docName,
			MetaChanges: metadataFieldChanges(write.before, write.after),
		})
	}

	// Phase three - record. An edit of the values is a version of its own: the
	// metadata store is not rebuilt by a restore, so the timeline is what says
	// whose metadata moved and when - the same reason the single-document path
	// records one. The intents are marked in the same transaction: a version that
	// is appended without them would leave the batch looking unrecorded, and the
	// sweep would put its values back. A version that cannot be recorded takes the
	// values with it: the batch is one change, not the part of it that landed.
	if err := recordMetadataVersionChangesEE(ctx, datasetID, metadataChanges, metaByDocument, intents); err != nil {
		cause := fmt.Errorf("failed to record the metadata history: %w", err)
		return nil, common.CodeServerError, s.failMetadataWrites(ctx, applied, intents, cause)
	}

	// The fields this batch emptied are gone from the dataset, so their recorded
	// types go with them. A failed document leaves its values unknown, which is
	// why this runs only after every targeted document saved.
	if len(applied) > 0 && len(clearedKeys) > 0 {
		cleared := make([]string, 0, len(clearedKeys))
		for key := range clearedKeys {
			cleared = append(cleared, key)
		}
		s.dropClearedMetadataFieldTypes(ctx, datasetID, cleared)
	}

	return &BatchUpdateMetadatasResponse{Updated: len(applied), MatchedDocs: len(ids)}, common.CodeSuccess, nil
}

// beginMetadataIntentsForBatch writes the intents of a batch, resolving the tenant
// the values live under once for the whole set.
//
// A deployment whose metadata store is not wired keeps no version at all, so the
// batch has nothing to stay consistent with and writes no intent: the rows would
// describe a repair of a store that is not there.
func (s *DocumentService) beginMetadataIntentsForBatch(ctx context.Context, datasetID string, writes []metadataWrite) ([]string, error) {
	if s.docEngine == nil || s.metadataSvc == nil {
		return nil, nil
	}
	tenantID, err := s.metadataSvc.GetTenantIDByKBID(ctx, datasetID)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve the tenant of dataset %s: %w", datasetID, err)
	}
	return s.beginMetadataIntents(ctx, datasetID, tenantID, writes)
}

// metadataWrite is one document's metadata write as a batch applies it: the values
// it replaces and the values it installs. The pre-image is what the batch puts
// back when a later write fails - the engine offers nothing else to roll back to.
type metadataWrite struct {
	docID  string
	before map[string]interface{}
	after  map[string]interface{}
}

// undoMetadataWrites puts back the values of every write a batch already made,
// newest first: the write closest to the failure is the one most likely to be
// half done.
//
// It reports the undo failures alone, and nil when every value is back. The
// caller still has its own cause to report; what it needs from this call is
// whether the rollback held, because that is what decides whether the intents can
// be dropped (see failMetadataWrites).
func (s *DocumentService) undoMetadataWrites(ctx context.Context, applied []metadataWrite) error {
	failures := make([]error, 0)
	for i := len(applied) - 1; i >= 0; i-- {
		write := applied[i]
		if err := s.restoreDocumentMetadataValues(ctx, write.docID, write.before); err != nil {
			failures = append(failures, err)
		}
	}
	if len(failures) == 0 {
		return nil
	}
	return errors.Join(failures...)
}

// restoreDocumentMetadataValues writes a document's values back as they were.
//
// The undo outlives the request: a caller that walked away must not leave the
// document in the state the refused write produced, so the context is detached
// from its cancellation.
func (s *DocumentService) restoreDocumentMetadataValues(ctx context.Context, docID string, values map[string]interface{}) error {
	if _, err := s.writeDocumentMetadataSnapshot(context.WithoutCancel(ctx), docID, values); err != nil {
		common.Warn("document metadata: failed to put the values of a refused write back",
			zap.String("docID", docID), zap.Error(err))
		return fmt.Errorf("restore the metadata of document %s: %w", docID, err)
	}
	return nil
}

func validateBatchUpdateDocumentMetadatasRequest(
	selector *MetadataSelector,
	updates []MetadataUpdate,
	deletes []MetadataDelete,
) (common.ErrorCode, error) {
	for _, upd := range updates {
		// A null value is a clear, and splitBlankMetadataUpdates has already
		// turned it into a delete: what reaches here carries a value of its own.
		if strings.TrimSpace(upd.Key) == "" {
			return common.CodeDataError, errors.New("each update requires key and value")
		}
		// The value has to be a shape a field can hold. An object is not one, and
		// nothing downstream would catch it: it has no type to check against, so it
		// would be stored as-is and no later write could be held to it.
		if !common.IsMetadataValueShape(upd.Value) {
			return common.CodeDataError, metadataValueShapeError(upd.Key)
		}
	}
	for _, del := range deletes {
		if strings.TrimSpace(del.Key) == "" {
			return common.CodeDataError, errors.New("each delete requires key")
		}
		// A delete with no value removes the whole key; one that names a value
		// removes that value, so it has to be a value.
		if del.Value != nil && !common.IsMetadataValueShape(del.Value) {
			return common.CodeDataError, metadataValueShapeError(del.Key)
		}
	}
	if selector != nil && selector.MetadataCondition != nil {
		if _, ok := selector.MetadataCondition["conditions"]; !ok && len(selector.MetadataCondition) > 0 {
			return common.CodeDataError, errors.New("metadata_condition must be an object")
		}
	}
	return common.CodeSuccess, nil
}

func cloneDocumentMetadata(meta map[string]interface{}) map[string]interface{} {
	if meta == nil {
		return map[string]interface{}{}
	}
	cloned := make(map[string]interface{}, len(meta))
	for k, v := range meta {
		cloned[k] = cloneDocumentMetadataValue(v)
	}
	return cloned
}

func splitCombinedDocumentMetadataValues(meta map[string]any) map[string]any {
	if len(meta) == 0 {
		return meta
	}
	out := make(map[string]any, len(meta))
	for key, value := range meta {
		switch typed := value.(type) {
		case []interface{}:
			out[key] = splitCombinedDocumentMetadataList(typed)
		case []string:
			items := make([]any, 0, len(typed))
			for _, item := range typed {
				items = append(items, item)
			}
			out[key] = splitCombinedDocumentMetadataList(items)
		default:
			out[key] = value
		}
	}
	return out
}

var combinedDocumentMetadataValueSplitter = regexp.MustCompile(`[、,，;；|]+`)

func splitCombinedDocumentMetadataList(items []any) []any {
	out := make([]interface{}, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			out = append(out, item)
			continue
		}
		parts := combinedDocumentMetadataValueSplitter.Split(strings.TrimSpace(text), -1)
		added := false
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			out = append(out, part)
			added = true
		}
		if !added {
			out = append(out, item)
		}
	}
	return dedupeDocumentMetadataList(out)
}

func cloneDocumentMetadataValue(v interface{}) interface{} {
	switch typed := v.(type) {
	case []interface{}:
		cp := make([]interface{}, len(typed))
		copy(cp, typed)
		return cp
	case []string:
		cp := make([]interface{}, 0, len(typed))
		for _, item := range typed {
			cp = append(cp, item)
		}
		return cp
	default:
		return typed
	}
}

func applyDocumentMetadataUpdates(meta map[string]interface{}, updates []MetadataUpdate) bool {
	changed := false
	for _, upd := range updates {
		key := strings.TrimSpace(upd.Key)
		if key == "" {
			continue
		}
		normalizedValue := normalizeDocumentMetadataUpdateValue(upd.Value, upd.ValueType)
		matchProvided := upd.Match != nil && common.MetadataValueString(upd.Match) != ""
		current, exists := meta[key]
		if !exists {
			if matchProvided {
				continue
			}
			if listVal, ok := toMetadataInterfaceSlice(normalizedValue); ok {
				meta[key] = dedupeDocumentMetadataList(listVal)
			} else {
				meta[key] = normalizedValue
			}
			changed = true
			continue
		}

		if curList, ok := toMetadataInterfaceSlice(current); ok {
			if !matchProvided {
				switch strings.ToLower(strings.TrimSpace(upd.ValueType)) {
				case "string", "number", "time":
					meta[key] = normalizedValue
					changed = true
					continue
				}
			}
			if !matchProvided {
				newList := append([]interface{}{}, curList...)
				if appendList, ok := toMetadataInterfaceSlice(normalizedValue); ok {
					newList = append(newList, appendList...)
				} else {
					newList = append(newList, normalizedValue)
				}
				newList = dedupeDocumentMetadataList(newList)
				if !reflect.DeepEqual(curList, newList) {
					meta[key] = newList
					changed = true
				}
				continue
			}

			replaced := false
			newList := make([]interface{}, 0, len(curList))
			for _, item := range curList {
				if documentMetadataValuesEqual(item, upd.Match) {
					if replacementList, ok := toMetadataInterfaceSlice(normalizedValue); ok {
						newList = append(newList, replacementList...)
					} else {
						newList = append(newList, normalizedValue)
					}
					replaced = true
				} else {
					newList = append(newList, item)
				}
			}
			newList = dedupeDocumentMetadataList(newList)
			if replaced && !reflect.DeepEqual(curList, newList) {
				meta[key] = newList
				changed = true
			}
			continue
		}

		if !matchProvided {
			if !reflect.DeepEqual(current, normalizedValue) {
				meta[key] = normalizedValue
				changed = true
			}
			continue
		}
		if documentMetadataValuesEqual(current, upd.Match) && !reflect.DeepEqual(current, normalizedValue) {
			meta[key] = normalizedValue
			changed = true
		}
	}
	return changed
}

func applyDocumentMetadataDeletes(meta map[string]interface{}, deletes []MetadataDelete) bool {
	changed := false
	for _, del := range deletes {
		key := strings.TrimSpace(del.Key)
		current, exists := meta[key]
		if key == "" || !exists {
			continue
		}

		if curList, ok := toMetadataInterfaceSlice(current); ok {
			if del.Value == nil {
				delete(meta, key)
				changed = true
				continue
			}
			newList := make([]interface{}, 0, len(curList))
			for _, item := range curList {
				if !documentMetadataValuesEqual(item, del.Value) {
					newList = append(newList, item)
				}
			}
			if len(newList) != len(curList) {
				if len(newList) == 0 {
					delete(meta, key)
				} else {
					meta[key] = newList
				}
				changed = true
			}
			continue
		}

		if del.Value == nil || documentMetadataValuesEqual(current, del.Value) {
			delete(meta, key)
			changed = true
		}
	}
	return changed
}

func toMetadataInterfaceSlice(v interface{}) ([]interface{}, bool) {
	switch typed := v.(type) {
	case []interface{}:
		cp := make([]interface{}, len(typed))
		copy(cp, typed)
		return cp, true
	case []string:
		cp := make([]interface{}, 0, len(typed))
		for _, item := range typed {
			cp = append(cp, item)
		}
		return cp, true
	default:
		return nil, false
	}
}

func dedupeDocumentMetadataList(items []interface{}) []interface{} {
	result := make([]interface{}, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		key := documentMetadataDedupeKey(item)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, item)
	}
	return result
}

// documentMetadataDedupeKey keeps strings, numbers and booleans apart while
// rendering numbers through MetadataValueString, so json.Number and float64
// large integers do not collapse into the same key or a scientific string.
func documentMetadataDedupeKey(value interface{}) string {
	if value == nil {
		return "nil"
	}
	switch v := value.(type) {
	case string:
		return "string:" + v
	case bool:
		return "bool:" + common.MetadataValueString(v)
	default:
		if isDocumentMetadataNumber(value) {
			return "number:" + common.MetadataValueString(value)
		}
		return fmt.Sprintf("%T:%s", value, common.MetadataValueString(value))
	}
}

func isDocumentMetadataNumber(value interface{}) bool {
	switch value.(type) {
	case json.Number, float32, float64,
		int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64:
		return true
	default:
		return false
	}
}

func documentMetadataValuesEqual(a, b interface{}) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return common.MetadataValueString(a) == common.MetadataValueString(b)
}

func normalizeDocumentMetadataUpdateValue(value interface{}, valueType string) interface{} {
	switch strings.ToLower(strings.TrimSpace(valueType)) {
	case "list":
		if list, ok := normalizeMetadataListValue(value); ok {
			return list
		}
		return []interface{}{value}
	case "number":
		scalar, ok := firstScalarMetadataValue(value)
		if !ok {
			return value
		}
		switch typed := scalar.(type) {
		case float64, float32, int, int8, int16, int32, int64,
			uint, uint8, uint16, uint32, uint64:
			return typed
		case json.Number:
			if i, err := typed.Int64(); err == nil {
				return i
			}
			if f, err := typed.Float64(); err == nil {
				return f
			}
		case string:
			trimmed := strings.TrimSpace(typed)
			if trimmed == "" {
				return ""
			}
			if i, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
				return i
			}
			if f, err := strconv.ParseFloat(trimmed, 64); err == nil {
				return f
			}
			return trimmed
		}
		return scalar
	case "string", "time":
		if scalar, ok := firstScalarMetadataValue(value); ok {
			return common.MetadataValueString(scalar)
		}
		return ""
	default:
		return value
	}
}

func normalizeMetadataListValue(value interface{}) ([]interface{}, bool) {
	switch typed := value.(type) {
	case []interface{}:
		result := make([]interface{}, 0, len(typed))
		for _, item := range typed {
			if nested, ok := normalizeMetadataListValue(item); ok {
				result = append(result, nested...)
				continue
			}
			if item != nil {
				result = append(result, item)
			}
		}
		return result, true
	case []string:
		result := make([]interface{}, 0, len(typed))
		for _, item := range typed {
			result = append(result, item)
		}
		return result, true
	default:
		return nil, false
	}
}

func firstScalarMetadataValue(value interface{}) (interface{}, bool) {
	if list, ok := normalizeMetadataListValue(value); ok {
		for _, item := range list {
			if item != nil {
				return item, true
			}
		}
		return nil, false
	}
	if value == nil {
		return nil, false
	}
	return value, true
}
