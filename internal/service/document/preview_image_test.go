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

package document

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"golang.org/x/image/tiff"

	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
)

func makePreviewTIFF(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	img.Set(1, 0, color.RGBA{G: 255, A: 255})
	var encoded bytes.Buffer
	if err := tiff.Encode(&encoded, img, nil); err != nil {
		t.Fatalf("encode TIFF fixture: %v", err)
	}
	return encoded.Bytes()
}

func TestConvertTIFFToPNG(t *testing.T) {
	data, converted, err := convertTIFFToPNG(makePreviewTIFF(t))
	if err != nil {
		t.Fatalf("convertTIFFToPNG() error = %v", err)
	}
	if !converted {
		t.Fatal("convertTIFFToPNG() did not recognize TIFF")
	}
	if !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("converted payload is not PNG: %x", data[:min(len(data), 8)])
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode converted PNG: %v", err)
	}
	if got := img.Bounds().Size(); got.X != 2 || got.Y != 1 {
		t.Fatalf("converted dimensions = %v, want 2x1", got)
	}
}

func TestConvertTIFFToPNGLeavesOtherImagesUnchanged(t *testing.T) {
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	data, converted, err := convertTIFFToPNG(encoded.Bytes())
	if err != nil || converted {
		t.Fatalf("convertTIFFToPNG(PNG) = converted %v, error %v", converted, err)
	}
	if !bytes.Equal(data, encoded.Bytes()) {
		t.Fatal("PNG payload was modified")
	}
}

func TestConvertTIFFToPNGRecognizesBothByteOrders(t *testing.T) {
	for _, data := range [][]byte{[]byte("II*\x00invalid"), []byte("MM\x00*invalid")} {
		_, converted, err := convertTIFFToPNG(data)
		if !converted || err == nil {
			t.Fatalf("TIFF header %x: converted = %v, error = %v", data[:4], converted, err)
		}
	}
}

func TestGetDocumentPreviewConvertsStoredTIFF(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	store := useFakeStorage(t)
	insertTestKB(t, "kb-preview-tiff", "tenant-1", 1, 0, 0)

	name := "scan.tif"
	location := "scan.tif"
	if err := db.Create(&entity.Document{
		ID: "doc-preview-tiff", KbID: "kb-preview-tiff", UserID: "user-1", CreatedBy: "user-1",
		ParserID: "naive", ParserConfig: entity.JSONMap{}, Name: &name, Location: &location,
		Suffix: "tif", Type: "visual", Status: sptr("1"),
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := store.Put(t.Context(), "kb-preview-tiff", location, makePreviewTIFF(t)); err != nil {
		t.Fatal(err)
	}

	preview, err := testDocumentService(t).GetDocumentPreview(documentTestContext(t.Context()), "doc-preview-tiff")
	if err != nil {
		t.Fatalf("GetDocumentPreview() error = %v", err)
	}
	if preview.ContentType != "image/png" || preview.FileName != "scan.png" {
		t.Fatalf("preview metadata = type %q, name %q", preview.ContentType, preview.FileName)
	}
	if _, err := png.Decode(bytes.NewReader(preview.Data)); err != nil {
		t.Fatalf("preview is not decodable PNG: %v", err)
	}
}

func TestGetDocumentImageConvertsStoredTIFF(t *testing.T) {
	ctx := documentTestContextFor(t.Context(), "user-1")
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	kbID := strings.Repeat("b", 32)
	status := string(entity.StatusValid)
	ensureTestTenantOwner(t, "user-1", "user-1")
	if err := db.Create(&entity.Knowledgebase{ID: kbID, UserID: "user-1", TenantID: "user-1", Name: "kb", EmbdID: "embd", Status: &status}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.Document{ID: "doc-tiff-image", KbID: kbID, UserID: "user-1", CreatedBy: "user-1", ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatal(err)
	}

	imageID := "imagetemps-page-1.tif"
	engine := &imageOwnershipEngine{result: &enginetypes.SearchResult{Total: 1, Chunks: []map[string]any{{"doc_id": "doc-tiff-image", "img_id": imageID}}}}
	store := useFakeStorage(t)
	if err := store.Put(ctx, "imagetemps", "page-1.tif", makePreviewTIFF(t)); err != nil {
		t.Fatal(err)
	}
	svc := NewDocumentService()
	svc.docEngine = engine

	data, err := svc.GetDocumentImageForDocument(ctx, "doc-tiff-image", imageID, "")
	if err != nil {
		t.Fatalf("GetDocumentImageForDocument() error = %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("document image is not decodable PNG: %v", err)
	}
}
