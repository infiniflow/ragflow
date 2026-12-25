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

package pipeline

import "ragflow/internal/utility"

// NormalizeParserConfigPages walks cfg and normalizes the "pages" field under
// every component's filetype setup under fail-fast semantics.
//
// When normalization succeeds, the normalized value is written back. When any
// "pages" value is invalid (non-list, or contains an invalid range), an error
// is returned immediately and the request should be rejected — no partial
// dropping, no保留 of malformed values.
//
// The walk is generic (not hardcoded to "pdf"): any filetype setup carrying a
// "pages" key is normalized. Setups without "pages" are skipped, so this is
// safe to run on any parser_config and never creates or deletes keys other
// than overwriting "pages" in place. Structural mismatches (non-map cpnID
// value, non-map setup) are silently skipped — they are not "pages" errors.
func NormalizeParserConfigPages(cfg map[string]any) error {
	if cfg == nil {
		return nil
	}
	for _, v := range cfg {
		params, ok := v.(map[string]any)
		if !ok {
			continue
		}
		for _, fv := range params {
			setup, ok := fv.(map[string]any)
			if !ok {
				continue
			}
			raw, ok := setup["pages"]
			if !ok {
				continue
			}
			normalized, err := utility.NormalizePDFPages(raw)
			if err != nil {
				return err
			}
			if normalized != nil {
				setup["pages"] = normalized
			}
			// nil (no value): leave the key as-is. Empty/null pages are
			// equivalent to "parse all pages"; overwriting with nil would
			// not change behavior but would mutate the map unnecessarily.
		}
	}
	return nil
}
