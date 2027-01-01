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

// Package sqltext decodes JSON stored in text columns by SQL engines.
package sqltext

import (
	"encoding/json"
	"strings"
)

// DecodeJSON decodes a JSON value with the expected opening delimiter.
// It returns the original text if the delimiter differs or the JSON is invalid.
func DecodeJSON(text, prefix string) any {
	if !strings.HasPrefix(strings.TrimSpace(text), prefix) {
		return text
	}
	var decoded any
	if err := json.Unmarshal([]byte(text), &decoded); err != nil {
		return text
	}
	return decoded
}
