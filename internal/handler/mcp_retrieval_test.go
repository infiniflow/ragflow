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
	"math"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/ingestion/knowledge_compile"
	"ragflow/internal/mcp"
	"ragflow/internal/permission"
	"ragflow/internal/service"
)

// recordingDatasetService records every call mcpRetrieval makes downstream. It
// implements each method explicitly (rather than embedding a nil service) so
// calls are counted even on paths that never reach them.
type recordingDatasetService struct {
	listCalls   int
	searchCalls int
	getCalls    int

	listPages  []int
	listSizes  []int
	request    *service.SearchDatasetsRequest
	searchUser string
	getIDs     []string

	listRows  []map[string]interface{}
	response  *service.SearchDatasetsResponse
	searchErr error
}

func (f *recordingDatasetService) ListDatasets(_ context.Context, _, _ string, page, pageSize int, _ []dao.OrderTerm, _ string, _ []string, _, _ string, _ []string, _ int32) ([]map[string]interface{}, int64, common.ErrorCode, error) {
	f.listCalls++
	f.listPages = append(f.listPages, page)
	f.listSizes = append(f.listSizes, pageSize)
	return f.listRows, int64(len(f.listRows)), common.CodeSuccess, nil
}

func (f *recordingDatasetService) SearchDatasets(ctx context.Context, req *service.SearchDatasetsRequest) (*service.SearchDatasetsResponse, error) {
	f.searchCalls++
	f.request = req
	f.searchUser = permission.UserIDFromContext(ctx)
	if f.searchErr != nil {
		return nil, f.searchErr
	}
	if f.response == nil {
		return &service.SearchDatasetsResponse{}, nil
	}
	return f.response, nil
}

func (f *recordingDatasetService) GetDataset(_ context.Context, datasetID string) (map[string]interface{}, common.ErrorCode, error) {
	f.getCalls++
	f.getIDs = append(f.getIDs, datasetID)
	return map[string]interface{}{"name": "dataset-" + datasetID}, common.CodeSuccess, nil
}

// isolateKnowledgeCompilePublisher restores the process-wide publisher that the
// success path installs through document.NewDocumentService.
func isolateKnowledgeCompilePublisher(t *testing.T) {
	t.Helper()
	prev := knowledge_compile.DefaultPublisher()
	t.Cleanup(func() { knowledge_compile.SetScheduler(prev) })
}

func TestMCPRetrievalUsesFixedWindowAndForwardsPagination(t *testing.T) {
	cases := []struct {
		name       string
		page       int
		pageSize   int
		wantPage   *int
		wantSize   *int
		wantJSONPg int
		wantJSONPS int
	}{
		{name: "first page", page: 1, pageSize: 10, wantPage: new(1), wantSize: new(10), wantJSONPg: 1, wantJSONPS: 10},
		{name: "half-full page", page: 1, pageSize: 50, wantPage: new(1), wantSize: new(50), wantJSONPg: 1, wantJSONPS: 50},
		{name: "mid page", page: 2, pageSize: 50, wantPage: new(2), wantSize: new(50), wantJSONPg: 2, wantJSONPS: 50},
		{name: "last full page inside window", page: 7, pageSize: 10, wantPage: new(7), wantSize: new(10), wantJSONPg: 7, wantJSONPS: 10},
		{name: "schema max page size", page: 1, pageSize: 100, wantPage: new(1), wantSize: new(100), wantJSONPg: 1, wantJSONPS: 100},
		{name: "exact window boundary is allowed", page: 8, pageSize: 64, wantPage: new(8), wantSize: new(64), wantJSONPg: 8, wantJSONPS: 64},
		{name: "unset pagination is forwarded as nil", page: 0, pageSize: 0, wantJSONPg: 1, wantJSONPS: 30},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateKnowledgeCompilePublisher(t)
			probe := &recordingDatasetService{}

			result, err := mcpRetrieval(permission.WithIdentity(t.Context(), "user-1", ""), probe, mcp.RetrievalRequest{
				DatasetIDs:  []string{"ds-1"},
				DocumentIDs: []string{"doc-1"},
				Question:    "alpha",
				Page:        tc.page,
				PageSize:    tc.pageSize,
			})
			if err != nil {
				t.Fatalf("mcpRetrieval failed: %v", err)
			}
			if probe.searchCalls != 1 {
				t.Fatalf("SearchDatasets calls = %d, want 1", probe.searchCalls)
			}
			if probe.listCalls != 0 {
				t.Fatalf("ListDatasets calls = %d, want 0 when dataset IDs are given", probe.listCalls)
			}
			got := probe.request
			if got == nil {
				t.Fatal("SearchDatasets did not receive a request")
			}
			if got.RerankCandidatesCount == nil || *got.RerankCandidatesCount != 512 {
				t.Fatalf("unexpected rerank candidate count: %#v", got.RerankCandidatesCount)
			}
			if !sameIntPtr(got.Page, tc.wantPage) {
				t.Fatalf("page = %#v, want %#v", got.Page, tc.wantPage)
			}
			if !sameIntPtr(got.PageSize, tc.wantSize) {
				t.Fatalf("page size = %#v, want %#v", got.PageSize, tc.wantSize)
			}
			if !slices.Equal(got.DatasetIDs, []string{"ds-1"}) {
				t.Fatalf("dataset IDs = %v, want [ds-1]", got.DatasetIDs)
			}
			if !slices.Equal(got.DocumentIDs, []string{"doc-1"}) {
				t.Fatalf("document IDs = %v, want [doc-1]", got.DocumentIDs)
			}
			if got.Question != "alpha" {
				t.Fatalf("question = %q, want alpha", got.Question)
			}
			if probe.searchUser != "user-1" {
				t.Fatalf("search userID = %q, want user-1", probe.searchUser)
			}
			if probe.getCalls != 0 {
				t.Fatalf("GetDataset calls = %d (%v), want none for an empty page", probe.getCalls, probe.getIDs)
			}

			pagination := result.Pagination
			if pagination["page"] != tc.wantJSONPg || pagination["page_size"] != tc.wantJSONPS {
				t.Fatalf("pagination = %#v, want page=%d page_size=%d", pagination, tc.wantJSONPg, tc.wantJSONPS)
			}
			if pagination["total_chunks"] != int64(0) {
				t.Fatalf("total_chunks = %#v, want 0", pagination["total_chunks"])
			}
		})
	}
}

func TestMCPRetrievalRejectsOutOfWindowBeforeAnyDownstreamCall(t *testing.T) {
	cases := []struct {
		name       string
		page       int
		pageSize   int
		datasetIDs []string
	}{
		{name: "one past the boundary", page: 513, pageSize: 1, datasetIDs: []string{"ds-1"}},
		{name: "common overflow", page: 6, pageSize: 100, datasetIDs: []string{"ds-1"}},
		{name: "multiplication overflow", page: math.MaxInt, pageSize: math.MaxInt, datasetIDs: []string{"ds-1"}},
		{name: "no dataset ids", page: 513, pageSize: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probe := &recordingDatasetService{}

			result, err := mcpRetrieval(permission.WithIdentity(t.Context(), "user-1", ""), probe, mcp.RetrievalRequest{
				DatasetIDs: tc.datasetIDs,
				Question:   "alpha",
				Page:       tc.page,
				PageSize:   tc.pageSize,
			})
			if err == nil || !strings.Contains(err.Error(), "exceeds the fixed rerank candidate window") {
				t.Fatalf("unexpected error: %v", err)
			}
			if result != nil {
				t.Fatalf("unexpected result on rejection: %+v", result)
			}
			if probe.listCalls != 0 || probe.searchCalls != 0 || probe.getCalls != 0 {
				t.Fatalf("out-of-window request invoked downstream services: list=%d search=%d get=%d",
					probe.listCalls, probe.searchCalls, probe.getCalls)
			}
		})
	}
}

func TestMCPRetrievalPropagatesSearchError(t *testing.T) {
	isolateKnowledgeCompilePublisher(t)
	sentinel := errors.New("search exploded")
	probe := &recordingDatasetService{searchErr: sentinel}

	result, err := mcpRetrieval(permission.WithIdentity(t.Context(), "user-1", ""), probe, mcp.RetrievalRequest{
		DatasetIDs: []string{"ds-1"},
		Question:   "alpha",
		Page:       1,
		PageSize:   10,
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("error = %v, want the downstream sentinel", err)
	}
	if result != nil {
		t.Fatalf("unexpected result on failure: %+v", result)
	}
	if probe.searchCalls != 1 {
		t.Fatalf("SearchDatasets calls = %d, want 1", probe.searchCalls)
	}
	if probe.getCalls != 0 {
		t.Fatalf("GetDataset calls = %d, want 0 after a search error", probe.getCalls)
	}
	if got := probe.request; got == nil ||
		got.RerankCandidatesCount == nil || *got.RerankCandidatesCount != 512 {
		t.Fatalf("search request not populated before the error: %#v", got)
	}
}

func sameIntPtr(got, want *int) bool {
	if got == nil || want == nil {
		return got == nil && want == nil
	}
	return *got == *want
}

func TestMCPRetrievalExplicitScope(t *testing.T) {
	ctx := permission.WithIdentity(t.Context(), "user-1", "")
	probe := &recordingDatasetService{listRows: []map[string]any{{"id": "ds-1"}, {"id": "ds-2"}}}
	if _, err := mcpRetrievalWithDocs(ctx, probe, nil, mcp.RetrievalRequest{Question: "  ", SearchAll: true}); err == nil {
		t.Fatal("blank question reached search")
	}
	for _, req := range []mcp.RetrievalRequest{
		{}, {DocumentIDs: []string{"doc"}}, {DatasetIDs: []string{}}, {DatasetIDs: []string{"ds-1", " "}},
		{DatasetIDs: []string{}, SearchAll: true}, {DatasetIDs: []string{"ds-1"}, SearchAll: true},
	} {
		req.Question = "q"
		if _, err := mcpRetrievalWithDocs(ctx, probe, nil, req); err == nil {
			t.Errorf("accepted ambiguous scope: %+v", req)
		}
	}
	if probe.searchCalls != 0 || probe.listCalls != 0 || probe.getCalls != 0 {
		t.Fatal("invalid scope reached dataset service")
	}
	if _, err := mcpRetrievalWithDocs(ctx, probe, nil, mcp.RetrievalRequest{Question: "q", SearchAll: true}); err != nil || probe.listCalls != 1 || probe.searchCalls != 1 || !slices.Equal(probe.request.DatasetIDs, []string{"ds-1", "ds-2"}) {
		t.Fatalf("explicit all: %+v %v", probe, err)
	}
	probe.listRows = nil
	if _, err := mcpRetrievalWithDocs(ctx, probe, nil, mcp.RetrievalRequest{Question: "q", SearchAll: true}); err == nil || probe.searchCalls != 1 {
		t.Fatal("empty directory must stop retrieval")
	}
}

func TestMCPRetrievalEnrichesOnlyHits(t *testing.T) {
	for _, compact := range []bool{false, true} {
		ds := &recordingDatasetService{response: &service.SearchDatasetsResponse{Chunks: []map[string]any{{"kb_id": "b"}, {"dataset_id": "b"}, {"dataset_id": "unrequested"}}}}
		out, err := mcpRetrievalWithDocs(permission.WithIdentity(t.Context(), "user", ""), ds, nil, mcp.RetrievalRequest{DatasetIDs: []string{"a", "b", "c"}, Question: "q", Compact: compact})
		if err != nil || !slices.Equal(ds.getIDs, []string{"b"}) || out.Chunks[0]["dataset_name"] != "dataset-b" || out.QueryInfo["dataset_count"] != 3 {
			t.Fatalf("compact=%v lookups=%v result=%+v err=%v", compact, ds.getIDs, out, err)
		}
	}
}

func TestMCPRetrievalKnownIDsSkipDirectoryListing(t *testing.T) {
	probe := &recordingDatasetService{}
	ctx := permission.WithIdentity(t.Context(), "alice", "")
	result, err := mcpRetrievalWithDocs(ctx, probe, nil, mcp.RetrievalRequest{Question: "对比两个库", DatasetIDs: []string{"a", "b", "a"}, Compact: true})
	if err != nil || probe.listCalls != 0 || probe.searchCalls != 1 || !slices.Equal(probe.request.DatasetIDs, []string{"a", "b"}) || result.QueryInfo["dataset_count"] != 2 {
		t.Fatalf("direct joint retrieval: %+v %v", probe, err)
	}
}

func TestMCPRetrievalRankingModes(t *testing.T) {
	for _, tc := range []struct {
		ids              []string
		weight           float64
		rerank           string
		boost, diversify bool
	}{
		{[]string{"a"}, .3, "", true, false},
		{[]string{"a", "a"}, .3, "", true, false},
		{[]string{"a", "b"}, .3, "", false, true},
		{[]string{"a", "b"}, 1, "", false, false},
		{[]string{"a"}, .3, "custom", false, false},
	} {
		ds := &recordingDatasetService{}
		req := mcp.RetrievalRequest{Question: "travel", DatasetIDs: tc.ids, VectorSimilarityWeight: tc.weight, RerankID: tc.rerank}
		_, err := mcpRetrievalWithDocs(permission.WithIdentity(t.Context(), "u", ""), ds, nil, req)
		if err != nil || ds.request.BoostEvidence != tc.boost || ds.request.DiversifyDatasets != tc.diversify {
			t.Fatalf("%+v: unexpected ranking mode %+v (%v)", tc, ds.request, err)
		}
	}
}

func TestMCPRetrievalForwardsMetadataCondition(t *testing.T) {
	t.Run("omitted stays nil", func(t *testing.T) {
		ds := &recordingDatasetService{}
		_, err := mcpRetrievalWithDocs(permission.WithIdentity(t.Context(), "u", ""), ds, nil, mcp.RetrievalRequest{
			DatasetIDs: []string{"ds-1"},
			Question:   "travel",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if ds.request.MetadataCondition != nil {
			t.Fatalf("expected nil MetadataCondition, got %#v", ds.request.MetadataCondition)
		}
	})

	t.Run("defaults logic to and and preserves SearchDatasets map shape", func(t *testing.T) {
		ds := &recordingDatasetService{}
		_, err := mcpRetrievalWithDocs(permission.WithIdentity(t.Context(), "u", ""), ds, nil, mcp.RetrievalRequest{
			DatasetIDs: []string{"ds-1"},
			Question:   "travel",
			MetadataCondition: &mcp.MetadataCondition{
				Conditions: []mcp.MetadataFilterEntry{
					{Name: " department ", ComparisonOperator: "=", Value: "finance"},
					{Name: "year", ComparisonOperator: ">=", Value: 2025},
					{Name: "archived", ComparisonOperator: "empty", Value: "ignored"},
				},
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		mc := ds.request.MetadataCondition
		if mc == nil {
			t.Fatal("expected MetadataCondition to be forwarded")
		}
		if mc["logic"] != "and" {
			t.Fatalf("logic = %#v, want \"and\"", mc["logic"])
		}
		// DatasetService.SearchDatasets asserts []interface{} and map[string]interface{}.
		rawConds, ok := mc["conditions"].([]interface{})
		if !ok || len(rawConds) != 3 {
			t.Fatalf("conditions = %#v, want []interface{} of len 3", mc["conditions"])
		}
		c0, ok := rawConds[0].(map[string]interface{})
		if !ok || c0["name"] != "department" || c0["comparison_operator"] != "=" || c0["value"] != "finance" {
			t.Fatalf("unexpected condition[0]: %#v", rawConds[0])
		}
		c2, ok := rawConds[2].(map[string]interface{})
		if !ok || c2["name"] != "archived" || c2["comparison_operator"] != "empty" {
			t.Fatalf("unexpected condition[2]: %#v", rawConds[2])
		}
		if _, hasVal := c2["value"]; hasVal {
			t.Fatalf("empty operator must not forward value: %#v", c2)
		}

		parsed := common.ParseAndConvert(mc)
		if parsed == nil || parsed.Logic != "and" || len(parsed.Conditions) != 3 {
			t.Fatalf("ParseAndConvert failed to decode forwarded condition: %#v", parsed)
		}
		if parsed.Conditions[1].Operator != "≥" || parsed.Conditions[1].Value != 2025 {
			t.Fatalf("unexpected normalized condition[1]: %+v", parsed.Conditions[1])
		}
	})

	t.Run("preserves explicit or logic", func(t *testing.T) {
		ds := &recordingDatasetService{}
		_, err := mcpRetrievalWithDocs(permission.WithIdentity(t.Context(), "u", ""), ds, nil, mcp.RetrievalRequest{
			DatasetIDs: []string{"ds-1"},
			Question:   "travel",
			MetadataCondition: &mcp.MetadataCondition{
				Logic: "OR",
				Conditions: []mcp.MetadataFilterEntry{
					{Name: "tags", ComparisonOperator: "in", Value: []any{"a", "b"}},
				},
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if ds.request.MetadataCondition["logic"] != "or" {
			t.Fatalf("logic = %#v, want \"or\"", ds.request.MetadataCondition["logic"])
		}
	})
}

func TestMCPRetrievalRejectsInvalidMetadataConditionBeforeDownstreamCall(t *testing.T) {
	cases := []struct {
		name string
		mc   *mcp.MetadataCondition
		want string
	}{
		{
			name: "invalid logic",
			mc: &mcp.MetadataCondition{
				Logic:      "xor",
				Conditions: []mcp.MetadataFilterEntry{{Name: "author", ComparisonOperator: "=", Value: "alice"}},
			},
			want: `metadata_condition.logic must be "and" or "or"`,
		},
		{
			name: "empty conditions",
			mc:   &mcp.MetadataCondition{Logic: "and"},
			want: "metadata_condition.conditions must not be empty",
		},
		{
			name: "blank condition name",
			mc: &mcp.MetadataCondition{
				Conditions: []mcp.MetadataFilterEntry{{Name: "  ", ComparisonOperator: "=", Value: "alice"}},
			},
			want: "name must not be empty",
		},
		{
			name: "blank operator",
			mc: &mcp.MetadataCondition{
				Conditions: []mcp.MetadataFilterEntry{{Name: "author", ComparisonOperator: " ", Value: "alice"}},
			},
			want: "comparison_operator must not be empty",
		},
		{
			name: "unsupported operator",
			mc: &mcp.MetadataCondition{
				Conditions: []mcp.MetadataFilterEntry{{Name: "author", ComparisonOperator: "regex", Value: ".*"}},
			},
			want: "is not supported",
		},
		{
			name: "missing value for non-empty operator",
			mc: &mcp.MetadataCondition{
				Conditions: []mcp.MetadataFilterEntry{{Name: "author", ComparisonOperator: "="}},
			},
			want: "value is required",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ds := &recordingDatasetService{}
			out, err := mcpRetrievalWithDocs(permission.WithIdentity(t.Context(), "u", ""), ds, nil, mcp.RetrievalRequest{
				DatasetIDs:        []string{"ds-1"},
				Question:          "travel",
				MetadataCondition: tc.mc,
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want substring %q", err, tc.want)
			}
			if out != nil {
				t.Fatalf("expected nil output on error, got %+v", out)
			}
			if ds.listCalls != 0 || ds.searchCalls != 0 || ds.getCalls != 0 {
				t.Fatalf("invalid metadata_condition reached downstream services: list=%d search=%d get=%d",
					ds.listCalls, ds.searchCalls, ds.getCalls)
			}
		})
	}
}
