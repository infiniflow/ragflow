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

package indexdoc

import (
	"fmt"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/utility"
)

// RenameTextToContentWithWeight maps the canonical pre-index "text" field to the
// storage field "content_with_weight" and removes "text". The text value is
// always authoritative at this boundary — any pre-existing content_with_weight
// is overwritten so identity/embedding and persisted content cannot diverge.
func RenameTextToContentWithWeight(chunk map[string]any) {
	if text, ok := chunk["text"].(string); ok {
		chunk["content_with_weight"] = text
	}
	delete(chunk, "text")
}

// GetEmbeddingTokenConsumption extracts the embedding token consumption from pipeline output.
// Handles both int (Go native) and float64 (after JSON round-trip).
func GetEmbeddingTokenConsumption(output map[string]any) int {
	if output == nil {
		return 0
	}
	switch v := output[EmbeddingTokenConsumptionKey].(type) {
	case int:
		return v
	case float64:
		return int(v)
	default:
		common.Warn(fmt.Sprintf("unexpected type %T for embedding token consumption, key=%q", v, EmbeddingTokenConsumptionKey))
		return 0
	}
}

// ProcessChunksForPipeline mutates chunks into the pre-index structure used by
// the pipeline and returns merged metadata. It returns an error if a chunk's
// "text" field is present but not a string: that is an upstream contract
// violation (the chunker/parser must emit string text), and continuing would
// collapse every such chunk onto the same empty-text ChunkID, silently
// overwriting each other in the index. The caller fails the task so the
// violation surfaces instead of corrupting the index.
//
// Note: kb_id is intentionally NOT stamped here. It is an index-physical
// concern owned by the search engine at the write boundary (ES chunk.go
// InsertChunks and Infinity chunk.go InsertChunks both set kb_id = datasetID),
// so ingestion never carries the index schema for it.
func ProcessChunksForPipeline(
	chunks []map[string]any,
	docID string,
	docName string,
	now time.Time,
) (map[string]any, error) {
	if chunks == nil {
		return nil, nil
	}
	metadata := make(map[string]any)
	timeStr := now.Format("2006-01-02 15:04:05")
	timestamp := float64(now.UnixMicro()) / 1e6

	for _, ck := range chunks {
		ck["doc_id"] = docID
		ck["docnm_kwd"] = docName
		ck["create_time"] = timeStr
		ck["create_timestamp_flt"] = timestamp

		text, err := requireStringText(ck)
		if err != nil {
			return nil, err
		}

		if _, exists := ck["id"]; !exists {
			ck["id"] = common.ChunkID(docID, text)
		}

		cleanupConsumedChunkFields(ck)
		// The spreadsheet identity and page/slide number are keyed off fields
		// the strip is about to remove, so they must be read before it.
		spreadsheet := isSpreadsheetChunk(ck)
		pageNum := 0
		if !spreadsheet {
			pageNum = extractChunkPageNumber(ck)
		}
		stripPipelineOnlyFields(ck)
		metadata = mergeChunkMetadata(metadata, ck)
		RenameTextToContentWithWeight(ck)
		processChunkPositions(ck, spreadsheet)
		if pageNum > 0 {
			if _, exists := ck["page_num_int"]; !exists {
				ck["page_num_int"] = []int{pageNum}
			}
		}
	}
	return metadata, nil
}

// StampDatasetPagerank writes the dataset's pagerank onto every chunk a run is
// about to index. index-time doc template carries it
// (`if task["pagerank"]: doc[PAGERANK_FLD] = int(...)`), which is what makes a
// pagerank configured before parsing apply to the chunks it produces. Without
// it only the chunks that already existed when the setting was saved carry the
// value, since the dataset-level update rewrites rows rather than future ones.
func StampDatasetPagerank(chunks []map[string]any, pagerank int64) {
	if pagerank == 0 {
		return
	}
	for _, chunk := range chunks {
		chunk[common.PAGERANK_FLD] = pagerank
	}
}

// requireStringText enforces the pre-index wire contract: every chunk must
// carry a string "text" field before chunk-id generation or persistence mapping.
func requireStringText(ck map[string]any) (string, error) {
	textRaw, exists := ck["text"]
	if !exists {
		return "", fmt.Errorf("chunk missing required string text field")
	}
	text, ok := textRaw.(string)
	if !ok {
		return "", fmt.Errorf("chunk text must be string, got %T", textRaw)
	}
	return text, nil
}

// cleanupConsumedChunkFields strips the pipeline-only source fields
// (questions/keywords/summary) before persist. The stored question_kwd /
// important_kwd arrays and question_tks / important_tks / content_ltks are
// owned by the Tokenizer component; the executor does not produce them.
func cleanupConsumedChunkFields(ck map[string]any) {
	delete(ck, "questions")
	delete(ck, "keywords")
	delete(ck, "summary")
}

// pipelineOnlyFields are the pipeline's BOOKKEEPING keys, none of them a
// chunk-store column: the parser/chunker keys are consumed inside the
// pipeline (layout drives block-kind decisions, tk_nums carries the chunker's
// token count into the Tokenizer, layout*/image/context_* describe the media
// block, and page_number/table_id/sheet/headers/cells describe the table or
// spreadsheet block); embedding_text is the extractor's enriched embedding
// input consumed by the Tokenizer's fields selection; and
// _managed_metadata_keys carries the extractor-owned document metadata keys
// that the doc-state merge collects before this strip — the managed-key
// cleanup needs them, the index doc does not.
//
// The index doc carries none of them — its chunk builder emits only the
// persist fields — and the write boundary is where they stop: Elasticsearch
// and Vastbase would add a field for each key, and Infinity would drop each
// key at insert with a warning. media_ref is the deferred-image reference
// consumed by the upload pass; a chunk that still carries one must not reach
// the index.
var pipelineOnlyFields = []string{
	schema.ParentOffsetKey, schema.BodyLanguageKey,
	"tk_nums", "layout", "layout_type", "layoutno", "image", "media_ref",
	"context_above", "context_below", entity.DOCXCellContextKey, entity.SlideVisionContextKey,
	"page_number", "slide_number", "media_order", "_preserve_order",
	"table_id", "sheet", "sheet_index", "headers", "cells",
	"row_start", "row_end", "col_start", "col_end",
	"embedding_text", "figure_caption", "vlm_caption", "_managed_metadata_keys",
	schema.PrecomputedVectorModelKey, schema.PrecomputedVectorTextKey,
}

func extractChunkPageNumber(ck map[string]any) int {
	for _, key := range []string{"page_number", "slide_number"} {
		if raw, ok := ck[key]; ok {
			if n, ok := positionNumber(raw); ok && int(n) > 0 {
				return int(n)
			}
		}
	}
	return 0
}

// stripPipelineOnlyFields drops those bookkeeping keys at the index boundary,
// leaving the chunk with the persist schema only.
func stripPipelineOnlyFields(ck map[string]any) {
	for _, key := range pipelineOnlyFields {
		delete(ck, key)
	}
}

func mergeChunkMetadata(metadata map[string]any, ck map[string]any) map[string]any {
	metaVal, exists := ck["metadata"]
	if !exists {
		return metadata
	}
	metaMap, ok := metaVal.(map[string]any)
	if !ok {
		// Contract: ck["metadata"] is produced by the Extractor component and
		// is always a map[string]any (the merge of enable_metadata + the
		// field_name="metadata" extraction). A non-map value signals an
		// upstream bug, not a value to guess-parse — record and drop it.
		common.Warn(fmt.Sprintf("mergeChunkMetadata: chunk metadata is %T, want map[string]any; dropping", metaVal))
		delete(ck, "metadata")
		return metadata
	}
	metadata = utility.UpdateMetadataTo(metadata, metaMap)
	delete(ck, "metadata")
	return metadata
}

// processChunkPositions converts the raw "positions" field into indexable
// position fields, then removes the raw "positions" and the sibling
// "_pdf_positions" internal field. _pdf_positions is the parser-emitted
// position matrix consumed by the chunker's image-crop pass (pdfcrop_cgo.go);
// after the chunker it is dead weight with no index column, so it is pruned
// unconditionally — independent of "positions" and not gated on the
// early-return below.
//
// The field carries two vocabularies, and the branch on them is explicit
// rather than inferred from the shape:
//   - PDF items: [page, left, right, top, bottom] → page_num_int, top_int and
//     position_int (addPDFPositions);
//   - spreadsheet items (identity present): [sheet, rowStart, rowEnd,
//     colStart, colEnd] → position_int only (addSpreadsheetPositions), which
//     leaves the chunk's own top_int — the QA chunker's row index — intact.
//
// Two source types reach this point:
//   - []float64 — flat array of 5-tuples from parsers that emit positions
//     directly as a flat float64 slice.
//   - [][]float64 — the production path: positions flow through ChunkDoc
//     (json.RawMessage → decodeStructuredValue) which produces a slice of
//     5-element groups.
//
// Both are flattened into a single []float64, which the store helpers group by
// five. Unexpected types are logged and discarded.
func processChunkPositions(ck map[string]any, spreadsheet bool) {
	delete(ck, "_pdf_positions")
	poss, exists := ck["positions"]
	if !exists {
		return
	}
	switch v := poss.(type) {
	case []float64:
		storePositions(ck, v, spreadsheet)
	case [][]float64:
		flat := make([]float64, 0, len(v)*5)
		for _, group := range v {
			flat = append(flat, group...)
		}
		storePositions(ck, flat, spreadsheet)
	case [][]any:
		if flat, ok := flattenMixedPositions(v); ok {
			storePositions(ck, flat, spreadsheet)
		} else {
			common.Warn(fmt.Sprintf("chunk positions %T contained no usable rows; discarding", poss))
		}
	case []any:
		rows, ok := positionRowsFromAny(v)
		if !ok {
			common.Warn(fmt.Sprintf("chunk positions %T contained no usable rows; discarding", poss))
			break
		}
		if flat, ok := flattenMixedPositions(rows); ok {
			storePositions(ck, flat, spreadsheet)
		} else {
			common.Warn("chunk positions contained no usable rows; discarding")
		}
	default:
		common.Warn(fmt.Sprintf("chunk positions unexpected type %T; discarding", poss))
	}
	delete(ck, "positions")
}

func storePositions(ck map[string]any, flat []float64, spreadsheet bool) {
	if spreadsheet {
		addSpreadsheetPositions(ck, flat)
		return
	}
	addPDFPositions(ck, flat)
}

// isSpreadsheetChunk reports whether a chunk's "positions" carry the
// spreadsheet vocabulary, judged by the identity fields the strip removes
// later in the chunk loop.
func isSpreadsheetChunk(ck map[string]any) bool {
	if v, ok := ck["sheet_index"]; ok && v != nil {
		return true
	}
	sheet, ok := ck["sheet"].(string)
	return ok && sheet != ""
}

// AggregateTableDocMetadata collects unique per-column values across all chunks
// for columns with role "metadata" or "both", merges them into document metadata.
// Mirrors aggregate_table_doc_metadata
func AggregateTableDocMetadata(chunks []map[string]any, parserConfig map[string]interface{}) map[string]any {
	mode, roles, tableColumnNames := resolveTableColumnConfig(parserConfig)
	if mode == "" {
		mode = "auto"
	}
	if mode != "auto" && mode != "manual" {
		return nil
	}
	if roles == nil {
		roles = map[string]interface{}{}
	}
	var metaCols []string
	if len(tableColumnNames) > 0 {
		for _, n := range tableColumnNames {
			col, _ := n.(string)
			if col == "" {
				continue
			}
			role, _ := roles[col].(string)
			if role == "" {
				role = "both"
			}
			if role == "metadata" || role == "both" {
				metaCols = append(metaCols, col)
			}
		}
	} else {
		for col, v := range roles {
			role, _ := v.(string)
			if role == "metadata" || role == "both" {
				metaCols = append(metaCols, col)
			}
		}
	}
	if len(metaCols) == 0 {
		return nil
	}

	acc := make(map[string]map[string]struct{}, len(metaCols))
	for _, col := range metaCols {
		acc[col] = make(map[string]struct{})
	}
	for _, ck := range chunks {
		cd, _ := ck["chunk_data"].(map[string]interface{})
		if cd == nil {
			continue
		}
		for _, col := range metaCols {
			val, ok := cd[col]
			if !ok {
				continue
			}
			s, _ := val.(string)
			if s == "" {
				continue
			}
			acc[col][s] = struct{}{}
		}
	}

	out := make(map[string]any, len(acc))
	for col, vals := range acc {
		if len(vals) == 0 {
			continue
		}
		deduped := make([]string, 0, len(vals))
		for v := range vals {
			deduped = append(deduped, v)
		}
		out[col] = deduped
	}
	return out
}

// resolveTableColumnConfig reads table column settings from parser_config.
// Tries root-level flat keys first; falls back to resolving from a Parser
// component entry's spreadsheet config in a component-ID-keyed parser_config.
func resolveTableColumnConfig(parserConfig map[string]interface{}) (mode string, roles map[string]interface{}, names []interface{}) {
	mode, _ = parserConfig["table_column_mode"].(string)
	roles, _ = parserConfig["table_column_roles"].(map[string]interface{})
	rawNames, _ := parserConfig["table_column_names"].([]interface{})
	if mode != "" || roles != nil || len(rawNames) > 0 {
		return mode, roles, rawNames
	}
	for cid, raw := range parserConfig {
		if !common.IsParserComponentID(cid) {
			continue
		}
		comp, _ := raw.(map[string]interface{})
		if comp == nil {
			continue
		}
		ss, _ := comp["spreadsheet"].(map[string]interface{})
		if ss == nil {
			continue
		}
		if v, ok := ss["column_mode"].(string); ok {
			mode = v
		}
		if v, ok := ss["column_roles"].(map[string]interface{}); ok {
			roles = v
		}
		if v, ok := ss["column_names"].([]interface{}); ok {
			rawNames = v
		}
		return mode, roles, rawNames
	}
	return "", nil, nil
}
