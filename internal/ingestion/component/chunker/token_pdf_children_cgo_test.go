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
	"image/color"
	"image/png"
	"reflect"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/ingestion/task/indexdoc"
	"ragflow/internal/storage"
)

func TestTokenPDFChildrenPreviews(t *testing.T) {
	// Red, green and blue markers occupy the alpha, beta and gamma regions.
	data := newGeneralPDFChildPreviewFixture(t)
	ctx := withIngestionGlobals(t, "token-preview-test", "doc-token-1")
	store := storage.NewMemoryStorage()
	if err := store.Put(ctx, "token-preview-test", "source.pdf", data); err != nil {
		t.Fatal(err)
	}
	previousStorage, previousUploader := component.SetStorageFactoryOverride, ChunkImageUploader
	component.SetStorageFactoryOverride = func() storage.Storage { return store }
	ChunkImageUploader = component.DefaultImageUploader
	t.Cleanup(func() {
		component.SetStorageFactoryOverride = previousStorage
		ChunkImageUploader = previousUploader
	})

	inputs := map[string]any{
		"name": "source.pdf", "file_type": "pdf", "output_format": "json",
		"bucket": "token-preview-test", "path": "source.pdf",
		"json": []map[string]any{{
			"text": "alpha#beta#gamma", "doc_type_kwd": "text",
			"positions": [][]float64{{1, 90, 400, 200, 500}},
		}},
	}
	run := func(children []string) []map[string]any {
		t.Helper()
		inner, err := NewTokenChunker(map[string]any{
			"chunk_token_size":    512,
			"delimiters":          []string{"#"},
			"children_delimiters": children,
		})
		if err != nil {
			t.Fatal(err)
		}
		chunker := &imageUploadDecorator{inner: inner}
		out, err := chunker.Invoke(ctx, nil, inputs)
		if err != nil {
			t.Fatal(err)
		}
		return outputChunks(t, out)
	}

	want := []string{"alpha#", "beta#", "gamma"}
	chunks := run([]string{"#"})
	if len(chunks) != len(want) {
		t.Fatalf("got %d chunks, want %d: %#v", len(chunks), len(want), chunks)
	}
	heights := make([]int, len(chunks))
	for i, chunk := range chunks {
		text, _ := chunk["text"].(string)
		if text != want[i] {
			t.Fatalf("chunk %d text = %q, want %q", i, text, want[i])
		}
		id, _ := chunk["id"].(string)
		if id != common.ChunkID("doc-token-1", text) {
			t.Errorf("chunk %d stale id %q for %q", i, id, text)
		}
		preview, err := store.Get(ctx, "token-preview-test", id)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(preview))
		if err != nil {
			t.Fatal(err)
		}
		heights[i] = img.Bounds().Dy()
		markers := []color.RGBA{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}}
		found := make(map[color.RGBA]bool)
		for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
			for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
				found[color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)] = true
			}
		}
		for marker, pixel := range markers {
			if found[pixel] != (marker == i) {
				t.Errorf("child %d marker %d present = %v, want %v", i, marker, found[pixel], marker == i)
			}
		}
	}

	if _, err := indexdoc.ProcessChunksForPipeline(chunks, "doc-token-1", "source.pdf", time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	parents := indexdoc.MaterializeParentChunks("token-preview-test", chunks)
	if len(parents) != 1 || parents[0]["content_with_weight"] != "alpha#beta#gamma" {
		t.Fatalf("unexpected parent rows: %#v", parents)
	}

	unsplit := run(nil)
	if len(unsplit) != 1 {
		t.Fatalf("unsplit chunks = %d, want 1", len(unsplit))
	}
	parentPreview, err := store.Get(ctx, "token-preview-test", unsplit[0]["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(parentPreview))
	if err != nil {
		t.Fatal(err)
	}
	for i, h := range heights {
		if h >= cfg.Height {
			t.Errorf("child %d preview height = %d, want smaller than unsplit height %d", i, h, cfg.Height)
		}
	}
}

func TestTokenChunkerCRLFFigureOffsetProjection(t *testing.T) {
	ctx := imageReferenceContext(t)
	c, err := NewTokenChunker(map[string]any{
		"chunk_token_size":      512,
		"delimiters":            []string{"`#`"},
		schema.ImageStrategyKey: schema.ImageReferences,
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := (&imageUploadDecorator{inner: c}).Invoke(ctx, nil, map[string]any{
		"name":          "fig.docx",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "A\r\n#B", "doc_type_kwd": "text"},
			{"doc_type_kwd": "image", "image": pngBase64, "text_offset": 3},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rows := outputChunks(t, out)
	if want := []string{"A", "B"}; !reflect.DeepEqual(chunkTexts(rows), want) {
		t.Fatalf("texts = %q, want %q", chunkTexts(rows), want)
	}
	if refs0 := entity.StoredChunkImageRefs(rows[0]); len(refs0) != 1 {
		t.Fatalf("expected figure attached to chunk 0 (A), got chunk0=%v chunk1=%v", refs0, entity.StoredChunkImageRefs(rows[1]))
	}
	if refs1 := entity.StoredChunkImageRefs(rows[1]); len(refs1) != 0 {
		t.Fatalf("figure leaked onto chunk 1 (B): %v", refs1)
	}
}
