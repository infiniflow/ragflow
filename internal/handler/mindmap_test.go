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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/service/chunk"
	"ragflow/internal/testutil"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestMindMapRetrievalRequestIncludesCrossLanguages(t *testing.T) {
	t.Run("with search id keeps search id and omits forged cross-language override", func(t *testing.T) {
		req := mindMapRetrievalRequest("query", []string{"kb"}, "app", map[string]any{
			"cross_languages": []any{"English", "German"},
		})
		if req.SearchID == nil || *req.SearchID != "app" {
			t.Fatalf("SearchID = %v, want %q", req.SearchID, "app")
		}
		if len(req.CrossLanguages) != 0 {
			t.Fatalf("CrossLanguages = %v, want empty when SearchID is present", req.CrossLanguages)
		}
	})

	t.Run("without search id preserves inline search_config cross_languages", func(t *testing.T) {
		req := mindMapRetrievalRequest("query", []string{"kb"}, "", map[string]any{
			"cross_languages": []any{" English ", "German"},
		})
		if req.SearchID != nil {
			t.Fatalf("SearchID = %v, want nil", req.SearchID)
		}
		if !slices.Equal(req.CrossLanguages, []string{"English", "German"}) {
			t.Fatalf("unexpected retrieval languages: %v", req.CrossLanguages)
		}
	})
}

func TestMindMapRetrievalRequestConfigSnapshotConsistency(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger:         testutil.NewDBLogger(),
		TranslateError: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(
		&entity.UserTenant{},
		&entity.Knowledgebase{},
		&entity.Document{},
		&entity.Search{},
		&entity.TenantModelProvider{},
		&entity.TenantModelInstance{},
		&entity.TenantModel{},
	); err != nil {
		t.Fatal(err)
	}
	origDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = origDB })

	if err := testsupport.PrepareEnterprisePermissionFixture(db, "team", "team"); err != nil {
		t.Fatal(err)
	}
	status := string(entity.StatusValid)
	var callsA, callsB atomic.Int32
	promptsB := make(chan string, 4)
	srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callsA.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"A"}}]}`)
	}))
	defer srvA.Close()
	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callsB.Add(1)
		var body struct {
			Messages []struct{ Content string }
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Messages) == 2 {
			promptsB <- body.Messages[1].Content
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"B"}}]}`)
	}))
	defer srvB.Close()

	docName := "doc.txt"
	app := &entity.Search{ID: "mm-app", TenantID: "team", UserID: "team", CreatedBy: "team", Status: &status,
		SearchConfig: entity.JSONMap{"chat_id": "model-a", "cross_languages": []any{"English"}}}
	for _, row := range []any{
		&entity.UserTenant{ID: "ut-team", UserID: "team", TenantID: "team", Role: "owner", InvitedBy: "team", Status: &status},
		&entity.Knowledgebase{ID: "kb", TenantID: "team", UserID: "team", CreatedBy: "team", EmbdID: "missing-embd", Permission: string(entity.TenantPermissionTeam), Status: &status},
		&entity.Document{ID: "doc", KbID: "kb", CreatedBy: "team", Name: &docName, ParserConfig: entity.JSONMap{}, Status: &status},
		app,
		&entity.TenantModelProvider{ID: "prov", UserID: "team", TenantID: "team", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "inst-a", ProviderID: "prov", InstanceName: "a", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, srvA.URL)},
		&entity.TenantModelInstance{ID: "inst-b", ProviderID: "prov", InstanceName: "b", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, srvB.URL)},
		&entity.TenantModel{ID: "model-a", ProviderID: "prov", InstanceID: "inst-a", ModelName: "ma", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-b", ProviderID: "prov", InstanceID: "inst-b", ModelName: "mb", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx := permission.WithIdentity(t.Context(), "team", "team")

	// Build mindmap retrieval request while config is English + model A.
	req := mindMapRetrievalRequest("example", []string{"kb"}, app.ID, map[string]any{
		"chat_id":         "model-a",
		"cross_languages": []any{"English"},
	})
	// Update SQLite to German + model B before calling real RetrievalTest.
	if err := db.Model(&entity.Search{}).Where("id = ?", app.ID).
		Update("search_config", entity.JSONMap{"chat_id": "model-b", "cross_languages": []any{"German"}}).Error; err != nil {
		t.Fatal(err)
	}
	_, err = chunk.NewChunkService().RetrievalTest(ctx, req)
	if err == nil || !strings.Contains(err.Error(), "failed to get embedding model") {
		t.Fatalf("unexpected retrieval error: %v", err)
	}
	if got := callsA.Load(); got != 0 {
		t.Errorf("model A calls = %d, want 0", got)
	}
	if got := callsB.Load(); got != 1 {
		t.Fatalf("model B calls = %d, want 1", got)
	}
	prompt := strings.ReplaceAll(<-promptsB, "\r\n", "\n")
	if !strings.Contains(prompt, "example\n===\nGerman\n") {
		t.Errorf("model B prompt = %q, want German", prompt)
	}

	// Build request again while config has German, then clear languages before retrieval.
	callsA.Store(0)
	callsB.Store(0)
	reqCleared := mindMapRetrievalRequest("example", []string{"kb"}, app.ID, map[string]any{
		"chat_id":         "model-a",
		"cross_languages": []any{"English"},
	})
	if err := db.Model(&entity.Search{}).Where("id = ?", app.ID).
		Update("search_config", entity.JSONMap{"chat_id": "model-b", "cross_languages": []any{}}).Error; err != nil {
		t.Fatal(err)
	}
	_, err = chunk.NewChunkService().RetrievalTest(ctx, reqCleared)
	if err == nil || !strings.Contains(err.Error(), "failed to get embedding model") {
		t.Fatalf("unexpected retrieval error: %v", err)
	}
	if got := callsA.Load(); got != 0 || callsB.Load() != 0 {
		t.Errorf("calls after clearing languages: A=%d B=%d, want 0/0", callsA.Load(), callsB.Load())
	}
}

func TestCollectMindMapStream(t *testing.T) {
	t.Run("joins successful chunks", func(t *testing.T) {
		chunks := make(chan string, 2)
		chunks <- "# Title"
		chunks <- "\n## Section"
		close(chunks)
		streamErrs := make(chan error)
		close(streamErrs)

		got, err := collectMindMapStream(t.Context(), chunks, streamErrs)
		if err != nil {
			t.Fatalf("collect stream: %v", err)
		}
		if got != "# Title\n## Section" {
			t.Fatalf("unexpected stream content: %q", got)
		}
	})

	t.Run("returns asynchronous provider error after partial output", func(t *testing.T) {
		providerErr := errors.New("provider stream failed")
		chunks := make(chan string, 1)
		chunks <- "# Partial"
		close(chunks)
		streamErrs := make(chan error, 1)
		streamErrs <- providerErr
		close(streamErrs)

		_, err := collectMindMapStream(t.Context(), chunks, streamErrs)
		if !errors.Is(err, providerErr) {
			t.Fatalf("expected provider error, got %v", err)
		}
	})

	t.Run("returns canceled context after channels close", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		chunks := make(chan string)
		close(chunks)
		streamErrs := make(chan error)
		close(streamErrs)

		_, err := collectMindMapStream(ctx, chunks, streamErrs)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context cancellation, got %v", err)
		}
	})
}

// The mind map contract: when there is nothing to map, the backend returns an
// honest empty tree (root with no children) and the frontend renders an empty
// state. No synthetic nodes are fabricated.
func TestParseMindMapMarkdownEmpty(t *testing.T) {
	t.Run("prose without headings or list items yields an empty tree", func(t *testing.T) {
		node := parseMindMapMarkdown("I cannot summarize this text right now.")
		if node.ID != "root" || len(node.Children) != 0 {
			t.Fatalf("expected root-only tree, got %+v", node)
		}
	})

	t.Run("think-only answer yields an empty tree", func(t *testing.T) {
		node := parseMindMapMarkdown("<think>reasoning without any outline</think>")
		if node.ID != "root" || len(node.Children) != 0 {
			t.Fatalf("expected root-only tree, got %+v", node)
		}
	})

	t.Run("blank answer yields an empty tree", func(t *testing.T) {
		node := parseMindMapMarkdown("  \n\n")
		if node.ID != "root" || len(node.Children) != 0 {
			t.Fatalf("expected root-only tree, got %+v", node)
		}
	})
}

func TestParseMindMapMarkdownTree(t *testing.T) {
	t.Run("headings and nested lists build a real tree", func(t *testing.T) {
		node := parseMindMapMarkdown("# Title\n## Section A\n- point 1\n  - point 1.1\n## Section B\n")
		if node.ID != "Title" {
			t.Fatalf("expected single top heading as root, got %+v", node)
		}
		if len(node.Children) != 2 {
			t.Fatalf("expected 2 sections, got %+v", node.Children)
		}
		sectionA := node.Children[0]
		if sectionA.ID != "Section A" || len(sectionA.Children) != 1 {
			t.Fatalf("unexpected Section A: %+v", sectionA)
		}
		point := sectionA.Children[0]
		if point.ID != "point 1" || len(point.Children) != 1 || point.Children[0].ID != "point 1.1" {
			t.Fatalf("unexpected nested list parse: %+v", point)
		}
	})

	t.Run("multiple top headings keep an explicit root with children", func(t *testing.T) {
		node := parseMindMapMarkdown("# Alpha\n# Beta\n")
		if node.ID != "root" || len(node.Children) != 2 {
			t.Fatalf("expected root with 2 children, got %+v", node)
		}
	})
}
