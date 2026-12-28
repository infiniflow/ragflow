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

//go:build cgo && integration

package pdf

import (
	"fmt"
	"os"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

// TestAN0590FigureBounds exercises complete DLA figure bounds on the real PDF.
// AN0590_PDF points to an0590scv140.pdf; MODEL_DIR supplies DeepDOC models.
func TestAN0590FigureBounds(t *testing.T) {
	path := os.Getenv("AN0590_PDF")
	if path == "" {
		t.Skip("AN0590_PDF is required")
	}
	analyzer := mustConnectInProcessAnalyzer(t)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg := pdf.DefaultParserConfig()
	result, err := NewParser(cfg).ParsePageService(t.Context(), data, testLocalParser(analyzer))
	if err != nil {
		t.Fatal(err)
	}
	defer result.Close()
	for _, tc := range []struct {
		number, page        int
		minWidth, minHeight float64
	}{
		{2, 1, 240, 50}, {3, 3, 350, 100},
	} {
		t.Run(fmt.Sprintf("figure%d", tc.number), func(t *testing.T) {
			var position *pdf.Position
			for _, section := range result.Figures() {
				for i := range section.Positions {
					pos := &section.Positions[i]
					if len(pos.PageNumbers) == 1 && pos.PageNumbers[0] == tc.page &&
						pos.Right-pos.Left >= tc.minWidth && pos.Bottom-pos.Top >= tc.minHeight {
						position = pos
						break
					}
				}
			}
			if position == nil {
				t.Fatalf("figure %d missing", tc.number)
			}
		})
	}
}
