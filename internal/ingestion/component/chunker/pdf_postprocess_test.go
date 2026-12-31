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

package chunker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	medialib "ragflow/internal/parser/media"
	"ragflow/internal/parser/parser"
)

func TestPDFTableNotesDoNotHideCellsDuringChunking(t *testing.T) {
	result := parser.NewPDFParser().NormalizeResult(t.Context(), "sample.pdf", parser.ParseResult{JSON: []parser.DocItem{
		parser.TableItem{Table: &entity.TableData{Grid: [][]entity.TableCell{{{Text: "Cell value"}}}}, Extra: map[string]any{"text": "Footnote"}},
	}})
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	component, err := NewGeneralChunker(map[string]any{"chunk_token_size": 512})
	if err != nil {
		t.Fatal(err)
	}
	out, err := component.Invoke(t.Context(), nil, map[string]any{"name": "sample.pdf", "file_type": "pdf", "output_format": "json", "json": result.JSON})
	if err != nil {
		t.Fatal(err)
	}
	var text string
	for _, chunk := range out["chunks"].([]map[string]any) {
		value, _ := chunk["text"].(string)
		text += value
	}
	for _, want := range []string{"Cell value", "Footnote"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %q", want, text)
		}
	}
}

type mapMediaCache struct {
	entries map[string][]byte
}

func (c *mapMediaCache) Put(_ context.Context, format, mime string, data []byte) (entity.MediaRef, error) {
	if c.entries == nil {
		c.entries = make(map[string][]byte)
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	c.entries[digest] = append([]byte(nil), data...)
	return entity.MediaRef{
		Format: format,
		Kind:   entity.MediaKindKV,
		Scope:  "run-pdf",
		SHA256: digest,
		MIME:   mime,
		Size:   int64(len(data)),
	}, nil
}

func (c *mapMediaCache) Get(_ context.Context, ref entity.MediaRef) ([]byte, error) {
	return append([]byte(nil), c.entries[ref.SHA256]...), nil
}

// TestGeneralChunkerUploadsPDFFiguresWithVisionDisabled verifies that AVIF,
// comment-prefixed SVG, and EMF PDF figures cached via media.Sink survive
// GeneralChunker with vision disabled and upload to a non-empty img_id.
func TestGeneralChunkerUploadsPDFFiguresWithVisionDisabled(t *testing.T) {
	avif, err := os.ReadFile("../testdata/chart.avif")
	if err != nil {
		t.Fatal(err)
	}
	commentedSVG := []byte(`<!-- chart --><svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>`)
	emf, err := os.ReadFile("../../../parser/media/testdata/metafile_test.emf")
	if err != nil {
		t.Fatal(err)
	}

	prevUploader := ChunkImageUploader
	uploaded := make(map[string][]byte)
	ChunkImageUploader = func(_ context.Context, kbID, key string, data []byte) (string, error) {
		uploaded[key] = append([]byte(nil), data...)
		return kbID + "-" + key, nil
	}
	t.Cleanup(func() { ChunkImageUploader = prevUploader })

	for _, tc := range []struct {
		name    string
		data    []byte
		wantPNG bool
	}{
		{"avif", avif, false},
		{"commented svg", commentedSVG, false},
		{"emf", emf, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clear(uploaded)
			cache := &mapMediaCache{}
			ctx := medialib.WithCache(t.Context(), cache)
			sink := medialib.NewSink(ctx, "pdf", medialib.NewBudget())
			ref, err := sink.Resolve(tc.name, medialib.Size(len(tc.data)), func() (string, []byte, bool) {
				mime := medialib.DetectImageOrMetafileMIME(tc.data)
				return mime, tc.data, mime != ""
			})
			if err != nil || ref == nil {
				t.Fatalf("sink.Resolve(%s): ref=%v err=%v", tc.name, ref, err)
			}

			comp, err := NewGeneralChunker(map[string]any{"chunk_token_size": 512})
			if err != nil {
				t.Fatalf("NewGeneralChunker: %v", err)
			}
			out, err := (&imageUploadDecorator{inner: comp}).Invoke(ctx, nil, map[string]any{
				"name":          "sample.pdf",
				"file_type":     "pdf",
				"output_format": "json",
				"kb_id":         testKBID,
				"json": []parser.DocItem{
					parser.DocItemFromMap(map[string]any{"doc_type_kwd": "image", "text": "chart", "media_ref": ref}),
				},
			})
			if err != nil {
				t.Fatalf("GeneralChunker upload: %v", err)
			}
			chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
			if !ok {
				t.Fatalf("chunks not []map[string]any: %T", out["chunks"])
			}
			images := uploadedMediaChunks(t, chunks)
			if len(images) != 1 {
				t.Fatalf("image chunks = %d, want 1", len(images))
			}
			id, _ := images[0]["id"].(string)
			gotBytes := uploaded[id]
			wantBytes := tc.data
			if tc.wantPNG || ref.MIME == "image/png" {
				// The sink can rasterize a figure before the chunker reads it.
				wantBytes = cache.entries[ref.SHA256]
				if !bytes.HasPrefix(wantBytes, []byte("\x89PNG")) {
					t.Fatalf("cached %s: want PNG bytes, got %d bytes", tc.name, len(wantBytes))
				}
			}
			if !bytes.Equal(gotBytes, wantBytes) {
				t.Fatalf("uploaded %s: got %d bytes, want %d", tc.name, len(gotBytes), len(wantBytes))
			}
		})
	}
}
