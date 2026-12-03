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

package document

import (
	"ragflow/internal/entity"
	"testing"
)

func TestCommunityParserPreflightDoesNotGateDocuments(t *testing.T) {
	for _, name := range []string{"drawing.dwg", "template.dwt", "drawing.dxf", "drawing.dxfb", "drawing.dgn", "building.rvt", "document.pdf", "notes.txt"} {
		t.Run(name, func(t *testing.T) {
			if err := requireDocumentParserFeature(t.Context(), &entity.Document{Name: new(name)}); err != nil {
				t.Fatalf("community preflight denied %q: %v", name, err)
			}
		})
	}
	if err := requireDocumentParserFeature(t.Context(), nil); err != nil {
		t.Fatalf("community no-op preflight: %v", err)
	}
}
