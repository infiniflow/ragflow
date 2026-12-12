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

package dataset

import (
	"context"
	"errors"
	"slices"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
)

type suggestedQuestionEngine struct {
	fakeChatDocEngine
	search func(*types.SearchRequest) (*types.SearchResult, error)
}

func (e suggestedQuestionEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	return e.search(req)
}

func TestDatasetServiceSuggestQuestions(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	const datasetID = "423e4567e89b12d3a456426614174003"
	const tenantID = "questions-owner"
	insertAggregateTagsKB(t, datasetID, tenantID, string(entity.TenantPermissionMe), "", 0)
	ctx := withDatasetTestContext(t.Context(), tenantID, tenantID)

	t.Run("bounded dataset search and distinct questions", func(t *testing.T) {
		svc := &DatasetService{
			kbDAO: dao.NewKnowledgebaseDAO(),
			docEngine: suggestedQuestionEngine{search: func(req *types.SearchRequest) (*types.SearchResult, error) {
				if !slices.Equal(req.IndexNames, []string{"ragflow_" + tenantID}) || !slices.Equal(req.KbIDs, []string{datasetID}) {
					t.Fatalf("unexpected search scope: %+v", req)
				}
				if !slices.Equal(req.SelectFields, []string{"question_kwd"}) || req.Filter["available_int"] != 1 || req.Filter["exists"] != "question_kwd" || req.Limit != suggestedQuestionChunkLimit {
					t.Fatalf("unexpected search request: %+v", req)
				}
				return &types.SearchResult{Chunks: []map[string]interface{}{
					{"question_kwd": []string{" How do I enroll? ", ""}},
					{"question_kwd": []interface{}{"How do I enroll?", "Where is my schedule?", "How do I cancel?"}},
				}}, nil
			}},
		}
		got, code, err := svc.SuggestQuestions(ctx, "423e4567-e89b-12d3-a456-426614174003", 2)
		want := []string{"How do I enroll?", "Where is my schedule?"}
		if err != nil || code != common.CodeSuccess || !slices.Equal(got, want) {
			t.Fatalf("SuggestQuestions() = %v, %v, %v; want %v", got, code, err, want)
		}
	})

	t.Run("unauthorized dataset never reaches the search engine", func(t *testing.T) {
		outsider := withDatasetTestContext(t.Context(), "questions-outsider", tenantID)
		svc := &DatasetService{kbDAO: dao.NewKnowledgebaseDAO()}
		if _, code, err := svc.SuggestQuestions(outsider, datasetID, 5); code != common.CodeNotFound || err == nil {
			t.Fatalf("SuggestQuestions() = %v, %v; want not found", code, err)
		}
	})

	t.Run("empty index and search failure", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			err  error
			code common.ErrorCode
		}{
			{"missing index", types.ErrIndexNotFound, common.CodeSuccess},
			{"empty result", nil, common.CodeSuccess},
			{"backend error", errors.New("backend unavailable"), common.CodeServerError},
		} {
			t.Run(tc.name, func(t *testing.T) {
				svc := &DatasetService{
					kbDAO: dao.NewKnowledgebaseDAO(),
					docEngine: suggestedQuestionEngine{search: func(*types.SearchRequest) (*types.SearchResult, error) {
						return &types.SearchResult{}, tc.err
					}},
				}
				got, code, err := svc.SuggestQuestions(ctx, datasetID, 5)
				if code != tc.code {
					t.Fatalf("SuggestQuestions() code = %v, error = %v; want %v", code, err, tc.code)
				}
				if tc.code == common.CodeSuccess && (got == nil || len(got) != 0 || err != nil) {
					t.Fatalf("SuggestQuestions() = %v, %v; want a non-nil empty slice", got, err)
				}
				if tc.code == common.CodeServerError && !errors.Is(err, tc.err) {
					t.Fatalf("SuggestQuestions() error = %v; want %v", err, tc.err)
				}
			})
		}
	})
}
