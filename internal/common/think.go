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

package common

import "strings"

// StripThinkTrailing cuts everything through the LAST `</think>` marker on the
// input and returns what follows.
//
// Matching the LAST `</think>` marker (rather than the first) ensures that
// inputs containing multiple `</think>` markers do not leave a residual think
// block in the response. When no `</think>` is present, s is returned
// unchanged. Note the marker is matched regardless of whether an opening
// `<think>` exists.
func StripThinkTrailing(s string) string {
	if i := strings.LastIndex(s, "</think>"); i >= 0 {
		return s[i+len("</think>"):]
	}
	return s
}
