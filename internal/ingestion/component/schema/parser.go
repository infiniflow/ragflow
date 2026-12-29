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

package schema

import "maps"

// ParserSetup is a per-filetype parser configuration block. The keys are heterogeneous (e.g.,
// `parse_method`, `lang`, `fields`, `vlm`),
// so a free-form map best mirrors the dict literal
type ParserSetup map[string]any

// NormalizeParserSetups lifts nested families, preferring top-level fields,
// and removes retired spreadsheet parser options before storage or execution.
func NormalizeParserSetups(params map[string]any) map[string]any {
	flat := maps.Clone(params)
	if nested, ok := params["setups"].(map[string]any); ok {
		delete(flat, "setups")
		for family, setup := range nested {
			if top, exists := flat[family]; exists {
				setup = mergeSetupEntry(setup, top)
			}
			flat[family] = setup
		}
	}
	if sheet, ok := flat["spreadsheet"].(map[string]any); ok {
		sheet = maps.Clone(sheet)
		delete(sheet, "parse_method")
		delete(sheet, "tcadp_apiserver")
		delete(sheet, "tcadp_api_key")
		delete(sheet, "table_result_type")
		delete(sheet, "markdown_image_response_type")
		flat["spreadsheet"] = sheet
	}
	return flat
}

// mergeSetupEntry field-merges two same-family setup maps, with the
// top-level entry winning on conflicting keys. Non-map values (or a
// non-map on either side) replace outright.
func mergeSetupEntry(nested, top any) any {
	nestedMap, ok1 := nested.(map[string]any)
	topMap, ok2 := top.(map[string]any)
	if !ok1 || !ok2 {
		return top
	}
	merged := make(map[string]any, len(nestedMap)+len(topMap))
	maps.Copy(merged, nestedMap)
	maps.Copy(merged, topMap)
	return merged
}

// ParserOutputs is the result of invoking the Parser component. The
// wire format is "json", with structured JSON items as the only payload.
type ParserOutputs struct {
	// Name is the resolved source filename.
	Name string `json:"name"`

	// FileType is the canonical extension used for parser dispatch.
	FileType string `json:"file_type"`

	// JSON holds the list of structured sections (primary payload).
	JSON []map[string]any `json:"json"`

	// Lang is the language used by downstream tokenization and model calls.
	Lang string `json:"lang,omitempty"`

	// File is backend-produced file metadata (for example page_count,
	// outline, format, or sheets). When present, it replaces rather than
	// merges with the upstream file descriptor.
	File map[string]any `json:"file,omitempty"`

	// DocID, Bucket, and Path let downstream chunkers reacquire the source PDF
	// for preview cropping without carrying its binary in the payload.
	DocID  string `json:"doc_id,omitempty"`
	Bucket string `json:"bucket,omitempty"`
	Path   string `json:"path,omitempty"`
}
