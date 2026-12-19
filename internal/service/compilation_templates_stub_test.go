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

//go:build !ee

package service

import (
	"testing"

	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

func TestCommunityBuiltinTemplates(t *testing.T) {
	t.Chdir("../..")
	templates, err := loadBuiltinTemplates()
	if err != nil {
		t.Fatal(err)
	}
	if len(templates) == 0 {
		t.Fatal("shared builtin templates missing")
	}
	for _, template := range templates {
		if _, err := kccommon.KindToVariant(template.Kind); err != nil {
			t.Errorf("unsupported builtin %q: %v", template.Kind, err)
		}
		if template.Kind == "timeline" {
			t.Fatal("enterprise timeline exposed in community palette")
		}
	}
}
