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
	"errors"
	"image/png"
	"sync/atomic"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/parser/media"
	"ragflow/internal/storage"
)

func TestGeneralPDFContextOnlyMedia(t *testing.T) {
	data := newGeneralPDFChildPreviewFixture(t)
	for _, kind := range []string{"image", "table"} {
		scenarios := []string{"crop", "retry upload", "no context", "no source", "missing source", "invalid pdf", "missing page"}
		if kind == "image" {
			scenarios = append(scenarios, "cached preview")
		}
		for _, scenario := range scenarios {
			t.Run(kind+"/"+scenario, func(t *testing.T) {
				ctx := withIngestionGlobals(t, "context-test", "doc-1")
				store := storage.NewMemoryStorage()
				previousStorage, previousUploader := component.SetStorageFactoryOverride, ChunkImageUploader
				component.SetStorageFactoryOverride = func() storage.Storage { return store }
				ChunkImageUploader = component.DefaultImageUploader
				t.Cleanup(func() {
					component.SetStorageFactoryOverride = previousStorage
					ChunkImageUploader = previousUploader
				})
				if scenario == "retry upload" {
					var failed atomic.Bool
					ChunkImageUploader = func(ctx context.Context, kbID, chunkID string, data []byte) (string, error) {
						if chunkID != common.ChunkID("doc-1", "before.") && failed.CompareAndSwap(false, true) {
							return "", errors.New("temporary upload failure")
						}
						return component.DefaultImageUploader(ctx, kbID, chunkID, data)
					}
				}
				page := 1
				if scenario == "missing page" {
					page = 99
				}
				inputs := map[string]any{
					"name": "source.pdf", "file_type": "pdf", "output_format": "json",
					"json": []map[string]any{
						{"text": "before.", "doc_type_kwd": "text", "positions": [][]int{{1, 90, 400, 100, 120}}},
						{"text": "", "doc_type_kwd": kind, "positions": [][]int{{page, 90, 400, 200, 300}}},
					},
				}
				if scenario == "cached preview" {
					cache := &chunkerMediaCache{}
					ctx = media.WithCache(ctx, cache)
					pngData, err := base64.StdEncoding.DecodeString(pngBase64)
					if err != nil {
						t.Fatal(err)
					}
					ref, err := cache.Put(ctx, "pdf", "image/png", pngData)
					if err != nil {
						t.Fatal(err)
					}
					item := inputs["json"].([]map[string]any)[1]
					item["media_ref"], item["media_preview"] = ref, true
				} else if scenario != "no source" {
					inputs["bucket"], inputs["path"] = "context-test", "source.pdf"
					if scenario != "missing source" {
						pdf := data
						if scenario == "invalid pdf" {
							pdf = []byte("%PDF-invalid")
						}
						if err := store.Put(ctx, "context-test", "source.pdf", pdf); err != nil {
							t.Fatal(err)
						}
					}
				}
				contextSize := 64
				if scenario == "no context" {
					contextSize = 0
				}
				inner, err := NewGeneralChunker(map[string]any{"image_context_size": contextSize, "table_context_size": contextSize})
				if err != nil {
					t.Fatal(err)
				}
				out, err := (&imageUploadDecorator{inner: inner}).Invoke(ctx, nil, inputs)
				if err != nil {
					t.Fatal(err)
				}
				chunks := outputChunks(t, out)
				want := 1
				if scenario == "crop" || scenario == "retry upload" || scenario == "cached preview" {
					want = 2
				}
				if len(chunks) != want {
					t.Fatalf("chunks = %d, want %d: %#v", len(chunks), want, chunks)
				}
				if want == 1 {
					if chunks[0]["text"] != "before." || chunks[0]["doc_type_kwd"] != "text" {
						t.Fatalf("unexpected remaining text: %#v", chunks)
					}
					return
				}
				media := chunks[1]
				if media["doc_type_kwd"] != kind || media["text"] != "before." {
					t.Errorf("media lost its type or context: %#v", media)
				}
				id, _ := media["id"].(string)
				if media["img_id"] != "context-test-"+id || media["image"] != nil {
					t.Errorf("media was not uploaded correctly: %#v", media)
				}
				preview, err := store.Get(ctx, "context-test", id)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := png.DecodeConfig(bytes.NewReader(preview)); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}
