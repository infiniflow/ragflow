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

//go:build cgo

package chunker

import (
	"bytes"
	"context"
	"encoding/base64"
	"image/png"
	"maps"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/chunkcache"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/ingestion/task/indexdoc"
	"ragflow/internal/parser/media"
	"ragflow/internal/parser/parser"
	"ragflow/internal/storage"
	"ragflow/internal/utility"
)

func TestImageReferencesStayOnPageAcrossOverlap(t *testing.T) {
	pageOne, pageTwo, pageThree := 1, 2, 3
	c := &GeneralChunkerComponent{param: generalChunkerParam{
		ChunkTokenSize:    3,
		OverlappedPercent: 50,
		Delimiters:        []string{"\n"},
	}}
	units := []schema.ChunkDoc{
		{Text: "opening figure", DocType: "image", PageNumber: &pageOne},
		{Text: "this is the initial paragraph", DocType: "text", PageNumber: &pageOne},
		{Text: "boundary figure", DocType: "image"},
		{Text: "this is the following paragraph", DocType: "text", PageNumber: &pageOne},
		{Text: "table", DocType: "table", PageNumber: &pageOne},
		{Text: "isolated figure", DocType: "image", PageNumber: &pageTwo},
		{Text: "next page body", DocType: "text", PageNumber: &pageThree},
	}
	for i := range units {
		if units[i].DocType == "image" {
			units[i].Image = "data"
		}
	}
	chunks := mergeGeneralUnits(detachFigures(units, false), c.param.ChunkTokenSize, c.param.OverlappedPercent, "\n")
	if len(chunks) != 5 || len(chunks[0].Figures) != 2 || len(chunks[1].Figures) != 0 || chunks[2].DocType != "table" || chunks[3].DocType != "image" {
		t.Fatalf("unexpected ownership: %#v", chunks)
	}
	refs := chunks[0].Figures
	if refs[0].Offset != 0 || refs[1].Offset != visibleLength(chunks[0].Text) {
		t.Fatalf("anchors: %#v", refs)
	}
}

type testImageJournal struct {
	chunkcache.Store
	writes int
}

func (j *testImageJournal) run(logID string) *component.ImageUploadRun {
	return component.NewImageUploadRun(&entity.IngestionTask{
		ID: "task", DocumentID: "doc", DatasetID: "kb", PipelineLogID: &logID,
	}, j)
}

func (j *testImageJournal) SAdd(context.Context, string, string) bool {
	j.writes++
	return true
}

func useImageStorage(t *testing.T) storage.Storage {
	t.Helper()
	store := storage.NewMemoryStorage()
	previous := component.SetStorageFactoryOverride
	component.SetStorageFactoryOverride = func() storage.Storage { return store }
	t.Cleanup(func() { component.SetStorageFactoryOverride = previous })
	return store
}

func TestGeneralNoUsableFiguresKeepsStandardChunks(t *testing.T) {
	ctx := imageReferenceContext(t)
	chunk := func(strategy string) []map[string]any {
		t.Helper()
		c, err := NewGeneralChunker(map[string]any{schema.ImageStrategyKey: strategy})
		if err != nil {
			t.Fatal(err)
		}
		out, err := c.Invoke(ctx, nil, map[string]any{
			"name": "omitted.pdf", "file_type": "pdf",
			"json": []map[string]any{
				{"doc_type_kwd": "text", "text": "before"},
				{"doc_type_kwd": "image", "text": "caption", "media_omitted": true},
				{"doc_type_kwd": "text", "text": "after"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return outputChunks(t, out)
	}
	want, got := chunk(schema.ImageStandard), chunk(schema.ImageReferences)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("omitted figure changed chunk boundaries: got %v, want %v", got, want)
	}
}

func TestImageReferencesCropAndParent(t *testing.T) {
	ctx := withIngestionGlobals(t, "kb", "doc")
	store := useImageStorage(t)
	if err := store.Put(ctx, "kb", "sample.pdf", newGeneralPDFChildPreviewFixture(t)); err != nil {
		t.Fatal(err)
	}
	block := func(text, kind string, top, bottom float64) map[string]any {
		return map[string]any{"text": text, "doc_type_kwd": kind, "positions": [][]float64{{1, 90, 180, top, bottom}}}
	}
	figureOne := block("图 1 队列", "image", 230, 275)
	figureOne["figure_caption"] = "图 1 队列"
	figureTwo := block("图 2 超时\n视觉描述", "image", 345, 383)
	figureTwo["figure_caption"] = "图 2 超时"
	// Simulate the parser's figure output with real PNGs. Only the text
	// previews should still require access to the source PDF at chunk time.
	engine, err := newPDFEngineFromUpstream(ctx, nil, schema.ChunkerFromUpstream{Bucket: "kb", Path: "sample.pdf"})
	if err != nil || engine == nil {
		t.Fatalf("opening fixture: %v", err)
	}
	docs, _, err := schema.ChunkDocsFromAny([]map[string]any{figureOne, figureTwo})
	if err != nil {
		t.Fatal(err)
	}
	cropped := cropImageChunks(t.Context(), engine, docs)
	engine.Close()
	figureOne["image"], figureTwo["image"] = cropped[0].Image, cropped[1].Image
	input := map[string]any{
		"name": "sample.pdf", "file_type": "pdf", "bucket": "kb", "path": "sample.pdf",
		"json": []map[string]any{
			block("段 A😊", "text", 210, 228), block("段 B", "text", 300, 325),
			block("段 C", "text", 400, 429), figureOne, figureTwo,
		},
	}
	for _, tc := range []struct {
		name          string
		newChunker    func(map[string]any) (runtime.Component, error)
		first, second string
	}{
		{"QA", NewQAChunker, "Q1\tA1", "Q2\tA2"},
		{"Page", NewPageChunker, "A1", "A2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			journal := &testImageJournal{}
			run := journal.run(t.Name())
			c, err := tc.newChunker(map[string]any{schema.ImageStrategyKey: schema.ImageReferences})
			if err != nil {
				t.Fatal(err)
			}
			source := maps.Clone(input)
			source["json"] = []map[string]any{block(tc.first, "text", 210, 228), block(tc.second, "text", 300, 325), figureOne, figureTwo}
			out, err := (&imageUploadDecorator{inner: c}).Invoke(component.WithImageUploadRun(ctx, run), nil, source)
			if err != nil {
				t.Fatal(err)
			}
			rows := outputChunks(t, out)
			if len(rows) != 2 || journal.writes != 2 {
				t.Fatalf("got %d chunks and %d uploads", len(rows), journal.writes)
			}
			for i, caption := range []string{"图 1 队列", "图 2 超时"} {
				refs := entity.StoredChunkImageRefs(rows[i])
				if len(refs) != 1 || refs[0].Caption != caption || refs[0].TextOffset != visibleLength(rows[i]["text"].(string)) {
					t.Fatalf("chunk %d: %v", i, refs)
				}
				data, err := store.Get(ctx, "kb", entity.ChunkImageObjectKey("kb", refs[0].ImageID))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := png.Decode(bytes.NewReader(data)); err != nil {
					t.Fatal(err)
				}
			}
			described := maps.Clone(figureTwo)
			described["vlm_caption"] = ""
			described["text"] = "视觉描述"
			source["json"].([]map[string]any)[3] = described
			out, err = (&imageUploadDecorator{inner: c}).Invoke(component.WithImageUploadRun(ctx, run), nil, source)
			if err != nil {
				t.Fatal(err)
			}
			group := outputChunks(t, out)
			if len(group) != 3 || group[2]["mom_id"] != rows[1]["id"] || group[2]["text"] != "图 2 超时\n视觉描述" || entity.SourceImageID(group[2]) == "" {
				t.Fatalf("incorrect description child: %v", group)
			}
		})
	}
	t.Run("cached and omitted figures need no source PDF", func(t *testing.T) {
		cache := &chunkerMediaCache{}
		data := []byte("cached figure")
		ref, err := cache.Put(ctx, "pdf", "image/png", data)
		if err != nil {
			t.Fatal(err)
		}
		cached, omitted := maps.Clone(figureOne), maps.Clone(figureTwo)
		delete(cached, "image")
		delete(omitted, "image")
		cached["media_ref"], cached["media_preview"] = ref, true
		omitted["media_omitted"] = true
		journal := &testImageJournal{}
		run := journal.run(t.Name())
		c, err := NewGeneralChunker(map[string]any{schema.ImageStrategyKey: schema.ImageReferences})
		if err != nil {
			t.Fatal(err)
		}
		out, err := (&imageUploadDecorator{inner: c}).Invoke(component.WithImageUploadRun(media.WithCache(ctx, cache), run), nil, map[string]any{
			"name": "missing.pdf", "file_type": "pdf", "bucket": "kb", "path": "missing.pdf",
			"json": []map[string]any{{"text": "body", "doc_type_kwd": "text", "page_number": 1}, cached, omitted},
		})
		if err != nil {
			t.Fatal(err)
		}
		rows := outputChunks(t, out)
		if len(rows) != 2 || cache.gets != 1 || journal.writes != 1 {
			t.Fatalf("got %d chunks, %d cache reads and %d uploads", len(rows), cache.gets, journal.writes)
		}
		refs := entity.StoredChunkImageRefs(rows[0])
		if len(refs) != 1 || refs[0].Caption != "图 1 队列" {
			t.Fatalf("unexpected references: %v", refs)
		}
		got, err := store.Get(ctx, "kb", entity.ChunkImageObjectKey("kb", refs[0].ImageID))
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("uploaded figure = %q, err = %v", got, err)
		}
	})
	t.Run("standard skips inline uploads", func(t *testing.T) {
		c, err := NewGeneralChunker(map[string]any{schema.ImageStrategyKey: schema.ImageStandard})
		if err != nil {
			t.Fatal(err)
		}
		out, err := (&imageUploadDecorator{inner: c}).Invoke(component.WithImageUploadRun(ctx, &component.ImageUploadRun{}), nil, input)
		if err != nil {
			t.Fatal(err)
		}
		rows := outputChunks(t, out)
		if len(rows) == 0 {
			t.Fatal("missing standard chunks")
		}
		for _, row := range rows {
			if len(entity.StoredChunkImageRefs(row)) > 0 || row[schema.ParentImageIdentityKey] != nil {
				t.Fatal("standard chunk has enhanced metadata")
			}
		}
	})
	t.Run("unavailable figure cache", func(t *testing.T) {
		c, err := NewGeneralChunker(map[string]any{schema.ImageStrategyKey: schema.ImageReferences})
		if err != nil {
			t.Fatal(err)
		}
		missing := maps.Clone(figureOne)
		delete(missing, "image")
		missing["media_ref"] = entity.MediaRef{Kind: entity.MediaKindKV, Format: "pdf", Scope: "expired"}
		run := &component.ImageUploadRun{DocumentID: "doc", DatasetID: "kb"}
		in := maps.Clone(input)
		in["json"] = []map[string]any{block("text", "text", 210, 228), missing}
		if _, err := (&imageUploadDecorator{inner: c}).Invoke(component.WithImageUploadRun(ctx, run), nil, in); err == nil {
			t.Fatal("missing cached images must fail without re-cropping the PDF")
		}
	})
	for _, tc := range []struct {
		name       string
		newChunker func(map[string]any) (runtime.Component, error)
		children   []string
	}{
		{"ordinary", NewGeneralChunker, nil},
		{"title", NewTitleChunker, nil},
		{"group", NewGroupTitleChunker, nil},
		{"hierarchy", NewHierarchyTitleChunker, nil},
		{"manual", NewManualChunker, nil},
		{"one", NewOneChunker, nil},
		{"token", NewTokenChunker, nil},
		{"token parents", NewTokenChunker, []string{"\n"}},
		{"parents", NewGeneralChunker, []string{"\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			journal := &testImageJournal{}
			run := journal.run(t.Name())
			chunker, err := tc.newChunker(map[string]any{
				schema.ImageStrategyKey: schema.ImageReferences,
				"children_delimiters":   tc.children,
				"hierarchy":             1, "levels": [][]string{{"^Chapter"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			output, err := (&imageUploadDecorator{inner: chunker}).Invoke(component.WithImageUploadRun(ctx, run), nil, input)
			if err != nil {
				t.Fatal(err)
			}
			chunks := outputChunks(t, output)
			if len(tc.children) > 0 {
				if len(chunks) != 3 {
					t.Fatalf("got %d children, want 3", len(chunks))
				}
				for i, want := range []string{"图 1 队列", "图 2 超时\n视觉描述", ""} {
					if got := strings.TrimSpace(toString(chunks[i]["context_below"])); got != want {
						t.Errorf("child %d context = %q, want %q", i, got, want)
					}
				}
			}
			if _, err := indexdoc.ProcessChunksForPipeline(chunks, "doc", "sample.pdf", time.Now()); err != nil {
				t.Fatal(err)
			}
			parents := indexdoc.MaterializeParentChunks("kb", chunks)
			owner := chunks[0]
			if chunks[0]["img_id"] != "kb-"+chunks[0]["id"].(string) {
				t.Errorf("missing text preview for %s", chunks[0]["id"])
			}
			if len(tc.children) > 0 {
				if len(parents) != 1 {
					t.Fatalf("rows: %d parents, %d children", len(parents), len(chunks))
				}
				owner = parents[0]
				for _, child := range chunks {
					if child["mom_id"] != owner["id"] || len(entity.StoredChunkImageRefs(child)) != 0 {
						t.Fatalf("child does not point to image owner: %v", child)
					}
				}
			} else if len(chunks) != 1 {
				t.Fatalf("got %d chunks, want one text chunk", len(chunks))
			}
			if journal.writes != 2 {
				t.Fatalf("logged %d image writes, want 2", journal.writes)
			}
			t.Run("generated description", func(t *testing.T) {
				source := maps.Clone(input)
				items := append([]map[string]any(nil), input["json"].([]map[string]any)...)
				fig := maps.Clone(figureTwo)
				fig["vlm_caption"] = "图 2 超时"
				items[len(items)-1] = fig
				source["json"] = items
				generated, err := (&imageUploadDecorator{inner: chunker}).Invoke(component.WithImageUploadRun(ctx, run), nil, source)
				if err != nil {
					t.Fatal(err)
				}
				group := outputChunks(t, generated)
				if len(group) != len(chunks)+1 || journal.writes != 4 {
					t.Fatalf("rows=%d uploads=%d", len(group), journal.writes)
				}
				if _, err = indexdoc.ProcessChunksForPipeline(group, "doc", "sample.pdf", time.Now()); err != nil {
					t.Fatal(err)
				}
				owners := indexdoc.MaterializeParentChunks("kb", group)
				if len(owners) != len(parents) || group[0]["id"] != chunks[0]["id"] || group[0]["img_id"] != chunks[0]["img_id"] {
					t.Fatalf("image description changed original group: %v", group)
				}
				refs := entity.StoredChunkImageRefs(owner)
				child := group[len(chunks)]
				if len(refs) != 2 || entity.SourceImageID(child) != refs[1].ImageID || child["mom_id"] != owner["id"] {
					t.Fatalf("wrong image owner: %v", group)
				}
			})
			text := owner["content_with_weight"].(string)
			if want := "段 A😊\n段 B\n段 C"; strings.TrimSuffix(text, "\n") != want {
				t.Fatalf("content = %q, want %q", text, want)
			}
			refs := entity.StoredChunkImageRefs(owner)
			if len(refs) != 2 || refs[0].ImageID == refs[1].ImageID {
				t.Fatalf("refs = %#v", refs)
			}
			for i, ref := range refs {
				if !strings.HasSuffix(strings.TrimSpace(string([]rune(text)[:ref.TextOffset])), []string{"段 A😊", "段 B"}[i]) || ref.Page != 1 {
					t.Fatalf("ref %d uses incorrect Unicode anchor: %#v", i, ref)
				}
				data, err := store.Get(ctx, "kb", entity.ChunkImageObjectKey("kb", ref.ImageID))
				if err != nil {
					t.Fatal(err)
				}
				if _, err = png.Decode(bytes.NewReader(data)); err != nil {
					t.Fatalf("figure %d is not a real crop: %v", i, err)
				}
			}
		})
	}
}

func TestPDFImageChunkerOwnership(t *testing.T) {
	ctx := withIngestionGlobals(t, "kb", "doc")
	useImageStorage(t)
	text := func(s string, page int) map[string]any {
		return map[string]any{"text": s, "doc_type_kwd": "text", "positions": [][]int{{page, 1, 10, 10, 20}}}
	}
	figure := func(s string, page int) map[string]any {
		m := text(s, page)
		m["doc_type_kwd"] = "image"
		m["figure_caption"] = s
		m["image"] = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
		return m
	}
	items := []map[string]any{text("段 A😊", 1), figure("图1", 1), figure("图2", 1), text("段 B", 1)}
	pages := append(items, text("段 C", 2), text("段 D", 3), figure("图3", 3))
	qa := []map[string]any{text("Q1\tA1", 1), figure("图1", 1), figure("图2", 1), text("Q2\tA2", 1), figure("图3", 1)}
	for _, tc := range []struct {
		name       string
		newChunker func(map[string]any) (runtime.Component, error)
		items      []map[string]any
		want       []int
	}{
		{"Token", NewTokenChunker, items, []int{2}},
		{"Title", NewTitleChunker, items, []int{2}},
		{"Group", NewGroupTitleChunker, items, []int{2}},
		{"Hierarchy", NewHierarchyTitleChunker, items, []int{2}},
		{"Manual", NewManualChunker, items, []int{2}},
		{"QA", NewQAChunker, qa, []int{2, 1}},
		{"QA separate", NewQAChunker, []map[string]any{text("问题：如何配置？", 1), figure("图1", 1), text("回答：打开设置", 2), figure("图2", 2)}, []int{2}},
		{"QA ambiguous", NewQAChunker, []map[string]any{text("Q1\tA1\nQ2\tA2", 1), figure("图1", 1)}, []int{0, 0, 0}},
		{"One", NewOneChunker, pages, []int{3}},
		{"One figures only", NewOneChunker, []map[string]any{figure("图1", 1), figure("图2", 2)}, []int{2}},
		{"Page", NewPageChunker, pages, []int{2, 0, 0, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			journal := &testImageJournal{}
			run := journal.run(t.Name())
			c, err := tc.newChunker(map[string]any{schema.ImageStrategyKey: schema.ImageReferences, "hierarchy": 1, "levels": [][]string{{"^Chapter"}}})
			if err != nil {
				t.Fatal(err)
			}
			input := map[string]any{"name": "a.pdf", "file_type": "pdf", "json": tc.items}
			out, err := (&imageUploadDecorator{inner: c}).Invoke(component.WithImageUploadRun(ctx, run), nil, input)
			if err != nil {
				t.Fatal(err)
			}
			rows := outputChunks(t, out)
			if len(rows) != len(tc.want) {
				t.Fatalf("got %d chunks, want %d", len(rows), len(tc.want))
			}
			count := 0
			for i, row := range rows {
				refs := entity.StoredChunkImageRefs(row)
				if len(refs) != tc.want[i] {
					t.Fatalf("row %d: got %d refs, want %d", i, len(refs), tc.want[i])
				}
				for _, ref := range refs {
					count++
					if ref.Caption != "图"+string(rune('0'+count)) || ref.TextOffset > visibleLength(toString(row["text"])) || strings.Contains(toString(row["text"]), ref.Caption) {
						t.Fatalf("bad anchor %v in %v", ref, row["text"])
					}
				}
			}
			if journal.writes != count {
				t.Fatalf("registered %d, want %d", journal.writes, count)
			}
		})
	}
}

func imageReferenceContext(t *testing.T) context.Context {
	t.Helper()
	useImageStorage(t)
	return component.WithImageUploadRun(withIngestionGlobals(t, "kb", "doc"), new(testImageJournal).run(t.Name()))
}

func TestPDFImageTokenBoundaries(t *testing.T) {
	ctx := imageReferenceContext(t)
	const img = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	for _, tc := range []struct {
		name      string
		delimiter string
		size      int
	}{
		{"overlap", "\n", 18}, {"explicit", "`##`", 512},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := NewTokenChunker(map[string]any{schema.ImageStrategyKey: schema.ImageReferences, "chunk_token_size": tc.size, "overlapped_percent": 30, "delimiters": []string{tc.delimiter}})
			if err != nil {
				t.Fatal(err)
			}
			first := strings.Repeat("alpha ", 20) + "finish"
			if tc.name == "explicit" {
				first += "##"
			}
			input := map[string]any{"name": "paper.pdf", "file_type": "pdf", "json": []map[string]any{
				{"text": first, "doc_type_kwd": "text"}, {"text": "only caption", "doc_type_kwd": "image", "image": img}, {"text": "second paragraph", "doc_type_kwd": "text"},
			}}
			out, err := (&imageUploadDecorator{inner: c}).Invoke(ctx, nil, input)
			if err != nil {
				t.Fatal(err)
			}
			hits := 0
			rows := outputChunks(t, out)
			for _, row := range rows {
				for _, ref := range entity.StoredChunkImageRefs(row) {
					hits++
					body := []rune(toString(row["text"]))
					if ref.TextOffset < 0 || ref.TextOffset > len(body) || !strings.HasSuffix(strings.TrimSpace(string(body[:ref.TextOffset])), "finish") {
						t.Fatalf("bad image owner: %v", row)
					}
				}
			}
			if hits != 1 || len(rows) < 2 {
				t.Fatalf("got %d owners across %d chunks", hits, len(rows))
			}
		})
	}
}

func TestPDFImagePageForwardsSource(t *testing.T) {
	ctx := imageReferenceContext(t)
	page, err := NewPageChunker(map[string]any{schema.ForwardImageSource: true})
	if err != nil {
		t.Fatal(err)
	}
	token, err := NewTokenChunker(map[string]any{schema.ImageStrategyKey: schema.ImageReferences})
	if err != nil {
		t.Fatal(err)
	}
	input := map[string]any{"name": "slides.pdf", "lang": "english", "json": []map[string]any{
		{"text": "first", "doc_type_kwd": "text"},
		{"text": "caption", "doc_type_kwd": "image", "image": "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="},
	}}
	intermediate, err := (&imageUploadDecorator{inner: page}).Invoke(ctx, nil, input)
	if err != nil {
		t.Fatal(err)
	}
	rows := outputChunks(t, intermediate)
	if len(rows) != 1 || rows[0]["id"] != nil || rows[0][schema.ChunkFiguresKey] == nil || intermediate["name"] != "slides.pdf" || intermediate["lang"] != "english" {
		t.Fatal("intermediate Page lost source data or claimed image ownership")
	}
	out, err := (&imageUploadDecorator{inner: token}).Invoke(ctx, nil, intermediate)
	if err != nil {
		t.Fatal(err)
	}
	rows = outputChunks(t, out)
	if len(rows) != 1 || len(entity.StoredChunkImageRefs(rows[0])) != 1 {
		t.Fatalf("bad final image references: %v", rows)
	}
}

func TestPDFImageTitleMultilineOwner(t *testing.T) {
	ctx := imageReferenceContext(t)
	c, err := NewGroupTitleChunker(map[string]any{schema.ImageStrategyKey: schema.ImageReferences, "hierarchy": 1, "levels": [][]string{{"^Chapter"}}, "chunk_token_cap": 128})
	if err != nil {
		t.Fatal(err)
	}
	input := map[string]any{"name": "a.pdf", "file_type": "pdf", "json": []map[string]any{
		{"text": "Chapter A\n" + strings.Repeat("first ", 80) + "\nChapter B\n" + strings.Repeat("middle ", 310) + "last", "doc_type_kwd": "text"},
		{"text": "caption", "doc_type_kwd": "image", "image": "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="},
	}}
	out, err := (&imageUploadDecorator{inner: c}).Invoke(ctx, nil, input)
	if err != nil {
		t.Fatal(err)
	}
	rows := outputChunks(t, out)
	hits := 0
	for _, row := range rows {
		if len(entity.StoredChunkImageRefs(row)) == 1 {
			hits++
			if !strings.HasSuffix(strings.TrimSpace(string([]rune(toString(row["text"]))[:entity.StoredChunkImageRefs(row)[0].TextOffset])), "last") {
				t.Errorf("wrong title owner: %v", row["text"])
			}
		}
	}
	if hits != 1 || len(rows) < 3 {
		t.Errorf("got %d owners across %d parts", hits, len(rows))
	}
}

func TestPDFImageQAPairPositions(t *testing.T) {
	c := &QAChunkerComponent{}
	questions := schema.ChunkDoc{DocType: "text", Text: "one\tfirst answer\ntwo\tsecond answer", PDFPositions: []byte("[[1,0,100,10,40],[1,0,100,50,90]]")}
	figure := schema.ChunkDoc{DocType: "image", Text: "figure", PDFPositions: []byte("[[1,5,20,60,70]]")}
	c.param.imageStrategy = schema.ImageReferences
	ctx := imageReferenceContext(t)
	figure.Image = "YWJj"
	run := func() []map[string]any {
		out, err := (&imageUploadDecorator{inner: c}).Invoke(ctx, nil, map[string]any{"name": "doc.pdf", "file_type": "pdf", "lang": "english", "json": []map[string]any{questions.ToMap(), figure.ToMap()}})
		if err != nil {
			t.Fatal(err)
		}
		return outputChunks(t, out)
	}
	rows := run()
	if len(rows) != 2 || len(entity.StoredChunkImageRefs(rows[0])) != 0 || len(entity.StoredChunkImageRefs(rows[1])) != 1 || rows[1]["text"] != "Question: two\tAnswer: second answer" {
		t.Fatalf("unexpected QA output: %v", rows)
	}
	figure.SetField("vlm_caption", "")
	if described := run(); len(described) != 3 || described[2]["mom_id"] != rows[1]["id"] || described[1]["text"] != rows[1]["text"] {
		t.Fatalf("description changed QA: %v", described)
	}
	figure.PDFPositions = nil
	if rows = run(); len(rows) != 3 || rows[2]["doc_type_kwd"] != "image" {
		t.Fatal("unlocated figure must stay separate")
	}
}

type figureEmbedder struct{ inputs []string }

func (*figureEmbedder) MaxTokens() int { return 512 }
func (*figureEmbedder) BatchSize() int { return 16 }
func (e *figureEmbedder) Encode(_ context.Context, texts []string) ([]component.EmbeddingResult, error) {
	e.inputs = append(e.inputs, texts...)
	results := make([]component.EmbeddingResult, len(texts))
	for i := range results {
		results[i].Vector = []float64{1, 0, 0, 0}
	}
	return results, nil
}

func TestOrderedChunkImageReferences(t *testing.T) {
	cache := &chunkerMediaCache{}
	ctx := media.WithCache(withIngestionGlobals(t, "kb", "doc"), cache)
	previous := ChunkImageUploader
	t.Cleanup(func() { ChunkImageUploader = previous })
	ChunkImageUploader = func(_ context.Context, kb, id string, data []byte) (string, error) {
		if string(data) != "pixels" {
			t.Fatalf("unexpected image data %q", data)
		}
		return kb + "-" + id, nil
	}
	text := func(value string) map[string]any { return map[string]any{"text": value, "doc_type_kwd": "text"} }
	invoke := func(kind, format string, items []map[string]any) []map[string]any {
		t.Helper()
		ref, err := cache.Put(ctx, format, "image/png", []byte("pixels"))
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if item["doc_type_kwd"] == "image" {
				item["media_ref"] = ref
			}
		}
		journal := &testImageJournal{}
		run := journal.run(t.Name())
		comp, err := newChunkerByName(kind, map[string]any{schema.ImageStrategyKey: schema.ImageReferences, "chunk_token_size": 512})
		if err != nil {
			t.Fatal(err)
		}
		output, err := (&imageUploadDecorator{inner: comp}).Invoke(component.WithImageUploadRun(ctx, run), nil, map[string]any{"name": "sample." + format, "file_type": format, "json": items})
		if err != nil {
			t.Fatal(err)
		}
		return outputChunks(t, output)
	}
	image := func(label string) map[string]any {
		return map[string]any{"text": label, "doc_type_kwd": "image", "figure_caption": label}
	}
	t.Run("description children", func(t *testing.T) {
		described := image("original")
		described["text"] = "original\nERR_10086"
		described["vlm_caption"] = "original"
		rows := invoke(ComponentNameTokenChunker, "docx", []map[string]any{text("Body"), described, image("plain"), maps.Clone(described)})
		if len(rows) != 3 {
			t.Fatalf("want body and two descriptions, got %v", rows)
		}
		if got := strings.TrimSpace(toString(rows[0]["context_below"])); got != "plain" {
			t.Fatalf("body context %q", got)
		}
		embedder := &figureEmbedder{}
		embed := func(fields []string) []map[string]any {
			t.Helper()
			embedder.inputs = nil
			tok, err := component.NewTokenizerComponentWithResolver(map[string]any{"search_method": []string{"embedding"}, "fields": fields}, func(context.Context, string, string) (component.Embedder, string, error) { return embedder, "", nil })
			if err != nil {
				t.Fatal(err)
			}
			result, err := tok.Invoke(ctx, nil, map[string]any{"name": "source.docx", "kb_id": "kb", "tenant_id": "tenant", "output_format": "chunks", "chunks": rows})
			if err != nil {
				t.Fatal(err)
			}
			return outputChunks(t, result)
		}
		rows[0]["summary"] = "summary only"
		summary := embed([]string{"summary"})
		if len(summary) != 3 || summary[0]["q_4_vec"] == nil || summary[1]["q_4_vec"] != nil || summary[2]["q_4_vec"] != nil {
			t.Fatal("descriptions overrode the configured embedding field")
		}
		rows = embed([]string{"text"})
		if len(rows) != 3 || len(embedder.inputs) != 4 || strings.Contains(embedder.inputs[1], "10086") || !strings.Contains(embedder.inputs[2], "10086") || !strings.Contains(embedder.inputs[3], "10086") {
			t.Fatalf("wrong embedding inputs: %q", embedder.inputs)
		}
		if _, err := indexdoc.ProcessChunksForPipeline(rows, "doc", "source.docx", time.Now()); err != nil {
			t.Fatal(err)
		}
		parents := indexdoc.MaterializeParentChunks("kb", rows)
		if len(parents) != 0 || rows[0]["mom_id"] != nil || rows[0]["content_with_weight"] != "Body" {
			t.Fatalf("unexpected duplicate owner %v", rows)
		}
		refs := entity.StoredChunkImageRefs(rows[0])
		if len(refs) != 3 || refs[0].Caption != "original" || rows[1]["id"] == rows[2]["id"] {
			t.Fatalf("invalid group %v %v", refs, rows)
		}
		for i, row := range rows {
			if row["q_4_vec"] == nil || i > 0 && (row["mom_id"] != rows[0]["id"] || len(entity.StoredChunkImageRefs(row)) > 0) {
				t.Fatalf("invalid child %v", row)
			}
			if i > 0 {
				extra, _ := row["extra"].(map[string]any)
				if extra["source_image_id"] != refs[(i-1)*2].ImageID || row["content_with_weight"] != "original\nERR_10086" {
					t.Fatalf("invalid description %v", row)
				}
			}
		}
	})
	for _, format := range []string{"docx", "html", "markdown", "epub"} {
		for _, kind := range []string{ComponentNameTokenChunker, ComponentNameGeneralChunker, ComponentNameOneChunker} {
			t.Run(kind+"/"+format, func(t *testing.T) {
				rows := invoke(kind, format, []map[string]any{text("A🙂"), image("图一"), text("B"), image("图二"), text("C")})
				count := 0
				for _, row := range rows {
					body := toString(row["text"])
					if row["media_ref"] != nil || row["image"] != nil || strings.Contains(body, "图") {
						t.Fatalf("chunk: %#v", row)
					}
					for _, ref := range entity.StoredChunkImageRefs(row) {
						if count >= 2 || ref.Caption != []string{"图一", "图二"}[count] || !strings.HasSuffix(strings.TrimSpace(string([]rune(body)[:ref.TextOffset])), []string{"A🙂", "B"}[count]) {
							t.Fatalf("body %q, ref %#v", body, ref)
						}
						count++
					}
				}
				if count != 2 {
					t.Fatalf("expected two refs: %v", rows)
				}
			})
		}
	}
	t.Run("QA standalone and leading figures", func(t *testing.T) {
		first, second := image("diagram"), image("leading")
		first["page_number"], second["page_number"] = 1, 2
		rows := invoke(ComponentNameQAChunker, "docx", []map[string]any{
			first, second, {"text": "Q1\tA1", "page_number": 2}, {"text": "Q2\tA2", "page_number": 3},
		})
		if len(rows) != 3 || rows[0]["text"] != "diagram" {
			t.Fatalf("QA order %v", rows)
		}
		refs := entity.StoredChunkImageRefs(rows[1])
		if len(refs) != 1 || refs[0].TextOffset != 0 {
			t.Errorf("QA leading image %v", refs)
		}
	})
	t.Run("table ownership", func(t *testing.T) {
		rows := invoke(ComponentNameTokenChunker, "docx", []map[string]any{
			{"doc_type_kwd": "table", "text": "<table>cell</table>", "source_table_id": "t"},
			{"doc_type_kwd": "image", "text": "cell picture", "parent_table_id": "t", "row_index": 0, "column_index": 1},
			text("after table"),
		})
		if len(rows) != 2 || len(entity.StoredChunkImageRefs(rows[1])) > 0 {
			t.Fatalf("chunks: %v", rows)
		}
		refs := entity.StoredChunkImageRefs(rows[0])
		if len(refs) != 1 || refs[0].RowIndex == nil || *refs[0].RowIndex != 0 || refs[0].ColumnIndex == nil || *refs[0].ColumnIndex != 1 {
			t.Fatalf("cell identity lost: %v", refs)
		}
	})
	t.Run("slide grouping", func(t *testing.T) {
		var items []map[string]any
		for i, n := range []int{2, 0, 1} {
			row := text("slide")
			row["slide_number"] = i + 1
			items = append(items, row)
			for j := 0; j < n; j++ {
				fig := image("figure")
				fig["slide_number"] = i + 1
				items = append(items, fig)
			}
		}
		rows := invoke(ComponentNamePageChunker, "pptx", items)
		if len(rows) != 3 {
			t.Fatalf("chunks: %v", rows)
		}
		for i, want := range []int{2, 0, 1} {
			refs := entity.StoredChunkImageRefs(rows[i])
			if len(refs) != want {
				t.Fatalf("slide %d: %v", i+1, rows[i])
			}
			for _, ref := range refs {
				if ref.Page != i+1 {
					t.Fatalf("wrong slide: %v", ref)
				}
			}
		}
	})
}

func TestLongSlideAttachesFiguresOnce(t *testing.T) {
	var items []schema.ChunkDoc
	for _, value := range []string{"Heading", "first", strings.Repeat("long paragraph words\n", 60), "last"} {
		kind := "text"
		img := ""
		if value == "first" || value == "last" {
			kind = "image"
			img = "image"
		}
		item := schema.ChunkDoc{Text: value, DocType: kind, Image: img}
		item.SetField("slide_number", 1)
		items = append(items, item)
	}
	chunks := buildSlideChunks(items, 40, true)
	if len(chunks) < 2 {
		t.Fatal("expected a split slide")
	}
	for i, ch := range chunks {
		want := 0
		if i == 0 || i == len(chunks)-1 {
			want = 1
		}
		if len(ch.Figures) != want || want == 1 && ch.Figures[0].Offset != visibleLength(ch.Text) && !(i == 0 && ch.Figures[0].Offset == 7) {
			t.Fatalf("unexpected slide chunk %d: %v", i, ch)
		}
	}
}

func TestReferencesPreserveBody(t *testing.T) {
	ctx := imageReferenceContext(t)
	for _, tc := range []struct {
		name, kind, format string
		left, right        string
		page               int
		params             map[string]any
	}{
		{"token children", ComponentNameTokenChunker, "pdf", "alpha", "beta", 1, map[string]any{"children_delimiters": []string{"。"}}},
		{"general children", ComponentNameGeneralChunker, "pdf", "alpha", "beta", 1, map[string]any{"children_delimiters": []string{"。"}}},
		{"token pages", ComponentNameTokenChunker, "pdf", "alpha", "beta", 2, nil},
		{"general pages", ComponentNameGeneralChunker, "pdf", "alpha", "beta", 2, nil},
		{"docx records", ComponentNameGeneralChunker, "docx", "## a", "## b", 1, map[string]any{"delimiters": []string{"`##`"}}},
		{"position tags", ComponentNameTokenChunker, "pdf", "alpha@@1\t0\t1\t2\t3##", "beta", 1, nil},
		{"markdown", ComponentNameGeneralChunker, "md", "alpha", "beta", 1, nil},
		{"title", ComponentNameTitleChunker, "docx", "alpha", "beta", 1, map[string]any{"levels": [][]string{{"^Chapter"}}, "hierarchy": 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := func(references bool) []map[string]any {
				params := map[string]any{"chunk_token_size": 512}
				maps.Copy(params, tc.params)
				items := []map[string]any{{"text": tc.left, "doc_type_kwd": "text", "page_number": 1}}
				if references {
					params[schema.ImageStrategyKey] = schema.ImageReferences
					items = append(items, map[string]any{"text": "示意图。说明。", "doc_type_kwd": "image", "image": "YWJj", "page_number": 1})
				}
				items = append(items, map[string]any{"text": tc.right, "doc_type_kwd": "text", "page_number": tc.page})
				c, err := newChunkerByName(tc.kind, params)
				if err != nil {
					t.Fatal(err)
				}
				out, err := (&imageUploadDecorator{inner: c}).Invoke(ctx, nil, map[string]any{"name": "a." + tc.format, "file_type": tc.format, "json": items})
				if err != nil {
					t.Fatal(err)
				}
				return outputChunks(t, out)
			}
			want, got := run(false), run(true)
			if len(got) != len(want) {
				t.Fatalf("got %d chunks, want %d", len(got), len(want))
			}
			count := 0
			for i, row := range got {
				for _, key := range []string{"text", "mom", "tk_nums", "positions", "_pdf_positions", "page_number"} {
					if !reflect.DeepEqual(row[key], want[i][key]) {
						t.Errorf("chunk %d %s = %#v, want %#v", i, key, row[key], want[i][key])
					}
				}
				count += len(entity.StoredChunkImageRefs(row))
				if row[schema.ParentImageRefsKey] != nil {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("got %d image owners", count)
			}
		})
	}
}

func TestTitleTableFigurePreservesContext(t *testing.T) {
	ctx := imageReferenceContext(t)
	for _, tc := range mediaContextComponents(t, map[string]any{"table_context_size": 1, schema.ImageStrategyKey: schema.ImageReferences}) {
		t.Run(tc.name, func(t *testing.T) {
			items := titleContextFixture(t)[:3]
			items[1]["source_table_id"] = "t"
			run := func(input []map[string]any) []map[string]any {
				out, err := (&imageUploadDecorator{inner: tc.comp}).Invoke(ctx, nil, map[string]any{"name": "test.docx", "json": input})
				if err != nil {
					t.Fatal(err)
				}
				return outputChunks(t, out)
			}
			want := run(items)
			fig := map[string]any{"doc_type_kwd": "image", "image": pngBase64, "text": "cell description", "parent_table_id": "t", "row_index": 0, "column_index": 1}
			got := run([]map[string]any{items[0], items[1], fig, items[2]})
			if len(got) != 3 || len(want) != 3 || got[1]["text"] != want[1]["text"] {
				t.Fatalf("table body changed: %v", got)
			}
			refs := entity.StoredChunkImageRefs(got[1])
			if len(refs) != 1 || refs[0].TextOffset != visibleLength("Alpha explains the table.\n"+renderedChunkText(t, items[1])) {
				t.Fatalf("bad table offset: %v in %q", refs, got[1]["text"])
			}
		})
	}
}

func TestPageGroupsSlidesBeforeTokenReferences(t *testing.T) {
	ctx := imageReferenceContext(t)
	page, err := NewPageChunker(map[string]any{schema.ForwardImageSource: true})
	if err != nil {
		t.Fatal(err)
	}
	token, err := NewTokenChunker(map[string]any{schema.ImageStrategyKey: schema.ImageReferences})
	if err != nil {
		t.Fatal(err)
	}
	out, err := (&imageUploadDecorator{inner: page}).Invoke(ctx, nil, map[string]any{"name": "slides.pptx", "file_type": "pptx", "json": []map[string]any{
		{"text": "slide A🙂", "slide_number": 1, "doc_type_kwd": "text"},
		{"text": "figure", "vlm_caption": "", "slide_number": 1, "doc_type_kwd": "image", "image": pngBase64},
		{"text": "slide B", "slide_number": 1, "doc_type_kwd": "text"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	rows := outputChunks(t, out)
	if len(rows) != 1 || rows[0]["text"] != "slide A🙂\nslide B" || rows[0]["img_id"] != nil {
		t.Fatalf("page grouping: %v", rows)
	}
	out, err = (&imageUploadDecorator{inner: token}).Invoke(ctx, nil, out)
	if err != nil {
		t.Fatal(err)
	}
	rows = outputChunks(t, out)
	refs := entity.StoredChunkImageRefs(rows[0])
	if len(rows) != 2 || rows[1]["mom_id"] != rows[0]["id"] || len(refs) != 1 || refs[0].TextOffset != 8 || rows[0][schema.ChunkFiguresKey] != nil || rows[0]["text"] != "slide A🙂\nslide B" {
		t.Fatalf("token output: %v", rows)
	}
}

func TestTableChunkerSpreadsheetFigures(t *testing.T) {
	ctx := media.WithCache(imageReferenceContext(t), &chunkerMediaCache{})
	book := excelize.NewFile()
	defer book.Close()
	if _, err := book.NewSheet("Orders"); err != nil {
		t.Fatal(err)
	}
	for _, sheet := range book.GetSheetList() {
		for axis, value := range map[string]string{
			"A1": "Product", "B1": "Category",
			"A2": "phone", "B2": "mobile",
			"A4": "laptop", "A5": "camera",
		} {
			if err := book.SetCellValue(sheet, axis, value); err != nil {
				t.Fatal(err)
			}
		}
	}
	// The parser emits the picture for row 4 after this entire merged range.
	if err := book.SetCellValue("Orders", "B4", "electronics"); err != nil {
		t.Fatal(err)
	}
	if err := book.MergeCell("Orders", "B4", "B5"); err != nil {
		t.Fatal(err)
	}
	data, err := base64.StdEncoding.DecodeString(pngBase64)
	if err != nil {
		t.Fatal(err)
	}
	for _, pic := range []struct{ sheet, cell string }{
		{"Sheet1", "B1"}, {"Sheet1", "B4"}, {"Sheet1", "C4"}, {"Sheet1", "B8"}, {"Orders", "C4"},
	} {
		if err := book.AddPictureFromBytes(pic.sheet, pic.cell, &excelize.Picture{Extension: ".png", File: data, Format: &excelize.GraphicOptions{AltText: pic.sheet + pic.cell}}); err != nil {
			t.Fatal(err)
		}
	}
	buf, err := book.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	p, err := parser.NewXLSXParser("")
	if err != nil {
		t.Fatal(err)
	}
	result := p.ParseWithResult(ctx, "products.xlsx", buf.Bytes())
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	run := func(strategy string, size int, header bool) []map[string]any {
		t.Helper()
		c, err := NewTableChunker(map[string]any{"rows_per_chunk": size, "include_header": header, schema.ImageStrategyKey: strategy})
		if err != nil {
			t.Fatal(err)
		}
		out, err := (&imageUploadDecorator{inner: c}).Invoke(ctx, nil, map[string]any{"name": "products.xlsx", "file_type": "xlsx", "json": result.JSON})
		if err != nil {
			t.Fatal(err)
		}
		return outputChunks(t, out)
	}
	for _, size := range []int{1, 2} {
		standard := run(schema.ImageStandard, size, size == 2)
		enhanced := run(schema.ImageReferences, size, size == 2)
		var bodies, pictures []string
		for _, row := range standard {
			switch row["doc_type_kwd"] {
			case "table":
				bodies = append(bodies, toString(row["text"]))
			case "image":
				pictures = append(pictures, toString(row["text"]))
			}
			if len(entity.StoredChunkImageRefs(row)) != 0 {
				t.Fatal("standard mode attached an image")
			}
		}
		if !reflect.DeepEqual(pictures, []string{"Sheet1B1", "Sheet1B4", "Sheet1C4", "Sheet1B8", "OrdersC4"}) {
			t.Fatalf("unexpected standard images: %v", pictures)
		}
		var got, standalone, captions []string
		for _, row := range enhanced {
			body := toString(row["text"])
			if row["doc_type_kwd"] == "image" {
				standalone = append(standalone, body)
				continue
			}
			got = append(got, body)
			for _, ref := range entity.StoredChunkImageRefs(row) {
				captions = append(captions, ref.Caption)
				if !strings.Contains(body, "laptop") || ref.TextOffset != visibleLength(body) {
					t.Fatalf("wrong owner for %s: %s", ref.Caption, body)
				}
				if ref.RowIndex == nil || ref.ColumnIndex == nil {
					t.Fatalf("missing cell for %s", ref.Caption)
				}
				cell, err := excelize.CoordinatesToCellName(*ref.ColumnIndex, *ref.RowIndex)
				if err != nil || ref.Caption != toString(row["sheet"])+cell {
					t.Fatalf("wrong cell for %s: %v %s, %v", ref.Caption, row["sheet"], cell, err)
				}
			}
		}
		if !reflect.DeepEqual(got, bodies) {
			t.Fatalf("rows_per_chunk=%d changed table chunks: got %v, want %v", size, got, bodies)
		}
		if !reflect.DeepEqual(captions, []string{"Sheet1B4", "Sheet1C4", "OrdersC4"}) ||
			!reflect.DeepEqual(standalone, []string{"Sheet1B1", "Sheet1B8"}) {
			t.Fatalf("rows_per_chunk=%d: attached=%v standalone=%v", size, captions, standalone)
		}
	}
	for i, it := range result.JSON {
		if m := it.ToMap(); m["text"] == "Sheet1B4" {
			m = maps.Clone(m)
			m["text"] = "Sheet1B4\nLaptop ports"
			m["vlm_caption"] = "Sheet1B4"
			result.JSON[i] = parser.DocItemFromMap(m)
		}
	}
	rows := run(schema.ImageReferences, 1, false)
	for i, child := range rows {
		if entity.SourceImageID(child) != "" {
			if i == 0 || child["mom_id"] != rows[i-1]["id"] || !strings.Contains(toString(rows[i-1]["text"]), "laptop") || child["text"] != "Sheet1B4\nLaptop ports" {
				t.Fatalf("spreadsheet description: %v", child)
			}
			return
		}
	}
	t.Fatal("missing spreadsheet description")
}

func TestInlineFigureBoundaries(t *testing.T) {
	ctx := media.WithCache(imageReferenceContext(t), &chunkerMediaCache{})
	run := func(t *testing.T, kind string, params, in map[string]any) []map[string]any {
		t.Helper()
		c, err := newChunkerByName(kind, params)
		if err != nil {
			t.Fatal(err)
		}
		out, err := (&imageUploadDecorator{inner: c}).Invoke(ctx, nil, in)
		if err != nil {
			t.Fatal(err)
		}
		return outputChunks(t, out)
	}
	refs := map[string]any{schema.ImageStrategyKey: schema.ImageReferences}
	p, _, err := parser.GetParser(utility.FileTypeMarkdown, nil)
	if err != nil {
		t.Fatal(err)
	}
	const image = "![diagram](data:image/png;base64," + pngBase64 + ")"
	for _, tc := range []struct{ kind, source, want string }{
		{ComponentNameTokenChunker, "**a🙂**" + image + "b", "a🙂b"},
		{ComponentNameGeneralChunker, "**a🙂**" + image + "b", "a🙂b"},
		{ComponentNameQAChunker, "What?\tFirst " + image + " final words", "First  final words"},
		{ComponentNameQAChunker, "What?\t" + image + "final words", "final words"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			result := p.ParseWithResult(parser.WithInlineImages(ctx), "a.md", []byte(tc.source))
			if result.Err != nil {
				t.Fatal(result.Err)
			}
			rows := run(t, tc.kind, map[string]any{schema.ImageStrategyKey: schema.ImageReferences, "delimiters": []string{"`\n`"}}, map[string]any{"name": "a.md", "file_type": "md", "json": result.JSON})
			if len(rows) != 1 || !strings.Contains(toString(rows[0]["text"]), tc.want) || len(entity.StoredChunkImageRefs(rows[0])) != 1 {
				t.Fatalf("lost paragraph or figure: %v", rows)
			}
			text := toString(rows[0]["text"])
			suffix := "b"
			if tc.kind == ComponentNameQAChunker {
				suffix = "final words"
				if strings.Contains(tc.want, "First") {
					suffix = " " + suffix
				}
			}
			if offset := entity.StoredChunkImageRefs(rows[0])[0].TextOffset; offset != visibleLength(strings.TrimSuffix(text, suffix)) {
				t.Errorf("figure at %d in %q, want before %q", offset, text, suffix)
			}
		})
	}
	t.Run("slide without text", func(t *testing.T) {
		page := run(t, ComponentNamePageChunker, map[string]any{schema.ForwardImageSource: true}, map[string]any{"name": "a.pptx", "file_type": "pptx", "json": []map[string]any{
			{"slide_number": 1, "doc_type_kwd": "image", "text": "diagram", "image": pngBase64},
			{"slide_number": 2, "doc_type_kwd": "text", "text": "next slide"},
		}})
		rows := run(t, ComponentNameTokenChunker, refs, map[string]any{"name": "a.pptx", "file_type": "pptx", "chunks": page})
		if len(rows) != 2 || len(entity.StoredChunkImageRefs(rows[0])) != 1 || !strings.Contains(toString(rows[0]["context_below"]), "diagram") || rows[1]["text"] != "next slide" {
			t.Errorf("lost or merged slide: %v", rows)
		}
	})
	t.Run("discarded delimiter", func(t *testing.T) {
		rows := run(t, ComponentNameTokenChunker, map[string]any{schema.ImageStrategyKey: schema.ImageReferences, "delimiters": []string{"`###`"}}, map[string]any{"name": "a.docx", "file_type": "docx", "json": []map[string]any{
			{"text": "alpha"}, {"text": "###"}, {"doc_type_kwd": "image", "text": "diagram", "image": pngBase64}, {"text": "beta"},
		}})
		if len(rows) != 2 || rows[0]["text"] != "alpha" || rows[1]["text"] != "beta" || len(entity.StoredChunkImageRefs(rows[1])) != 1 {
			t.Errorf("lost figure at delimiter: %v", rows)
		}
	})
	t.Run("standalone QA image", func(t *testing.T) {
		rows := run(t, ComponentNameQAChunker, refs, map[string]any{"name": "a.docx", "file_type": "docx", "json": []map[string]any{{"doc_type_kwd": "image", "text": "x\ty", "image": pngBase64}}})
		if len(rows) != 1 || rows[0]["text"] != "x\ty" {
			t.Errorf("caption parsed as QA: %v", rows)
		}
	})
}

func TestDocumentFigure(t *testing.T) {
	for _, tc := range []struct {
		mime string
		want bool
	}{
		{"image/svg+xml", false}, {"image/x-emf", false}, {"image/png", true}, {"image/tiff", true},
	} {
		item := schema.ChunkDoc{DocType: "image", MediaRef: &entity.MediaRef{MIME: tc.mime}}
		if isDocumentFigure(item) != tc.want {
			t.Errorf("reference eligibility for %s", tc.mime)
		}
	}
}

func TestDiscardedTextKeepsFigures(t *testing.T) {
	image := schema.ChunkDoc{DocType: "image", Image: pngBase64}
	items := []schema.ChunkDoc{{DocType: "text", Text: "###", Figures: []schema.ChunkFigure{{Source: &image}}}}
	delimiter := regexp.MustCompile("###")
	for name, docs := range map[string][]schema.ChunkDoc{
		"general":  splitGeneralUnits(items, delimiter, false),
		"markdown": splitMarkdownUnits(items, delimiter, false).chunks,
		"children": splitByChildren(items, nil, delimiter, false),
	} {
		if len(docs) != 1 || docs[0].Image != pngBase64 {
			t.Errorf("%s lost standalone image", name)
		}
	}
}

func TestTypedChunkKeepsFigures(t *testing.T) {
	source := &schema.ChunkDoc{DocType: "image", Image: pngBase64}
	row := schema.ChunkDoc{Text: "body", Figures: []schema.ChunkFigure{{Offset: 2, Source: source}}}
	up, err := decodeChunkerFromUpstream(map[string]any{"name": "typed.pptx", "chunks": []schema.ChunkDoc{row}})
	if err != nil || len(up.Chunks) != 1 || !reflect.DeepEqual(up.Chunks[0].Figures, row.Figures) {
		t.Fatalf("typed figures: %v %v", up.Chunks, err)
	}
}

func TestTitleFigureSourceBoundaries(t *testing.T) {
	image := schema.ChunkDoc{DocType: "image", Image: pngBase64, PageNumber: intPtr(2)}
	text := "Alpha\n\n\nBeta\nGamma"
	row := schema.ChunkDoc{Text: text, DocType: "text", Figures: []schema.ChunkFigure{{Source: &image, Offset: 12}}}
	body, figs := joinGroupText(recordsFromStructured([]schema.ChunkDoc{row}), map[int]bool{})
	if len(figs) != 1 || figs[0].Offset != 10 {
		t.Errorf("blank lines: %q %v", body, figs)
	}
	first := strings.Repeat("hello ", 85) + "end.\n"
	second := strings.Repeat("world ", 82) + "end.\n"
	rows := []schema.ChunkDoc{{Text: first, PageNumber: intPtr(1)}, image, {Text: second, PageNumber: intPtr(2)}}
	linked := detachFigures(rows, false)
	if len(linked) != 2 || len(linked[1].Figures) != 1 {
		t.Fatal("no leading page figure")
	}
	chunk := map[string]any{"text": first + second, schema.ChunkFiguresKey: shiftFigures(linked[1].Figures, visibleLength(first))}
	pieces := splitTitleChunkByCap(chunk, "", 128)
	if len(pieces) != 2 || pieces[0][schema.ChunkFiguresKey] != nil || pieces[1][schema.ChunkFiguresKey] == nil {
		t.Errorf("leading page image assigned to previous chunk")
	}
}

func TestImageOwnerWithRepeatedDelimiterText(t *testing.T) {
	c, err := newChunkerByName(ComponentNameGeneralChunker, map[string]any{schema.ImageStrategyKey: schema.ImageReferences, "delimiters": []string{"`z aX`", "`\nB`"}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := (&imageUploadDecorator{inner: c}).Invoke(imageReferenceContext(t), nil, map[string]any{
		"name": "a.docx", "file_type": "docx", "json": []map[string]any{
			{"text": "z aX a"}, {"doc_type_kwd": "image", "image": pngBase64}, {"text": "BC"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	docs := outputChunks(t, out)
	if len(docs) != 2 || docs[0]["text"] != "a" || docs[1]["text"] != "C" || len(entity.StoredChunkImageRefs(docs[0])) != 1 || len(entity.StoredChunkImageRefs(docs[1])) != 0 {
		t.Fatalf("delimiter owner %v", docs)
	}
}

func TestQAInlineFieldOffsets(t *testing.T) {
	ctx := imageReferenceContext(t)
	for _, sep := range []string{",", "\t"} {
		q, a := "before  after", "前  后"
		body := q + sep + a
		c, err := newChunkerByName(ComponentNameQAChunker, map[string]any{schema.ImageStrategyKey: schema.ImageReferences})
		if err != nil {
			t.Fatal(err)
		}
		out, err := (&imageUploadDecorator{inner: c}).Invoke(ctx, nil, map[string]any{
			"name": "a.md", "file_type": "md", "lang": "english", "json": []map[string]any{
				{"text": body}, {"doc_type_kwd": "image", "image": pngBase64, "text_offset": 7},
				{"doc_type_kwd": "image", "image": pngBase64, "text_offset": visibleLength(q + sep + "前 ")},
			}})
		if err != nil {
			t.Fatal(err)
		}
		rows := outputChunks(t, out)
		refs := entity.StoredChunkImageRefs(rows[0])
		if len(refs) != 2 || refs[0].TextOffset != 17 || refs[1].TextOffset != visibleLength("Question: "+q+"\tAnswer: 前 ") {
			t.Errorf("sep %q: %v %v", sep, rows[0]["text"], refs)
		}
	}
}

func TestMarkdownDelimiterOnlyFigures(t *testing.T) {
	cache := &chunkerMediaCache{}
	ctx := media.WithCache(imageReferenceContext(t), cache)
	items := []map[string]any{{"text": "CUT"}}
	for _, s := range []string{"first", "second"} {
		ref, err := cache.Put(ctx, "markdown", "image/png", []byte(s))
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, map[string]any{"text": s, "doc_type_kwd": "image", "media_ref": ref, "text_offset": 3})
	}
	c, err := newChunkerByName(ComponentNameGeneralChunker, map[string]any{schema.ImageStrategyKey: schema.ImageReferences, "delimiters": []string{"`CUT`"}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := (&imageUploadDecorator{inner: c}).Invoke(ctx, nil, map[string]any{"name": "a.md", "file_type": "md", "json": items})
	if err != nil {
		t.Fatal(err)
	}
	rows := outputChunks(t, out)
	if len(rows) != 2 || toString(rows[0]["img_id"]) == "" || toString(rows[1]["img_id"]) == "" || rows[0]["img_id"] == rows[1]["img_id"] {
		t.Fatalf("lost figures: %v", rows)
	}
}

func TestQAChunkerPDFLateFigures(t *testing.T) {
	ctx := imageReferenceContext(t)
	c := &QAChunkerComponent{}
	c.param.imageStrategy = schema.ImageReferences
	figure := func(caption, box string) schema.ChunkDoc {
		return schema.ChunkDoc{DocType: "image", Text: caption, Image: "YWJj", PDFPositions: []byte(box),
			Fields: map[string]any{"figure_caption": caption}}
	}
	items := []schema.ChunkDoc{
		{Text: "Q: Compare red, green.", PDFPositions: []byte("[[1,0,50,10,20]]")},
		{Text: "A: They differ in wavelength.", PDFPositions: []byte("[[3,0,50,10,20]]")},
		figure("second", "[[2,0,50,50,60]]"),
		figure("outside", "[[4,0,50,10,20]]"),
		figure("first", "[[2,0,50,10,20]]"),
	}
	out, err := (&imageUploadDecorator{inner: c}).Invoke(ctx, nil, map[string]any{
		"name": "manual.pdf", "file_type": "pdf", "lang": "english", "json": schema.ChunkDocsToMaps(items),
	})
	if err != nil {
		t.Fatal(err)
	}
	rows := outputChunks(t, out)
	if len(rows) != 2 || rows[0]["text"] != "Question: Compare red, green.\tAnswer: They differ in wavelength." ||
		rows[1]["doc_type_kwd"] != "image" {
		t.Fatalf("expected a completed pair and a standalone figure: %v", rows)
	}
	refs := entity.StoredChunkImageRefs(rows[0])
	between := visibleLength("Question: Compare red, green.")
	if len(refs) != 2 || refs[0].Caption != "first" || refs[1].Caption != "second" ||
		refs[0].TextOffset != between || refs[1].TextOffset != between {
		t.Fatalf("unexpected PDF reference order: %+v", refs)
	}
}

func TestQAChunkerPDFImageStrategies(t *testing.T) {
	ctx := imageReferenceContext(t)
	text := func(s string, page int) map[string]any {
		return map[string]any{"text": s, "doc_type_kwd": "text", "page_number": page}
	}
	figure := func(caption string, page int) map[string]any {
		return map[string]any{"doc_type_kwd": "image", "image": "YWJj", "text": caption, "figure_caption": caption, "page_number": page}
	}
	for _, strategy := range []string{schema.ImageStandard, schema.ImageReferences} {
		t.Run(strategy, func(t *testing.T) {
			c, err := NewQAChunker(map[string]any{"lang": "english", schema.ImageStrategyKey: strategy})
			if err != nil {
				t.Fatal(err)
			}
			for _, page := range []int{1, 2} {
				items := []map[string]any{
					text("Question: Unanswered?", 1), figure("unclaimed", 1),
					text("Question: What is shown?", 1), figure("Q: caption", 1), figure("Answer: caption", page),
					text("Answer: A circuit.", page),
				}
				out, err := (&imageUploadDecorator{inner: c}).Invoke(ctx, nil, map[string]any{"file_type": "pdf", "name": "manual.pdf", "json": items})
				if err != nil {
					t.Fatal(err)
				}
				rows := outputChunks(t, out)
				if strategy == schema.ImageReferences {
					if len(rows) != 2 || rows[0]["doc_type_kwd"] != "image" {
						t.Fatalf("unanswered figure should be standalone: %v", rows)
					}
					rows = rows[1:]
					refs := entity.StoredChunkImageRefs(rows[0])
					if len(refs) != 2 || refs[0].Caption != "Q: caption" || refs[1].Caption != "Answer: caption" {
						t.Fatalf("unexpected references: %+v", refs)
					}
				}
				if len(rows) != 1 || rows[0]["text"] != "Question: What is shown?\tAnswer: A circuit." {
					t.Fatalf("answer on page %d: %v", page, rows)
				}
			}
		})
	}
}
