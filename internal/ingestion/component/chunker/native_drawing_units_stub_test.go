//go:build !ee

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

package chunker

import "testing"

func TestCommunityChunkingDoesNotEnableEnterpriseUnitPolicy(t *testing.T) {
	for _, format := range []string{"dgn", "rvt", "cad", "pdf", "docx", "text", ""} {
		t.Run(format, func(t *testing.T) {
			if preserveParserUnits(format) {
				t.Fatalf("community build enabled enterprise parser-unit policy for %q", format)
			}
		})
	}
}
