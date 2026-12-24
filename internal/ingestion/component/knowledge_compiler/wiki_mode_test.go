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

package knowledge_compiler

import (
	"context"
	"strings"
	"sync"
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

type wikiModeChat struct {
	mu        sync.Mutex
	planCalls int
}

func (c *wikiModeChat) Chat(_ context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	if req.JSONMode {
		if strings.Contains(req.SystemPrompt, "knowledge compilation planner") {
			c.mu.Lock()
			c.planCalls++
			c.mu.Unlock()
			return &common.ChatResponse{Content: `{"pages":[{"title":"Alpha","page_type":"entity","topic":"General","entity_names":["Alpha"]}]}`}, nil
		}
		return &common.ChatResponse{Content: `{"entities":[{"name":"Alpha","type":"person","aliases":[],"source_chunk_id":"c1"}],"concepts":[],"claims":[{"statement":"Alpha exists","subject":"Alpha","confidence":"explicit","source_chunk_id":"c1"}],"relations":[],"topics":[]}`}, nil
	}
	return &common.ChatResponse{Content: "# Alpha\n\nAlpha exists."}, nil
}

func TestWikiTemplateModeReachesPlanner(t *testing.T) {
	cases := []struct {
		mode         string
		wantPlanCall bool
	}{
		{mode: "topic", wantPlanCall: true},
		{mode: "entity", wantPlanCall: false},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			common.SetTemplateResolver(func(ctx context.Context, db *gorm.DB, tenantID, id string) (common.TemplateInfo, error) {
				if id == "tpl-wiki" {
					return common.TemplateInfo{ID: id, Kind: "wiki", Config: map[string]any{"mode": tc.mode}}, nil
				}
				return testTemplateResolver(ctx, db, tenantID, id)
			})
			t.Cleanup(func() { common.SetTemplateResolver(testTemplateResolver) })

			chat := &wikiModeChat{}
			common.SetDepsResolver(func(_ context.Context, tenantID, _, _ string) (common.Deps, error) {
				return common.Deps{
					Chat:            chat,
					Embed:           mockEmbedder{dim: 8},
					TenantID:        tenantID,
					ModelContextLen: common.DefaultLLMContextLength,
				}, nil
			})
			t.Cleanup(func() { common.SetDepsResolver(nil) })

			c, err := NewKnowledgeCompilerComponent("Compiler", map[string]any{
				"compilation_template_id": "tpl-wiki",
				"llm_id":                  "llm1",
				"embedding_model":         "emb1",
			})
			if err != nil {
				t.Fatalf("NewKnowledgeCompilerComponent: %v", err)
			}
			if _, err := c.Invoke(context.Background(), nil, map[string]any{
				"chunks":     []any{map[string]any{"id": "c1", "text": "Alpha exists."}},
				"doc_id":     "d1",
				"dataset_id": "ds1",
				"tenant_id":  "t1",
			}); err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			chat.mu.Lock()
			planCalls := chat.planCalls
			chat.mu.Unlock()
			if tc.wantPlanCall && planCalls == 0 {
				t.Fatal("topic mode did not invoke the planner")
			}
			if !tc.wantPlanCall && planCalls != 0 {
				t.Fatalf("entity mode invoked the planner %d time(s)", planCalls)
			}
		})
	}
}
