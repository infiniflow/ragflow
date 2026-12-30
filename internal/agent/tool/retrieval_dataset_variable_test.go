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

package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/permission"
	"ragflow/internal/service/nlp"

	einotool "github.com/cloudwego/eino/components/tool"
	"gorm.io/gorm"
)

var errSearchBoundary = errors.New("search boundary")

// searchBoundary records the datasets that passed lookup and permission checks,
// then stops the search before it needs a model or a document engine.
type searchBoundary struct {
	retrievalEnhancer
	datasetIDs []string
}

func (b *searchBoundary) FilterDocuments(
	_ context.Context, _ map[string]any, _, _ string, _ *modelModule.ChatModel, _, kbIDs []string,
) ([]string, error) {
	b.datasetIDs = kbIDs
	return nil, errSearchBoundary
}

// setupRetrievalDB makes dao.DB a database with two datasets that share an
// embedding model.
func setupRetrievalDB(t *testing.T) (*gorm.DB, []string) {
	t.Helper()
	db, ids := setupRetrievalBatchDB(t, 2)
	if err := db.Model(&entity.Knowledgebase{}).Where("1 = 1").Update("embd_id", "model@Builtin").Error; err != nil {
		t.Fatalf("share one embedding model: %v", err)
	}
	previousDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previousDB })
	return db, ids
}

// registerNLPRetrievalAdapter makes the tool search through an adapter whose
// embedding model lookup returns embedErr.
func registerNLPRetrievalAdapter(t *testing.T, enhancer retrievalEnhancer, embedErr error) {
	t.Helper()
	previous := GetRetrievalService()
	SetRetrievalService(&NLPRetrievalAdapter{
		svc:   &nlp.RetrievalService{},
		kbDAO: dao.NewKnowledgebaseDAO(),
		modelConstructors: RetrievalModelConstructors{
			Embedding: func(context.Context, *entity.Knowledgebase) (*modelModule.EmbeddingModel, error) {
				return nil, embedErr
			},
		},
		enhancer: enhancer,
	})
	t.Cleanup(func() { SetRetrievalService(previous) })
}

// datasetSearch runs the Retrieval tool where some datasets are named like the
// variables of the run.
type datasetSearch struct {
	db       *gorm.DB
	ids      []string
	boundary *searchBoundary
}

func newDatasetSearch(t *testing.T) *datasetSearch {
	t.Helper()
	db, ids := setupRetrievalDB(t)
	valid := string(entity.StatusValid)
	for _, kb := range []entity.Knowledgebase{
		{ID: "id-of-item", Name: "item", TenantID: "owner", CreatedBy: "owner"},
		{ID: "id-of-index", Name: "index", TenantID: "owner", CreatedBy: "owner"},
		{ID: "id-of-env.archive", Name: "env.archive", TenantID: "owner", CreatedBy: "owner"},
		{ID: "id-of-sys.archive", Name: "sys.archive", TenantID: "owner", CreatedBy: "owner"},
		{ID: "id-of-begin@kb", Name: "begin@kb", TenantID: "owner", CreatedBy: "owner"},
		{ID: "id-of-stranger", Name: "env.list", TenantID: "stranger", CreatedBy: "stranger"},
	} {
		kb.EmbdID, kb.Permission, kb.Status = "model@Builtin", string(entity.TenantPermissionMe), &valid
		if err := db.Create(&kb).Error; err != nil {
			t.Fatalf("create dataset %s: %v", kb.Name, err)
		}
	}
	boundary := &searchBoundary{}
	registerNLPRetrievalAdapter(t, boundary, nil)
	return &datasetSearch{db: db, ids: ids, boundary: boundary}
}

// run returns the datasets searched for a selection that comes from the tool's
// configuration or from the model's call.
func (s *datasetSearch) run(t *testing.T, ctx context.Context, source string, selected ...any) ([]string, error) {
	t.Helper()
	state := runtime.NewCanvasState("run-1", "session-1")
	state.Sys["user_id"] = "owner"
	state.Sys["tenant_id"] = "owner"
	state.Sys["query"] = s.ids[0]
	state.Env["list"] = []any{s.ids[0], s.ids[1]}
	state.Env["strings"] = []string{s.ids[1], s.ids[0]}
	state.Env["name"] = "INDEX"
	state.Env["blank"] = ""
	state.Env["archive"] = s.ids[1]
	state.Env["foreign"] = "id-of-stranger"
	state.SetVar("begin", "kb", s.ids[1])
	state.SetGlobal("__item__", s.ids[1])
	config := map[string]any{"meta_data_filter": map[string]any{"method": "manual"}}
	arguments := map[string]any{"query": "vacation policy"}
	if source == "model" {
		arguments["dataset_ids"] = selected
	} else {
		config["dataset_ids"] = selected
	}
	built, err := buildRetrievalTool(config)
	if err != nil {
		t.Fatalf("buildRetrievalTool: %v", err)
	}
	argumentsJSON, err := json.Marshal(arguments)
	if err != nil {
		t.Fatalf("marshal arguments: %v", err)
	}
	s.boundary.datasetIDs = nil
	ctx = permission.WithIdentity(runtime.WithState(ctx, state), "owner", "owner")
	_, err = built.(einotool.InvokableTool).InvokableRun(ctx, string(argumentsJSON))
	if errors.Is(err, errSearchBoundary) {
		err = nil
	}
	return s.boundary.datasetIDs, err
}

// An Agent's Retrieval tool accepts dataset names, so a name that looks like a
// variable keeps selecting that dataset.
func TestRetrievalTool_DatasetNamesAndVariables(t *testing.T) {
	search := newDatasetSearch(t)
	ids := search.ids
	for _, tc := range []struct {
		selected []any
		want     []string
	}{
		{[]any{"item"}, []string{"id-of-item"}},
		{[]any{"index"}, []string{"id-of-index"}},
		{[]any{"env.archive"}, []string{"id-of-env.archive"}},
		{[]any{"sys.archive"}, []string{"id-of-sys.archive"}},
		{[]any{"Env.Archive"}, []string{"id-of-env.archive"}},
		// The search ignores whitespace around a name, so the name lookup must too.
		{[]any{"env.archive "}, []string{"id-of-env.archive"}},
		{[]any{ids[0], "sys.archive\t\n"}, []string{ids[0], "id-of-sys.archive"}},
		{[]any{ids[0], ids[1], ids[0]}, []string{ids[0], ids[1], ids[0]}},
		{[]any{"sys.query"}, []string{ids[0]}},
		{[]any{"env.list"}, []string{ids[0], ids[1]}},
		{[]any{"env.strings"}, []string{ids[1], ids[0]}},
		{[]any{"env.name"}, []string{"id-of-index"}},
		// An entry with an @ is always a variable, even if a dataset has that name.
		{[]any{"begin@kb"}, []string{ids[1]}},
		{[]any{ids[1], "sys.query", "env.blank"}, []string{ids[1], ids[0]}},
	} {
		for _, source := range []string{"config", "model"} {
			t.Run(fmt.Sprintf("%s %q", source, tc.selected), func(t *testing.T) {
				got, err := search.run(t, t.Context(), source, tc.selected...)
				if err != nil || !slices.Equal(got, tc.want) {
					t.Fatalf("searched datasets = %v, %v; want %v", got, err, tc.want)
				}
			})
		}
	}
}

func TestRetrievalTool_DatasetSelectionErrors(t *testing.T) {
	search := newDatasetSearch(t)
	for selected, want := range map[string]string{
		"env.blank":     "dataset_ids is required",
		"env.unset":     `dataset variable "env.unset" is empty`,
		"begin@missing": `dataset variable "begin@missing" is empty`,
		"missing":       `dataset "missing" was not found`,
	} {
		t.Run(selected, func(t *testing.T) {
			if got, err := search.run(t, t.Context(), "config", selected); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("searched datasets = %v, %v; want error %q", got, err, want)
			}
		})
	}
	t.Run("dataset of another tenant", func(t *testing.T) {
		if got, err := search.run(t, t.Context(), "config", "env.foreign"); err == nil || got != nil {
			t.Fatalf("searched datasets = %v, %v; want a permission error", got, err)
		}
	})
	t.Run("failed lookup", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := search.run(t, ctx, "config", "env.unset"); !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want the lookup error", err)
		}
	})
}

func TestRetrievalTool_DatasetIterationItem(t *testing.T) {
	search := newDatasetSearch(t)
	if err := search.db.Delete(&entity.Knowledgebase{}, "id = ?", "id-of-item").Error; err != nil {
		t.Fatalf("delete the dataset named item: %v", err)
	}
	want := []string{search.ids[1]}
	for _, source := range []string{"config", "model"} {
		if got, err := search.run(t, t.Context(), source, "item"); err != nil || !slices.Equal(got, want) {
			t.Fatalf("searched datasets from %s = %v, %v; want %v", source, got, err, want)
		}
	}
}

// The error of a tool call is shown in the chat, so it must name the selection
// entry that the model or the user wrote, not what a variable holds.
func TestRetrievalTool_ErrorsNameSelectionEntries(t *testing.T) {
	_, ids := setupRetrievalDB(t)

	errModel := errors.New("no such model")
	for _, tc := range []struct {
		name     string
		value    any
		embedErr error
		want     string
		cause    error
	}{
		{"unknown dataset", "hidden", nil, `retrieval: dataset "%s" was not found`, nil},
		{"unknown dataset in a list", []any{ids[0], "hidden"}, nil, `retrieval: dataset "%s" was not found`, nil},
		{"embedding model", ids[0], errModel, "retrieval: resolve embedding model for dataset %s: no such model", errModel},
		{"search by ID", ids[0], nil, "retrieval: filter documents: table chunks_%s: search boundary", errSearchBoundary},
		{"search by name", "RETRIEVAL-KB-01", nil, "retrieval: filter documents: table chunks_%s: search boundary", errSearchBoundary},
	} {
		registerNLPRetrievalAdapter(t, missingTable{}, tc.embedErr)
		state := runtime.NewCanvasState("run-1", "session-1")
		state.Sys["user_id"], state.Sys["tenant_id"] = "owner", "owner"
		state.Sys["kb"], state.Env["kb"] = tc.value, tc.value
		state.SetVar("begin", "kb", tc.value)
		state.SetGlobal("__item__", tc.value)
		ctx := permission.WithIdentity(runtime.WithState(t.Context(), state), "owner", "owner")

		for _, entry := range []string{"env.kb", "sys.kb", "item", "begin@kb"} {
			t.Run(tc.name+" from "+entry, func(t *testing.T) {
				built, err := buildRetrievalTool(map[string]any{"meta_data_filter": map[string]any{"method": "manual"}})
				if err != nil {
					t.Fatalf("buildRetrievalTool: %v", err)
				}
				output, err := built.(einotool.InvokableTool).InvokableRun(ctx, fmt.Sprintf(`{"query":"vacation policy","dataset_ids":[%q]}`, entry))
				if want := fmt.Sprintf(tc.want, entry); err == nil || err.Error() != want {
					t.Fatalf("error = %v, want %s", err, want)
				}
				if tc.cause != nil && !errors.Is(err, tc.cause) {
					t.Fatalf("error %v lost its cause", err)
				}
				var result retrievalResult
				if jsonErr := json.Unmarshal([]byte(output), &result); jsonErr != nil || result.Error != err.Error() {
					t.Fatalf("output = %s, want the same error", output)
				}
			})
		}
	}
}

// missingTable fails like a document engine whose tables are named by dataset.
type missingTable struct{ retrievalEnhancer }

func (missingTable) FilterDocuments(
	_ context.Context, _ map[string]any, _, _ string, _ *modelModule.ChatModel, _, kbIDs []string,
) ([]string, error) {
	return nil, fmt.Errorf("table chunks_%s: %w", kbIDs[0], errSearchBoundary)
}

// Switching a tool from datasets to memories keeps its dataset selection, which
// must not affect the memory search.
func TestRetrievalTool_MemoryIgnoresDatasetVariables(t *testing.T) {
	previous := GetMemoryRetrievalService()
	SetMemoryRetrievalService(staticRetrievalService{})
	t.Cleanup(func() { SetMemoryRetrievalService(previous) })
	ctx := runtime.WithState(t.Context(), runtime.NewCanvasState("run-1", "session-1"))

	for _, selected := range []string{"begin@missing", "env.unset", "item"} {
		rt := NewRetrievalToolWithDefaults(retrievalArgs{
			RetrievalFrom: "memory", MemoryIDs: []string{"memory-1"}, DatasetIDs: []string{selected},
		})
		if _, err := rt.InvokableRun(ctx, `{"query":"remember this"}`); err != nil {
			t.Fatalf("InvokableRun with %s: %v", selected, err)
		}
	}
}
