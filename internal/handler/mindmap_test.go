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
	"slices"
	"strings"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/service/chunk"
	"ragflow/internal/testutil/searchtest"
)

func TestMindMapRetrievalRequestIncludesCrossLanguages(t *testing.T) {
	cfg := map[string]any{"cross_languages": []any{" English ", "German"}}
	req := mindMapRetrievalRequest("query", nil, "", cfg)
	if req.SearchID != nil || !slices.Equal(req.CrossLanguages, []string{"English", "German"}) {
		t.Fatalf("inline languages: %+v", req)
	}
	req = mindMapRetrievalRequest("query", nil, " app ", cfg)
	if req.SearchID == nil || *req.SearchID != "app" || len(req.CrossLanguages) != 0 {
		t.Fatalf("saved languages became an override: %+v", req)
	}
}

func TestMindMapRetrievalRequestConfigSnapshotConsistency(t *testing.T) {
	db := setupSearchHandlerTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.Document{}); err != nil {
		t.Fatal(err)
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "team", "team"); err != nil {
		t.Fatal(err)
	}
	status := string(entity.StatusValid)
	name := "doc.txt"
	for _, row := range []any{
		&entity.UserTenant{ID: "ut-team", UserID: "team", TenantID: "team", Role: "owner", InvitedBy: "team", Status: &status},
		&entity.Knowledgebase{ID: "kb", TenantID: "team", UserID: "team", CreatedBy: "team", EmbdID: "missing", Permission: "team", Status: &status},
		&entity.Document{ID: "doc", KbID: "kb", CreatedBy: "team", Name: &name, ParserConfig: entity.JSONMap{}, Status: &status},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	f := searchtest.New(t, db, "team", "team")
	ctx := permission.WithIdentity(t.Context(), "team", "team")
	for _, languages := range [][]string{{"German"}, {}} {
		f.Save(t, "translator", []string{"English"})
		req := mindMapRetrievalRequest(searchtest.Query, []string{"kb"}, "app", map[string]any{"chat_id": "translator", "cross_languages": []string{"English"}})
		f.Save(t, "second", languages)
		_, err := chunk.NewChunkService().RetrievalTest(ctx, req)
		if err == nil || !strings.Contains(err.Error(), "failed to get embedding model") {
			t.Fatalf("retrieval: %v", err)
		}
		if len(languages) == 0 {
			f.Check(t, "", "")
		} else {
			f.Check(t, "German", "", "team/second")
		}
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
