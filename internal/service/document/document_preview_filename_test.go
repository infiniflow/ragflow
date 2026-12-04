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

import "testing"

func TestPreviewArtifactFileNameMatchesPayload(t *testing.T) {
	for _, tt := range []struct{ name, source, contentType, want string }{
		{"native DGN", "drawing.dgn", "application/json", "drawing.json"},
		{"JSON with charset", "drawing.rvt", "application/json; charset=utf-8", "drawing.json"},
		{"JSON mixed case", "drawing.dgn", "Application/JSON; Charset=UTF-8", "drawing.json"},
		{"JSON prefix is not JSON", "drawing.rvt", "application/jsonx", "drawing.pdf"},
		{"invalid media type", "drawing.rvt", "application/json; broken", "drawing.pdf"},
		{"native RVT", "model.rvt", "application/json", "model.json"},
		{"CAD DWG", "drawing.dwg", "application/pdf", "drawing.pdf"},
		{"CAD template", "template.dwt", "application/pdf", "template.pdf"},
		{"DXF", "drawing.dxf", "application/pdf", "drawing.pdf"},
		{"binary DXF", "drawing.dxfb", "application/pdf", "drawing.pdf"},
		{"Visio", "flow.vsdx", "application/pdf", "flow.pdf"},
		{"uppercase extension", "Building.RVT", "application/json", "Building.json"},
		{"multiple dots", "building.revision.2.rvt", "application/json", "building.revision.2.json"},
		{"unicode", "建筑模型.rvt", "application/json", "建筑模型.json"},
		{"spaces", "Sample building.rvt", "application/json", "Sample building.json"},
		{"no extension", "drawing", "application/json", "drawing.json"},
		{"empty JSON name", "", "application/json", "preview.json"},
		{"blank PDF name", " \t ", "application/pdf", "preview.pdf"},
		{"blank JSON name", " \t ", "application/json", "preview.json"},
		{"empty PDF name", "", "application/pdf", "preview.pdf"},
		{"existing PDF name", "drawing.pdf", "application/pdf", "drawing.pdf"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := previewFileName(tt.source, tt.contentType); got != tt.want {
				t.Fatalf("previewFileName(%q,%q)=%q, want %q", tt.source, tt.contentType, got, tt.want)
			}
		})
	}
}
