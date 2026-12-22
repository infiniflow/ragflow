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

//go:build integration

package knowledge_compile

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"ragflow/internal/engine"
	"ragflow/internal/entity"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/service/datasetartifact"
	"ragflow/internal/service/nav"
	"ragflow/internal/service/wikisearch"
	"ragflow/internal/tokenizer"
)

// A successful partial write of a legacy page should make both its title and
// body searchable, including the text the caller did not change.
func testLegacyWikiPartialWrites(t *testing.T, docEngine engine.DocEngine, db *gorm.DB, tenant string) {
	t.Helper()
	ctx := t.Context()
	const title = "Starbridge Research Centre"
	const body = "Underwater temperature sensors are calibrated."
	const newTitle = "Volcanic Observatory"
	const newBody = "Basalt samples were catalogued."
	for _, name := range []string{"title_only", "body_only", "links_only", "partial_restore", "unlink_only", "unlink_body"} {
		t.Run(name, func(t *testing.T) {
			kb := "legacy-" + name
			index := "ragflow_" + tenant
			language := "English"
			if err := db.Create(&entity.Knowledgebase{ID: kb, TenantID: tenant, Name: kb, Language: &language}).Error; err != nil {
				t.Fatal(err)
			}
			originalBody := body
			if name == "unlink_body" {
				originalBody += " [Related topic](artifact/" + kb + "/entity/obsolete)"
			}
			product := kccommon.Product{Variant: kccommon.VariantWiki, Content: originalBody, Meta: map[string]any{
				"kind": "page", "slug": "starbridge", "page_type": "entity", "title": title,
				"source_doc_ids": []string{"source-doc"}, "source_chunk_ids": []string{"source-chunk"},
				"outlinks": []string{"entity/obsolete"},
			}}
			// Seed a historical row exactly as the old merge writer did: no token columns.
			row := mergedChunkMap(tenant, kb, "legacy", "legacy", time.Now(), product)
			id := row["id"].(string)
			if _, err := docEngine.InsertChunks(ctx, []map[string]interface{}{row}, index, kb, language); err != nil {
				t.Fatal(err)
			}
			artifacts := datasetartifact.NewWithEngine(docEngine)
			writer := engineWriter{eng: docEngine, db: db}
			wantTitle, wantBody := title, originalBody
			switch name {
			case "title_only":
				wantTitle = newTitle
				if _, err := artifacts.UpdateWikiPage(ctx, tenant, kb, "entity", "starbridge", "", newTitle, nil); err != nil {
					t.Fatal(err)
				}
			case "body_only":
				wantBody = newBody
				if _, err := artifacts.UpdateWikiPage(ctx, tenant, kb, "entity", "starbridge", newBody, "", nil); err != nil {
					t.Fatal(err)
				}
			case "links_only":
				if _, err := artifacts.UpdateWikiPage(ctx, tenant, kb, "entity", "starbridge", "", "", []string{"entity/other"}); err != nil {
					t.Fatal(err)
				}
			case "partial_restore":
				wantBody = newBody
				if _, err := artifacts.RestoreWikiPage(ctx, tenant, kb, datasetartifact.WikiPageIdentity{PageType: "entity", Slug: "starbridge"}, id, map[string]interface{}{"content_with_weight": newBody}, nil); err != nil {
					t.Fatal(err)
				}
			case "unlink_only", "unlink_body":
				if name == "unlink_body" {
					wantBody = body + " Related topic"
				}
				if err := writer.removeMergedWikiLinksToPages(ctx, tenant, kb, []kccommon.Product{{Meta: map[string]any{"slug": "entity/obsolete"}}}); err != nil {
					t.Fatal(err)
				}
			}
			raw, err := docEngine.GetChunk(ctx, index, id, []string{kb})
			if err != nil {
				t.Fatal(err)
			}
			stored, ok := raw.(map[string]interface{})
			if !ok {
				t.Fatalf("missing page: %#v", raw)
			}
			if stored["title_kwd"] != wantTitle || stored["content_with_weight"] != wantBody ||
				!reflect.DeepEqual(kccommon.MetaStringSlice(stored, "source_doc_ids"), []string{"source-doc"}) ||
				!reflect.DeepEqual(kccommon.MetaStringSlice(stored, "source_chunk_ids"), []string{"source-chunk"}) {
				t.Fatalf("page content or provenance changed: %#v", stored)
			}
			tok := tokenizer.New(language)
			for _, pair := range []struct{ text, coarse, fine string }{
				{wantTitle, "title_tks", "title_sm_tks"}, {wantBody, "content_ltks", "content_sm_ltks"},
			} {
				coarse, err := tok.Tokenize(pair.text)
				if err != nil {
					t.Fatal(err)
				}
				fine, err := tok.FineGrainedTokenize(coarse)
				if err != nil {
					t.Fatal(err)
				}
				if stored[pair.coarse] != coarse || stored[pair.fine] != fine {
					t.Errorf("legacy fields %s=%#v and %s=%#v, want %q and %q", pair.coarse, stored[pair.coarse], pair.fine, stored[pair.fine], coarse, fine)
				}
			}
			bodyQuery := "temperature sensors"
			if wantBody == newBody {
				bodyQuery = "Basalt samples"
			}
			svc := wikisearch.NewEngineService(docEngine)
			for _, query := range []string{wantTitle, bodyQuery} {
				result, err := svc.QueryPages(ctx, tenant, []string{kb}, query, "", 10)
				if err != nil || len(result.Chunks) != 1 || result.Chunks[0]["chunk_id"] != id {
					t.Errorf("legacy page query %q: %#v, %v", query, result, err)
				}
			}
		})
	}
}

// Legacy rows may be the only record of a document's page identity. Recover
// that baseline before deleting rows so an interrupted cleanup can be retried.
func testLegacyWikiBacklinkRetry(t *testing.T, docEngine engine.DocEngine, tenant string) {
	t.Helper()
	ctx := t.Context()
	kb := "legacy-retry"
	index := "ragflow_" + tenant
	body := "See [Ocean Lab](artifact/" + kb + "/entity/ocean-lab)."
	a := kccommon.Product{Variant: kccommon.VariantWiki, Content: body, Meta: map[string]any{
		"kind": "page", "page_type": "entity", "slug": "overview", "title": "Overview",
		"outlinks": []string{"entity/ocean-lab"}, "source_doc_ids": []string{"doc-a"}, "source_chunk_ids": []string{"chunk-a"},
	}}
	b := kccommon.Product{Variant: kccommon.VariantWiki, Content: "Ocean research laboratory.", Meta: map[string]any{
		"kind": "page", "page_type": "entity", "slug": "ocean-lab", "title": "Ocean Lab",
		"source_doc_ids": []string{"doc-b"}, "source_chunk_ids": []string{"chunk-b"},
	}}
	now := time.Now()
	aRow := mergedChunkMap(tenant, kb, "legacy", "legacy", now, a)
	bRow := mergedChunkMap(tenant, kb, "legacy", "legacy", now, b)
	if _, err := docEngine.InsertChunks(ctx, []map[string]interface{}{aRow, bRow}, index, kb, ""); err != nil {
		t.Fatal(err)
	}
	aID, bID := aRow["id"].(string), bRow["id"].(string)
	previousNav := nav.GetNavService()
	nav.SetNavService(&recordingNavService{})
	t.Cleanup(func() { nav.SetNavService(previousNav) })
	fault := errors.New("injected dataset language lookup failure")
	fail := true
	writer := engineWriter{eng: docEngine, resolveLanguage: func(context.Context, string) (string, error) {
		if fail {
			return "", fault
		}
		return "English", nil
	}}
	consumer := NewConsumer(NewFakeScheduler(), WithStorage(docEngine, nil), WithWriter(writer), WithDeduperFactory(func(context.Context, string) (Deduper, error) { return NewNoopDeduper(), nil }))
	_, exists, err := consumer.contributions.Get(ctx, tenant, kb, "doc-b")
	if err != nil || exists {
		t.Fatalf("fixture must have no contribution snapshot: %v %v", exists, err)
	}
	event := []BacklogEntry{{DocID: "doc-b", EventType: string(EventTypeDeleted), Variants: []string{"wiki"}}}
	if err := consumer.processBatch(ctx, tenant, kb, "", event, []string{kccommon.TaskTypeWiki}); !errors.Is(err, fault) {
		t.Fatalf("expected injected lookup failure: %v", err)
	}
	_, exists, err = consumer.contributions.Get(ctx, tenant, kb, "doc-b")
	if err != nil || !exists {
		t.Errorf("retry must retain a durable contribution snapshot: %v %v", exists, err)
	}
	fail = false
	if err := consumer.processBatch(ctx, tenant, kb, "", event, []string{kccommon.TaskTypeWiki}); err != nil {
		t.Fatal(err)
	}
	bRaw, err := docEngine.GetChunk(ctx, index, bID, []string{kb})
	if err != nil || bRaw != nil {
		t.Fatalf("deleted page: %#v %v", bRaw, err)
	}
	aRaw, err := docEngine.GetChunk(ctx, index, aID, []string{kb})
	if err != nil {
		t.Fatal(err)
	}
	stored, ok := aRaw.(map[string]interface{})
	if !ok {
		t.Fatalf("surviving page missing: %#v", aRaw)
	}
	if stored["content_with_weight"] != "See Ocean Lab." || len(kccommon.MetaStringSlice(stored, "outlinks_kwd")) != 0 {
		t.Errorf("retry left dangling link: %#v", stored)
	}
	if tokens, _ := stored["content_ltks"].(string); strings.TrimSpace(tokens) == "" {
		t.Error("retry left body unindexed")
	}
	if tokens, _ := stored["title_tks"].(string); strings.TrimSpace(tokens) == "" {
		t.Error("retry left title unindexed")
	}
	_, exists, err = consumer.contributions.Get(ctx, tenant, kb, "doc-b")
	if err != nil || exists {
		t.Errorf("completed retraction should clear its snapshot: %v %v", exists, err)
	}
}
