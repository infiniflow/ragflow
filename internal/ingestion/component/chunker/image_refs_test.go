//go:build cgo

package chunker

import (
	"bytes"
	"context"
	"image/png"
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/chunkcache"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/ingestion/imageupload"
	"ragflow/internal/ingestion/task/indexdoc"
	"ragflow/internal/parser/media"
	"ragflow/internal/storage"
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
	pattern := compileDelimPattern(c.param.Delimiters)
	blocks := splitImageBlocks(units, nil, func(body []schema.ChunkDoc, sources [][]pdfSourceSpan) ([]schema.ChunkDoc, [][]pdfSourceSpan) {
		return c.mergePDFBody(body, sources, pattern, false)
	})
	if len(blocks) != 5 {
		t.Fatalf("blocks = %d, want 5", len(blocks))
	}
	if len(blocks[0].images) != 2 || len(blocks[1].images) != 0 {
		t.Fatalf("figure ownership crossed the overlap: %#v", blocks)
	}
	assembleImageBlock(&blocks[0])
	refs := blocks[0].images
	if refs[0].ref.TextOffset != 0 || refs[0].figure.Text != "opening figure" ||
		!strings.HasPrefix(string([]rune(blocks[0].chunk.Text)[refs[1].ref.TextOffset:]), "boundary figure") {
		t.Fatalf("page front or boundary anchor changed: %#v", refs)
	}
	if blocks[2].chunk.DocType != "table" || blocks[3].chunk.DocType != "image" ||
		len(blocks[4].images) != 0 {
		t.Fatalf("table and orphan figure must keep their place: %#v", blocks[2:])
	}
}

type pdfTestJournal struct {
	chunkcache.Store
	writes []string
}

func (j *pdfTestJournal) SAdd(_ context.Context, key, value string) bool {
	j.writes = append(j.writes, key+":"+value)
	return true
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
	store := storage.NewMemoryStorage()
	if err := store.Put(ctx, "kb", "sample.pdf", newGeneralPDFChildPreviewFixture(t)); err != nil {
		t.Fatal(err)
	}
	previousStorage, previousUploader := component.SetStorageFactoryOverride, ChunkImageUploader
	component.SetStorageFactoryOverride = func() storage.Storage { return store }
	ChunkImageUploader = component.DefaultImageUploader
	t.Cleanup(func() {
		component.SetStorageFactoryOverride = previousStorage
		ChunkImageUploader = previousUploader
	})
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
			journal := &pdfTestJournal{}
			run := &imageupload.Run{Task: &entity.IngestionTask{ID: "task", DocumentID: "doc", DatasetID: "kb", PipelineLogID: &tc.name}, Cache: journal}
			c, err := tc.newChunker(map[string]any{schema.ImageStrategyKey: schema.ImageReferences})
			if err != nil {
				t.Fatal(err)
			}
			source := maps.Clone(input)
			source["json"] = []map[string]any{block(tc.first, "text", 210, 228), block(tc.second, "text", 300, 325), figureOne, figureTwo}
			out, err := (&imageUploadDecorator{inner: c}).Invoke(imageupload.WithRun(ctx, run), nil, source)
			if err != nil {
				t.Fatal(err)
			}
			rows := outputChunks(t, out)
			if len(rows) != 2 || len(journal.writes) != 2 {
				t.Fatalf("got %d chunks and %d uploads", len(rows), len(journal.writes))
			}
			for i, caption := range []string{"图 1 队列", "图 2 超时"} {
				refs := entity.StoredChunkImageRefs(rows[i])
				if len(refs) != 1 || refs[0].Caption != caption || !strings.HasPrefix(string([]rune(rows[i]["text"].(string))[refs[0].TextOffset:]), caption) {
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
		journal := &pdfTestJournal{}
		logID := "cached"
		run := &imageupload.Run{Task: &entity.IngestionTask{ID: "task", DocumentID: "doc", DatasetID: "kb", PipelineLogID: &logID}, Cache: journal}
		c, err := NewGeneralChunker(map[string]any{schema.ImageStrategyKey: schema.ImageReferences})
		if err != nil {
			t.Fatal(err)
		}
		out, err := c.Invoke(imageupload.WithRun(media.WithCache(ctx, cache), run), nil, map[string]any{
			"name": "missing.pdf", "file_type": "pdf", "bucket": "kb", "path": "missing.pdf",
			"json": []map[string]any{{"text": "body", "doc_type_kwd": "text", "page_number": 1}, cached, omitted},
		})
		if err != nil {
			t.Fatal(err)
		}
		rows := outputChunks(t, out)
		if len(rows) != 1 || cache.gets != 1 || len(journal.writes) != 1 {
			t.Fatalf("got %d chunks, %d cache reads and %d uploads", len(rows), cache.gets, len(journal.writes))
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
		out, err := c.Invoke(imageupload.WithRun(ctx, &imageupload.Run{}), nil, input)
		if err != nil {
			t.Fatal(err)
		}
		rows := outputChunks(t, out)
		if len(rows) == 0 {
			t.Fatal("missing standard chunks")
		}
		for _, row := range rows {
			if entity.HasChunkImageRefs(row) || row[schema.ParentImageIdentityKey] != nil {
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
		run := &imageupload.Run{Task: &entity.IngestionTask{DocumentID: "doc", DatasetID: "kb"}}
		in := maps.Clone(input)
		in["json"] = []map[string]any{block("text", "text", 210, 228), missing}
		if _, err := c.Invoke(imageupload.WithRun(ctx, run), nil, in); err == nil {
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
			journal := &pdfTestJournal{}
			runID := tc.name
			run := &imageupload.Run{Task: &entity.IngestionTask{ID: "task", DocumentID: "doc", DatasetID: "kb", PipelineLogID: &runID}, Cache: journal}
			chunker, err := tc.newChunker(map[string]any{
				schema.ImageStrategyKey: schema.ImageReferences,
				"children_delimiters":   tc.children,
				"hierarchy":             1, "levels": [][]string{{"^Chapter"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			output, err := (&imageUploadDecorator{inner: chunker}).Invoke(imageupload.WithRun(ctx, run), nil, input)
			if err != nil {
				t.Fatal(err)
			}
			chunks := outputChunks(t, output)
			if _, err := indexdoc.ProcessChunksForPipeline(chunks, "doc", "sample.pdf", time.Now()); err != nil {
				t.Fatal(err)
			}
			parents := indexdoc.MaterializeParentChunks("kb", chunks)
			owner := chunks[0]
			if chunks[0]["img_id"] != "kb-"+chunks[0]["id"].(string) {
				t.Errorf("missing text preview for %s", chunks[0]["id"])
			}
			if len(tc.children) > 0 {
				if len(parents) != 1 || len(chunks) != 6 {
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
			if len(journal.writes) != 2 {
				t.Fatalf("logged %d image writes, want 2", len(journal.writes))
			}
			text := owner["content_with_weight"].(string)
			if want := "段 A😊\n图 1 队列\n段 B\n图 2 超时\n视觉描述\n段 C"; strings.TrimSuffix(text, "\n") != want {
				t.Fatalf("content = %q, want %q", text, want)
			}
			refs := entity.StoredChunkImageRefs(owner)
			if len(refs) != 2 || refs[0].ImageID == refs[1].ImageID {
				t.Fatalf("refs = %#v", refs)
			}
			for i, ref := range refs {
				if !strings.HasPrefix(string([]rune(text)[ref.TextOffset:]), ref.Caption) || ref.Page != 1 {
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
	store := storage.NewMemoryStorage()
	previous := component.SetStorageFactoryOverride
	component.SetStorageFactoryOverride = func() storage.Storage { return store }
	t.Cleanup(func() { component.SetStorageFactoryOverride = previous })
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
			journal := &pdfTestJournal{}
			run := &imageupload.Run{Task: &entity.IngestionTask{ID: "task", DocumentID: "doc", DatasetID: "kb", PipelineLogID: &tc.name}, Cache: journal}
			c, err := tc.newChunker(map[string]any{schema.ImageStrategyKey: schema.ImageReferences, "hierarchy": 1, "levels": [][]string{{"^Chapter"}}})
			if err != nil {
				t.Fatal(err)
			}
			input := map[string]any{"name": "a.pdf", "file_type": "pdf", "json": tc.items}
			out, err := c.Invoke(imageupload.WithRun(ctx, run), nil, input)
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
					if ref.Caption != "图"+string(rune('0'+count)) || !strings.HasPrefix(string([]rune(row["text"].(string))[ref.TextOffset:]), ref.Caption) {
						t.Fatalf("bad anchor %v in %v", ref, row["text"])
					}
				}
			}
			if len(journal.writes) != count {
				t.Fatalf("registered %d, want %d", len(journal.writes), count)
			}
		})
	}
}

func imageReferenceContext(t *testing.T) context.Context {
	t.Helper()
	store := storage.NewMemoryStorage()
	previous := component.SetStorageFactoryOverride
	component.SetStorageFactoryOverride = func() storage.Storage { return store }
	t.Cleanup(func() { component.SetStorageFactoryOverride = previous })
	logID := t.Name()
	return imageupload.WithRun(withIngestionGlobals(t, "kb", "doc"), &imageupload.Run{
		Task: &entity.IngestionTask{ID: "task", DocumentID: "doc", DatasetID: "kb", PipelineLogID: &logID}, Cache: &pdfTestJournal{},
	})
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
			out, err := c.Invoke(ctx, nil, input)
			if err != nil {
				t.Fatal(err)
			}
			hits := 0
			rows := outputChunks(t, out)
			for _, row := range rows {
				if len(entity.StoredChunkImageRefs(row)) == 1 {
					hits++
					if !strings.Contains(row["text"].(string), "finish\nonly caption") {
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
	if len(rows) != 2 || rows[1]["id"] != nil || rows[1]["image"] == nil || intermediate["name"] != "slides.pdf" || intermediate["lang"] != "english" {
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
	out, err := c.Invoke(ctx, nil, input)
	if err != nil {
		t.Fatal(err)
	}
	rows := outputChunks(t, out)
	hits := 0
	for _, row := range rows {
		if len(entity.StoredChunkImageRefs(row)) == 1 {
			hits++
			if !strings.Contains(row["text"].(string), "last\ncaption") {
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
	blocks := c.qaImageBlocks([]schema.ChunkDoc{questions, figure}, "english", "pdf")
	if len(blocks) != 2 || len(blocks[0].images) != 0 || len(blocks[1].images) != 1 {
		t.Fatal("figure should belong to the second pair only")
	}
	expected := c.qaChunks(extractQAJSON([]schema.ChunkDoc{questions}, "pdf"), "english")
	assembleImageBlock(&blocks[1])
	got := blocks[1].chunk
	if got.Text != "Question: two\tAnswer: second answer\nfigure" || got.ContentLtks != expected[1].ContentLtks || got.ContentSmLtks != expected[1].ContentSmLtks {
		t.Errorf("QA format or question tokens changed: %v", got)
	}
	figure.PDFPositions = nil
	blocks = c.qaImageBlocks([]schema.ChunkDoc{questions, figure}, "english", "pdf")
	if len(blocks) != 3 || blocks[2].chunk.DocType != "image" {
		t.Fatal("unlocated figure must stay separate")
	}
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
		journal := &pdfTestJournal{}
		run := &imageupload.Run{Task: &entity.IngestionTask{ID: "task", DatasetID: "kb", DocumentID: "doc", PipelineLogID: &kind}, Cache: journal}
		comp, err := newChunkerByName(kind, map[string]any{schema.ImageStrategyKey: schema.ImageReferences, "chunk_token_size": 512})
		if err != nil {
			t.Fatal(err)
		}
		output, err := comp.Invoke(imageupload.WithRun(ctx, run), nil, map[string]any{"name": "sample." + format, "file_type": format, "json": items})
		if err != nil {
			t.Fatal(err)
		}
		return outputChunks(t, output)
	}
	image := func(label string) map[string]any {
		return map[string]any{"text": label, "doc_type_kwd": "image", "figure_caption": label}
	}
	for _, format := range []string{"docx", "html", "markdown", "epub"} {
		for _, kind := range []string{ComponentNameTokenChunker, ComponentNameGeneralChunker, ComponentNameOneChunker} {
			t.Run(kind+"/"+format, func(t *testing.T) {
				rows := invoke(kind, format, []map[string]any{text("A🙂"), image("图一"), text("B"), image("图二"), text("C")})
				if len(rows) != 1 {
					t.Fatalf("chunks: %#v", rows)
				}
				refs := entity.StoredChunkImageRefs(rows[0])
				body := rows[0]["text"].(string)
				if len(refs) != 2 || refs[0].ImageID == refs[1].ImageID || rows[0]["media_ref"] != nil || rows[0]["image"] != nil {
					t.Fatalf("chunk: %#v", rows[0])
				}
				for i, caption := range []string{"图一", "图二"} {
					offset := refs[i].TextOffset
					if offset < 0 || offset >= len([]rune(body)) || !strings.HasPrefix(string([]rune(body)[offset:]), caption) || strings.Count(body, caption) != 1 {
						t.Fatalf("body %q, references %#v", body, refs)
					}
				}
				if a, b, c := strings.Index(body, "图一"), strings.Index(body, "B"), strings.Index(body, "图二"); a < 0 || a >= b || b >= c {
					t.Fatalf("source order changed: %q", body)
				}
			})
		}
	}
	t.Run("table ownership", func(t *testing.T) {
		rows := invoke(ComponentNameTokenChunker, "docx", []map[string]any{
			{"doc_type_kwd": "table", "text": "<table>cell</table>", "source_table_id": "t"},
			{"doc_type_kwd": "image", "text": "cell picture", "parent_table_id": "t", "row_index": 0, "column_index": 1, "media_order": 2},
			text("after table"),
		})
		if len(rows) != 2 || entity.HasChunkImageRefs(rows[1]) {
			t.Fatalf("chunks: %v", rows)
		}
		refs := entity.StoredChunkImageRefs(rows[0])
		if len(refs) != 1 || refs[0].TableID != "t" || refs[0].RowIndex == nil || *refs[0].RowIndex != 0 || refs[0].ColumnIndex == nil || *refs[0].ColumnIndex != 1 || refs[0].MediaOrder != 2 {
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
		if err := item.SetExtraValue("slide_number", 1); err != nil {
			t.Fatal(err)
		}
		items = append(items, item)
	}
	refs := make(map[int][]imageAttachment)
	chunks := buildSlideChunks(items, 40, refs)
	if len(chunks) < 2 || len(refs) != 2 || len(refs[0]) != 1 || len(refs[len(chunks)-1]) != 1 {
		t.Fatalf("%d chunks, images: %#v", len(chunks), refs)
	}
	for i, images := range refs {
		if images[0].offset > len(chunks[i].Text) {
			t.Fatalf("offset outside chunk %d", i)
		}
	}
}
