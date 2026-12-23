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
	"errors"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"ragflow/internal/common"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/storage"
)

func TestGeneralChunkerPDFContinuesWhenStorageResolutionFails(t *testing.T) {
	previousResolver := component.ResolveDocumentStorageOverride
	component.ResolveDocumentStorageOverride = func(string) (*component.DocumentStorageRef, error) {
		return nil, errors.New("storage unavailable")
	}
	t.Cleanup(func() { component.ResolveDocumentStorageOverride = previousResolver })

	core, logs := observer.New(zap.WarnLevel)
	originalLogger := common.Logger
	common.Logger = zap.New(core)
	t.Cleanup(func() { common.Logger = originalLogger })

	chunker, err := NewGeneralChunker(nil)
	if err != nil {
		t.Fatalf("NewGeneralChunker: %v", err)
	}
	out, err := chunker.Invoke(t.Context(), nil, map[string]any{
		"name":          "document.pdf",
		"file_type":     "pdf",
		"doc_id":        "doc-with-missing-storage",
		"output_format": "json",
		"json":          []map[string]any{{"text": "body", "doc_type_kwd": "text", "_pdf_positions": [][]int{{1, 10, 100, 10, 30}}}},
	})
	if err != nil {
		t.Fatalf("GeneralChunker.Invoke: %v", err)
	}
	if logs.FilterMessage("GeneralChunker: could not open PDF for on-demand cropping").Len() != 1 {
		t.Fatalf("logs = %v, want PDF open warning", logs.All())
	}
	chunks := outputChunks(t, out)
	if len(chunks) != 1 || chunks[0]["text"] != "body" {
		t.Fatalf("chunks = %#v, want body chunk after crop fallback", chunks)
	}
}

func TestGeneralChunkerSkipsPDFStorageWithoutPendingCrops(t *testing.T) {
	previous := component.ResolveDocumentStorageOverride
	component.ResolveDocumentStorageOverride = func(string) (*component.DocumentStorageRef, error) {
		t.Error("unexpected PDF source read")
		return nil, errors.New("unexpected PDF source read")
	}
	t.Cleanup(func() { component.ResolveDocumentStorageOverride = previous })
	cache := &chunkerMediaCache{}
	ref, err := cache.Put(t.Context(), "pdf", "image/png", []byte("cached"))
	if err != nil {
		t.Fatal(err)
	}
	comp, err := NewGeneralChunker(nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = comp.Invoke(t.Context(), nil, map[string]any{
		"file_type": "pdf", "name": "fig.pdf", "doc_id": "doc", "json": []map[string]any{
			{"doc_type_kwd": "text", "text": "body"},
			{"doc_type_kwd": "image", "text": "diagram", "media_ref": ref, "media_preview": true, "_pdf_positions": [][]int{{1, 10, 100, 10, 100}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPDFPreviewUsesMergedChunks(t *testing.T) {
	store := storage.NewMemoryStorage()
	if err := store.Put(t.Context(), "kb", "source.pdf", newGeneralPDFChildPreviewFixture(t)); err != nil {
		t.Fatal(err)
	}
	prev := component.SetStorageFactoryOverride
	reads := 0
	component.SetStorageFactoryOverride = func() storage.Storage {
		reads++
		return store
	}
	t.Cleanup(func() { component.SetStorageFactoryOverride = prev })

	components := titleFamilyComponents(t)
	for _, name := range []string{ComponentNameGeneralChunker, ComponentNameTokenChunker, ComponentNameOneChunker} {
		comp, err := newChunkerByName(name, nil)
		if err != nil {
			t.Fatal(err)
		}
		components = append(components, titleFamilyCase{name, comp})
	}
	for _, tc := range components {
		t.Run(tc.name, func(t *testing.T) {
			reads = 0
			out, err := tc.comp.Invoke(t.Context(), nil, map[string]any{
				"name": "source.pdf", "file_type": "pdf", "bucket": "kb", "path": "source.pdf",
				"json": []map[string]any{
					{"doc_type_kwd": "text", "text": "first"},
					{"doc_type_kwd": "text", "text": "second", "img_id": "existing", "_pdf_positions": [][]int{{1, 90, 400, 200, 300}}},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			chunks := outputChunks(t, out)
			if len(chunks) != 1 || chunks[0]["_pdf_positions"] == nil {
				t.Fatalf("expected a merged positioned chunk, got %v", chunks)
			}
			if chunks[0]["img_id"] == "existing" {
				if reads != 0 {
					t.Fatalf("reopened the PDF for a retained preview: %d reads", reads)
				}
				return
			}
			img, _ := chunks[0]["image"].(string)
			if img == "" || reads != 1 {
				t.Fatalf("expected a new preview from one PDF read, got %d reads, image length %d", reads, len(img))
			}
			// The second source rectangle contains only the red fixture marker.
			preview, ok := decodeMarkdownImage(img)
			if !ok {
				t.Fatal("undecodable PDF preview")
			}
			red := false
			for y := 0; y < preview.Bounds().Dy(); y++ {
				for x := 0; x < preview.Bounds().Dx(); x++ {
					r, g, b, _ := preview.At(x, y).RGBA()
					if r == 65535 && g == 0 && b == 0 {
						red = true
					}
					if r == 0 && (g == 65535 || b == 65535) {
						t.Fatal("preview includes an unrelated region")
					}
				}
			}
			if !red {
				t.Fatal("missing second source region in preview")
			}
		})
	}
}
