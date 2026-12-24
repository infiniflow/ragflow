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

package component

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/chunkcache"
	"ragflow/internal/parser/media"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"
)

func TestParserComponentInvokeUsesCachedOutput(t *testing.T) {
	store := newMemCacheStore()
	component := &ParserComponent{setups: defaultSetups(), cache: store}
	inputs := map[string]any{
		"binary": "hello world",
		"name":   "notes.txt",
		"doc_id": "doc-cache-1",
	}
	out, err := component.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("first Invoke: %v", err)
	}
	items := parser.ItemsToMaps(out["json"].([]parser.DocItem))
	if len(items) != 1 || items[0]["text"] != "hello world" {
		t.Fatalf("first output = %#v", items)
	}
	if len(store.data) != 1 {
		t.Fatalf("parser cache entries = %d, want 1", len(store.data))
	}

	// Replace the cached value with a sentinel: a cache hit must return it
	// without invoking the parser again.
	for key := range store.data {
		store.data[key] = `{"version":3,"file_type":"txt","json":[{"text":"cached text","doc_type_kwd":"text"}]}`
	}
	out, err = component.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("cached Invoke: %v", err)
	}
	items = parser.ItemsToMaps(out["json"].([]parser.DocItem))
	if len(items) != 1 || items[0]["text"] != "cached text" {
		t.Fatalf("cached output = %#v, want sentinel cached text", items)
	}

	// Different content must miss the cache and add a new entry.
	inputs["binary"] = "different content"
	out, err = component.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("changed-content Invoke: %v", err)
	}
	items = parser.ItemsToMaps(out["json"].([]parser.DocItem))
	if len(items) != 1 || items[0]["text"] != "different content" {
		t.Fatalf("changed-content output = %#v", items)
	}
	if len(store.data) != 2 {
		t.Fatalf("parser cache entries after changed content = %d, want 2", len(store.data))
	}
}

func TestParserCachePayloadRoundTripsTableItem(t *testing.T) {
	store := newMemCacheStore()
	out := map[string]any{
		"file_type": "csv",
		"json": []parser.DocItem{parser.TableItem{
			Table: &entity.TableData{
				Grid:       [][]entity.TableCell{{{Text: "a"}, {Text: "b"}}},
				HeaderRows: 1,
			},
			Sheet: "Sheet1",
		}},
	}
	payload, err := encodeParserCachePayload(t.Context(), store, "cache-key", utility.FileType("csv"), out, nil)
	if err != nil {
		t.Fatalf("encodeParserCachePayload: %v", err)
	}
	decoded, _, ok := decodeParserCachePayload(t.Context(), store, payload, "data.csv", "English", "doc-1", "", "")
	if !ok {
		t.Fatal("decodeParserCachePayload rejected payload")
	}
	items, ok := decoded["json"].([]parser.DocItem)
	if !ok || len(items) != 1 {
		t.Fatalf("decoded json = %#v", decoded["json"])
	}
	mapped := items[0].ToMap()
	table, ok := mapped["table"].(*entity.TableData)
	if !ok || table == nil || len(table.Grid) != 1 || table.Grid[0][1].Text != "b" {
		t.Fatalf("decoded table = %#v", mapped["table"])
	}
}

func TestParserCachePayloadStoresImagesInChunkCache(t *testing.T) {
	store := newMemCacheStore()
	imageBytes := []byte("fake-image-bytes")
	inline := "data:image/png;base64," + base64.StdEncoding.EncodeToString(imageBytes)
	out := map[string]any{
		"file_type": "html",
		"json": []parser.DocItem{parser.ImageItem{
			Text:  "caption",
			Image: inline,
		}},
	}
	payload, err := encodeParserCachePayload(t.Context(), store, "cache-key-1", utility.FileType("html"), out, nil)
	if err != nil {
		t.Fatalf("encodeParserCachePayload: %v", err)
	}
	if strings.Contains(string(payload), base64.StdEncoding.EncodeToString(imageBytes)) {
		t.Fatal("parser cache payload retained raw base64 image bytes")
	}
	var decodedPayload parserCachePayload
	if err := json.Unmarshal(payload, &decodedPayload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	digest := parserCacheImageDigest(imageBytes)
	if len(decodedPayload.Images) != 1 || decodedPayload.Images[digest].Key == "" {
		t.Fatalf("cached image refs = %#v", decodedPayload.Images)
	}
	if stored, ok := chunkcache.Get(t.Context(), store, decodedPayload.Images[digest].Key); !ok || stored != string(imageBytes) {
		t.Fatalf("cached image bytes = %q (hit=%v), want %q", stored, ok, imageBytes)
	}
	if decodedPayload.JSON[0][parserCacheImageMarker] != digest {
		t.Fatalf("cached item marker = %#v, want %s", decodedPayload.JSON[0][parserCacheImageMarker], digest)
	}

	restored, _, ok := decodeParserCachePayload(t.Context(), store, payload, "a.html", "English", "doc-1", "", "")
	if !ok {
		t.Fatal("decodeParserCachePayload rejected cached image payload")
	}
	items := restored["json"].([]parser.DocItem)
	mapped := items[0].ToMap()
	if got, _ := mapped["image"].(string); got != inline {
		t.Fatalf("restored image = %q, want %q", got, inline)
	}
	if _, has := mapped["media_ref"]; has {
		t.Fatal("restored image still carries a run-scoped media_ref")
	}
}

type parserCacheMediaStub struct {
	data []byte
}

func (s parserCacheMediaStub) Put(context.Context, string, string, []byte) (entity.MediaRef, error) {
	return entity.MediaRef{}, nil
}

func (s parserCacheMediaStub) Get(context.Context, entity.MediaRef) ([]byte, error) {
	return append([]byte(nil), s.data...), nil
}

func TestParserCachePayloadRehydratesMediaRefImage(t *testing.T) {
	store := newMemCacheStore()
	imageBytes := []byte("media-ref-image-bytes")
	sum := sha256.Sum256(imageBytes)
	digest := hex.EncodeToString(sum[:])
	ref := &entity.MediaRef{
		Format: "html",
		Kind:   entity.MediaKindKV,
		Scope:  "old-task-scope",
		SHA256: digest,
		MIME:   "image/png",
		Size:   int64(len(imageBytes)),
	}
	out := map[string]any{
		"file_type": "html",
		"json":      []parser.DocItem{parser.ImageItem{Text: "alt", Media: ref}},
	}
	ctx := media.WithCache(t.Context(), parserCacheMediaStub{data: imageBytes})
	payload, err := encodeParserCachePayload(ctx, store, "cache-key-2", utility.FileType("html"), out, nil)
	if err != nil {
		t.Fatalf("encodeParserCachePayload: %v", err)
	}
	restored, _, ok := decodeParserCachePayload(t.Context(), store, payload, "a.html", "English", "doc-1", "", "")
	if !ok {
		t.Fatal("decodeParserCachePayload rejected media_ref image payload")
	}
	mapped := restored["json"].([]parser.DocItem)[0].ToMap()
	got, _ := mapped["image"].(string)
	if !strings.HasPrefix(got, "data:image/png;base64,") {
		t.Fatalf("restored image = %q, want inline data URI", got)
	}
	if _, has := mapped["media_ref"]; has {
		t.Fatal("restored item kept old task-scoped media_ref")
	}
}

func TestParserCachePayloadEnforcesImageBudgets(t *testing.T) {
	cases := []struct {
		name     string
		envKey   string
		envValue string
		images   [][]byte
	}{
		{
			name:     "single image exceeds limit",
			envKey:   "RAGFLOW_PARSER_CACHE_MAX_IMAGE_BYTES",
			envValue: "8",
			images:   [][]byte{[]byte("0123456789abcdef")},
		},
		{
			name:     "total image bytes exceed limit",
			envKey:   "RAGFLOW_PARSER_CACHE_MAX_TOTAL_IMAGE_BYTES",
			envValue: "10",
			images:   [][]byte{[]byte("123456"), []byte("abcdef")},
		},
		{
			name:     "image count exceeds limit",
			envKey:   "RAGFLOW_PARSER_CACHE_MAX_IMAGES",
			envValue: "1",
			images:   [][]byte{[]byte("a"), []byte("b")},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("RAGFLOW_PARSER_CACHE_MAX_IMAGE_BYTES", "1048576")
			t.Setenv("RAGFLOW_PARSER_CACHE_MAX_TOTAL_IMAGE_BYTES", "1048576")
			t.Setenv("RAGFLOW_PARSER_CACHE_MAX_IMAGES", "64")
			t.Setenv(tc.envKey, tc.envValue)
			store := newMemCacheStore()
			items := make([]parser.DocItem, 0, len(tc.images))
			for _, image := range tc.images {
				items = append(items, parser.ImageItem{
					Text:  "caption",
					Image: "data:image/png;base64," + base64.StdEncoding.EncodeToString(image),
				})
			}
			out := map[string]any{"file_type": "html", "json": items}
			if _, err := encodeParserCachePayload(t.Context(), store, "cache-key-budget", utility.FileType("html"), out, nil); err == nil {
				t.Fatal("encodeParserCachePayload accepted an over-budget image set")
			}
			if len(store.data) != 0 {
				t.Fatalf("over-budget encode wrote %d cache entries, want none", len(store.data))
			}
		})
	}
}

func TestParserCachePayloadFallsBackWhenImageCacheMissing(t *testing.T) {
	store := newMemCacheStore()
	out := map[string]any{
		"file_type": "html",
		"json": []parser.DocItem{parser.ImageItem{
			Text:  "caption",
			Image: "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("image")),
		}},
	}
	payload, err := encodeParserCachePayload(t.Context(), store, "cache-key-3", utility.FileType("html"), out, nil)
	if err != nil {
		t.Fatalf("encodeParserCachePayload: %v", err)
	}
	var decoded parserCachePayload
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	for _, image := range decoded.Images {
		store.Delete(t.Context(), image.Key)
	}
	if _, _, ok := decodeParserCachePayload(t.Context(), store, payload, "a.html", "English", "doc-1", "", ""); ok {
		t.Fatal("cache hit succeeded even though the cached image bytes are missing")
	}
}
