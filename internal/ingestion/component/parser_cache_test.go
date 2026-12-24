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
	"time"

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
		store.data[key] = `{"version":5,"file_type":"txt","json":[{"text":"cached text","doc_type_kwd":"text"}]}`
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
	data      []byte
	puts      int
	putFormat string
	putMIME   string
}

func (s *parserCacheMediaStub) Put(_ context.Context, format, mime string, data []byte) (entity.MediaRef, error) {
	s.puts++
	s.putFormat = format
	s.putMIME = mime
	sum := sha256.Sum256(data)
	return entity.MediaRef{
		Format: format,
		Kind:   entity.MediaKindKV,
		Scope:  "new-task-scope",
		SHA256: hex.EncodeToString(sum[:]),
		MIME:   mime,
		Size:   int64(len(data)),
	}, nil
}

func (s *parserCacheMediaStub) Get(context.Context, entity.MediaRef) ([]byte, error) {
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
	mediaCache := &parserCacheMediaStub{data: imageBytes}
	ctx := media.WithCache(t.Context(), mediaCache)
	payload, err := encodeParserCachePayload(ctx, store, "cache-key-2", utility.FileType("html"), out, nil)
	if err != nil {
		t.Fatalf("encodeParserCachePayload: %v", err)
	}
	restored, _, ok := decodeParserCachePayload(ctx, store, payload, "a.html", "English", "doc-1", "", "")
	if !ok {
		t.Fatal("decodeParserCachePayload rejected media_ref image payload")
	}
	mapped := restored["json"].([]parser.DocItem)[0].ToMap()
	if _, has := mapped["image"]; has {
		t.Fatal("media_ref image was restored as inline image, changing chunk identity")
	}
	restoredRef := entity.MediaRefFromAny(mapped["media_ref"])
	if restoredRef == nil || restoredRef.Scope != "new-task-scope" || restoredRef.SHA256 != digest || restoredRef.Format != "html" || restoredRef.MIME != "image/png" {
		t.Fatalf("restored media_ref = %#v, want re-materialized run-scoped reference", mapped["media_ref"])
	}
	if mediaCache.puts != 1 || mediaCache.putFormat != "html" || mediaCache.putMIME != "image/png" {
		t.Fatalf("media cache put = %d (%q/%q), want one html image/png put", mediaCache.puts, mediaCache.putFormat, mediaCache.putMIME)
	}
}

func TestParserCachePayloadPreservesBareInlineImageRepresentation(t *testing.T) {
	store := newMemCacheStore()
	imageBytes := []byte("bare-base64-image")
	bare := base64.StdEncoding.EncodeToString(imageBytes)
	out := map[string]any{
		"file_type": "html",
		"json": []parser.DocItem{parser.ImageItem{
			Text:  "caption",
			Image: bare,
		}},
	}
	payload, err := encodeParserCachePayload(t.Context(), store, "cache-key-bare", utility.FileType("html"), out, nil)
	if err != nil {
		t.Fatalf("encodeParserCachePayload: %v", err)
	}
	restored, _, ok := decodeParserCachePayload(t.Context(), store, payload, "a.html", "English", "doc-1", "", "")
	if !ok {
		t.Fatal("decodeParserCachePayload rejected bare inline image payload")
	}
	mapped := restored["json"].([]parser.DocItem)[0].ToMap()
	if got, _ := mapped["image"].(string); got != bare {
		t.Fatalf("restored bare inline image = %q, want %q", got, bare)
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

type parserCacheImageWriteStore struct {
	*memCacheStore
	failImageSet  bool
	imageSetCalls int
}

func (s *parserCacheImageWriteStore) Set(ctx context.Context, key, value string, ttl time.Duration) bool {
	if strings.HasPrefix(key, "kc:parser-img:") {
		s.imageSetCalls++
		if s.failImageSet {
			return false
		}
	}
	return s.memCacheStore.Set(ctx, key, value, ttl)
}

func TestParserCachePayloadFailsWhenImageWriteFails(t *testing.T) {
	store := &parserCacheImageWriteStore{memCacheStore: newMemCacheStore(), failImageSet: true}
	out := map[string]any{
		"file_type": "html",
		"json": []parser.DocItem{parser.ImageItem{
			Text:  "caption",
			Image: "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("image")),
		}},
	}
	if _, err := encodeParserCachePayload(t.Context(), store, "cache-key-fail", utility.FileType("html"), out, nil); err == nil {
		t.Fatal("encodeParserCachePayload succeeded even though the image write failed")
	}
}

func TestParserCachePayloadDedupesIdenticalImages(t *testing.T) {
	store := &parserCacheImageWriteStore{memCacheStore: newMemCacheStore()}
	inline := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("same-image"))
	out := map[string]any{
		"file_type": "html",
		"json": []parser.DocItem{
			parser.ImageItem{Text: "a", Image: inline},
			parser.ImageItem{Text: "b", Image: inline},
		},
	}
	if _, err := encodeParserCachePayload(t.Context(), store, "cache-key-dedupe", utility.FileType("html"), out, nil); err != nil {
		t.Fatalf("encodeParserCachePayload: %v", err)
	}
	if store.imageSetCalls != 1 {
		t.Fatalf("image writes = %d, want 1", store.imageSetCalls)
	}
}

func TestParserCacheHitRecordsImageKeysForTaskPurge(t *testing.T) {
	store := newMemCacheStore()
	inline := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("task-image"))
	out := map[string]any{
		"file_type": "html",
		"json":      []parser.DocItem{parser.ImageItem{Text: "cap", Image: inline}},
	}
	writeCtx := cacheTaskCtx("task-write")
	payload, err := encodeParserCachePayload(writeCtx, store, "cache-key-task", utility.FileType("html"), out, nil)
	if err != nil {
		t.Fatalf("encodeParserCachePayload: %v", err)
	}
	chunkcache.Set(writeCtx, store, "cache-key-task", string(payload))

	retryCtx := cacheTaskCtx("task-retry")
	if _, _, ok := decodeParserCachePayload(retryCtx, store, payload, "a.html", "English", "doc-1", "", ""); !ok {
		t.Fatal("decodeParserCachePayload rejected payload")
	}
	chunkcache.Record(retryCtx, store, "cache-key-task")
	if err := chunkcache.PurgeTask(retryCtx, store, "task-retry"); err != nil {
		t.Fatalf("PurgeTask: %v", err)
	}
	if len(store.data) != 0 {
		t.Fatalf("cache entries left after task purge: %v", store.data)
	}
}

type parserCacheCountingStore struct {
	*memCacheStore
	gets int
}

func (s *parserCacheCountingStore) Get(ctx context.Context, key string) (string, error) {
	s.gets++
	return s.memCacheStore.Get(ctx, key)
}

func TestParserCacheRestoresRepeatedImageOncePerDigest(t *testing.T) {
	baseStore := newMemCacheStore()
	store := &parserCacheCountingStore{memCacheStore: baseStore}
	imageBytes := []byte("shared-media-image-bytes")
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
		"json": []parser.DocItem{
			parser.ImageItem{Text: "first", Media: ref},
			parser.ImageItem{Text: "second", Media: ref},
		},
	}
	mediaCache := &parserCacheMediaStub{data: imageBytes}
	ctx := media.WithCache(t.Context(), mediaCache)
	payload, err := encodeParserCachePayload(ctx, store, "cache-key-repeated", utility.FileType("html"), out, nil)
	if err != nil {
		t.Fatalf("encodeParserCachePayload: %v", err)
	}
	getsAfterEncode := store.gets
	restored, _, ok := decodeParserCachePayload(ctx, store, payload, "a.html", "English", "doc-1", "", "")
	if !ok {
		t.Fatal("decodeParserCachePayload rejected repeated image payload")
	}
	if got := store.gets - getsAfterEncode; got != 1 {
		t.Fatalf("Kvrocks image reads = %d, want 1 for a repeated digest", got)
	}
	if mediaCache.puts != 1 {
		t.Fatalf("current-run media cache writes = %d, want 1 for a repeated digest", mediaCache.puts)
	}
	items := restored["json"].([]parser.DocItem)
	if len(items) != 2 {
		t.Fatalf("restored items = %d, want 2", len(items))
	}
	for i, item := range items {
		mapped := item.ToMap()
		if mapped["image"] != nil {
			t.Fatalf("item %d restored inline image instead of media_ref", i)
		}
		restoredRef := entity.MediaRefFromAny(mapped["media_ref"])
		if restoredRef == nil || restoredRef.Scope != "new-task-scope" || restoredRef.SHA256 != digest {
			t.Fatalf("item %d media_ref = %#v, want current-run reference", i, mapped["media_ref"])
		}
	}
}

func TestParserCachePayloadRefImageRequiresMediaCacheOnRestore(t *testing.T) {
	store := newMemCacheStore()
	imageBytes := []byte("ref-image-without-media-cache")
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
	encodeCtx := media.WithCache(t.Context(), &parserCacheMediaStub{data: imageBytes})
	payload, err := encodeParserCachePayload(encodeCtx, store, "cache-key-ref-miss", utility.FileType("html"), out, nil)
	if err != nil {
		t.Fatalf("encodeParserCachePayload: %v", err)
	}
	if _, _, ok := decodeParserCachePayload(t.Context(), store, payload, "a.html", "English", "doc-1", "", ""); ok {
		t.Fatal("decode succeeded without a run media cache; it must not rewrite media_ref as inline image")
	}
}
