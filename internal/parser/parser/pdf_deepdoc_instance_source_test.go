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

package parser

import "testing"

// Under the unified contract, a deepdoc parse_method selects the DeepDoc
// engine and layout_recognizer carries its instance. ConfigureFromSetup must
// read the instance from layout_recognizer, not from the retired
// deepdoc_instance_id key.
func TestPDFParser_ConfigureFromSetup_DeepDocInstanceFromLayout(t *testing.T) {
	p := NewPDFParser()
	p.ConfigureFromSetup(map[string]any{
		"parse_method":      "deepdoc",
		"layout_recognizer": "tenant-instance-1",
	})
	if p.DeepDocInstanceID != "tenant-instance-1" {
		t.Fatalf("DeepDocInstanceID = %q, want tenant-instance-1 (from layout_recognizer)", p.DeepDocInstanceID)
	}
}

// Adversarial: for a non-deepdoc engine, layout_recognizer is an instance of
// that engine and must not be copied into the DeepDoc instance field.
func TestPDFParser_ConfigureFromSetup_LayoutIgnoredForNonDeepDoc(t *testing.T) {
	p := NewPDFParser()
	p.ConfigureFromSetup(map[string]any{
		"parse_method":      "mineru",
		"layout_recognizer": "mineru-instance-1",
	})
	if p.DeepDocInstanceID != "" {
		t.Fatalf("DeepDocInstanceID = %q, want empty for non-deepdoc engine", p.DeepDocInstanceID)
	}
}

// The retired deepdoc_instance_id key must no longer be a source, even when
// present in a stale setup.
func TestPDFParser_ConfigureFromSetup_RetiredKeyIgnored(t *testing.T) {
	p := NewPDFParser()
	p.ConfigureFromSetup(map[string]any{
		"parse_method":        "deepdoc",
		"deepdoc_instance_id": "stale-instance",
	})
	if p.DeepDocInstanceID != "" {
		t.Fatalf("DeepDocInstanceID = %q, want empty (retired key ignored)", p.DeepDocInstanceID)
	}
}
