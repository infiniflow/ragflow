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

package templates

import (
	"reflect"
	"testing"
)

func TestListTemplatesReturnsIndependentSnapshots(t *testing.T) {
	original, err := List()
	if err != nil {
		t.Fatalf("list templates: %v", err)
	}
	if len(original) == 0 {
		t.Fatal("agent template catalogue is empty")
	}
	changed, err := List()
	if err != nil {
		t.Fatalf("list templates: %v", err)
	}
	for _, tmpl := range changed {
		tmpl.Title["en"] = "changed"
		tmpl.Description["en"] = "changed"
		tmpl.DSL["components"].(map[string]any)["changed"] = true
		tmpl.CanvasTypes[0] = "changed"
		*tmpl.Avatar = "changed"
		*tmpl.CanvasType = "changed"
	}
	fresh, err := List()
	if err != nil {
		t.Fatalf("list templates again: %v", err)
	}
	if !reflect.DeepEqual(fresh, original) {
		t.Fatal("mutating returned templates changed the embedded catalogue")
	}
}

func TestListWorkflowTemplatesExcludesIngestionTemplates(t *testing.T) {
	for range 2 {
		templates, err := List()
		if err != nil {
			t.Fatalf("list workflow templates: %v", err)
		}
		if len(templates) == 0 {
			t.Fatal("workflow template catalogue is empty")
		}
		for _, tmpl := range templates {
			if tmpl.CanvasCategory != "agent_canvas" {
				t.Errorf("template %s has category %q, want agent_canvas", tmpl.ID, tmpl.CanvasCategory)
			}
			if tmpl.ID == "" || tmpl.ID == "23" || tmpl.ID == "24" || tmpl.ID == "25" || tmpl.ID == "33" {
				t.Errorf("unexpected workflow template id %q", tmpl.ID)
			}
		}
	}
}
