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

package handler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	compilercommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/ingestion/component/knowledge_compiler/wiki"
)

type claimGuidanceChat struct {
	requests []compilercommon.ChatRequest
	err      error
}

func (c *claimGuidanceChat) Chat(_ context.Context, req compilercommon.ChatRequest) (*compilercommon.ChatResponse, error) {
	c.requests = append(c.requests, req)
	return nil, c.err
}

// Saved claim and type guidance must reach the actual MAP model request on both create
// and update, using the same canonical field shapes as the template editor.
func TestCompilationTemplateGroupSavedGuidanceReachesWiki(t *testing.T) {
	db := setupGroupHandlerDB(t)
	r := newCompilationTemplateGroupHandlerRouter()
	groupID := ""
	for _, operation := range []string{"create", "update"} {
		t.Run(operation, func(t *testing.T) {
			statement := "Extract audited financial claims for " + operation + "."
			subject := "Use the legal entity name for " + operation + "."
			entityRule := "Keep the commissioning identifier for " + operation + "."
			relationRule := "Direction is technician to sensor for " + operation + "."
			body := fmt.Sprintf(`{"name":"Wiki","templates":[{"name":"Wiki","kind":"wiki","config":{"kind":"wiki","claim":{"fields":[{"statement":%q,"subject":%q}]},"entity":{"fields":[{"type":"sensor","description":"Installed physical sensor","rule":%q}]},"relation":{"fields":[{"type":"calibrates","description":"Calibration performed on equipment","rule":%q}]}}}]}`, statement, subject, entityRule, relationRule)
			var saved groupSaveResponse
			if operation == "create" {
				saved = postCompilationTemplateGroup(t, r, body)
				groupID, _ = saved.Data["id"].(string)
			} else {
				saved = putCompilationTemplateGroup(t, r, groupID, body)
			}
			if saved.Code != int(common.CodeSuccess) || groupID == "" {
				t.Fatalf("save: code=%d message=%s id=%s", saved.Code, saved.Message, groupID)
			}
			var template entity.CompilationTemplate
			if err := db.Where("group_id = ?", groupID).Take(&template).Error; err != nil {
				t.Fatal(err)
			}
			captured := context.Canceled
			chat := &claimGuidanceChat{err: captured}
			param := compilercommon.Param{}.Defaults()
			param.LLMID, param.Language = "test-llm", "English"
			_, err := wiki.Run(t.Context(), compilercommon.Deps{Chat: chat}, param, compilercommon.Inputs{
				DocID:           "doc-1",
				Chunks:          []compilercommon.Chunk{{ID: "chunk-1", Text: "Acme reported audited revenue."}},
				VariantSpecific: map[string]any{"parser_config": map[string]any(template.Config)},
			})
			if !errors.Is(err, captured) {
				t.Fatalf("expected to stop after capturing MAP request, got %v", err)
			}
			if len(chat.requests) != 1 {
				t.Fatalf("expected one MAP model request, got %d", len(chat.requests))
			}
			for _, want := range []string{statement, subject, "sensor", "Installed physical sensor", entityRule, "calibrates", "Calibration performed on equipment", relationRule} {
				if !strings.Contains(chat.requests[0].UserPrompt, want) {
					t.Errorf("successfully saved guidance missing from MAP model request: %q", want)
				}
			}
		})
	}
}
