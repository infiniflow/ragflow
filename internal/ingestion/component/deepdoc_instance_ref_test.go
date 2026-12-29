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

package component

import (
	"testing"

	"ragflow/internal/ingestion/component/schema"
)

// The resolver hook runs before ConfigureFromSetup, so its instance reference
// must be derived straight from the PDF setup. For the unified deepdoc engine
// the reference lives in layout_recognizer; the retired deepdoc_instance_id
// key is ignored.
func TestDeepDocInstanceRefFromSetup(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup schema.ParserSetup
		want  string
	}{
		{
			name:  "deepdoc from layout",
			setup: schema.ParserSetup{"parse_method": "deepdoc", "layout_recognizer": "inst-1"},
			want:  "inst-1",
		},
		{
			name:  "retired key ignored",
			setup: schema.ParserSetup{"parse_method": "deepdoc", "deepdoc_instance_id": "stale"},
			want:  "",
		},
		{
			name:  "non-deepdoc layout ignored",
			setup: schema.ParserSetup{"parse_method": "mineru", "layout_recognizer": "mineru-inst"},
			want:  "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := deepdocInstanceRefFromSetup(tc.setup); got != tc.want {
				t.Fatalf("deepdocInstanceRefFromSetup = %q, want %q", got, tc.want)
			}
		})
	}
}
