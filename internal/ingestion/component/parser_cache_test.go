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
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/globals"
	"ragflow/internal/parser/media"
	"ragflow/internal/parser/parser"
	"ragflow/internal/storage"
	"ragflow/internal/utility"
)

func withParserCacheStorage(t *testing.T) storage.Storage {
	t.Helper()
	mem := storage.NewMemoryStorage()
	previous := SetStorageFactoryOverride
	SetStorageFactoryOverride = func() storage.Storage { return mem }
	t.Cleanup(func() { SetStorageFactoryOverride = previous })
	return mem
}

func parserCacheTaskContext(t *testing.T, taskID string) context.Context {
	t.Helper()
	ctx := runtime.WithState(t.Context(), &runtime.CanvasState{})
	globals.SetTaskID(ctx, taskID)
	return ctx
}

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
		store.data[key] = `{"version":4,"file_type":"txt","json":[{"text":"cached text","doc_type_kwd":"text"}]}`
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
	payload, err := encodeParserCachePayload(t.Context(), store, "cache-key", "", utility.FileType("csv"), out, nil)
	if err != nil {
		t.Fatalf("encodeParserCachePayload: %v", err)
	}
	decoded, _, ok := decodeParserCachePayload(t.Context(), store, payload, "data.csv", "English", "doc-1", "", "", "")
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

func TestParserCachePayloadStoresImagesInObjectStorage(t *testing.T) {
	mem := withParserCacheStorage(t)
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
	payload, err := encodeParserCachePayload(t.Context(), store, "cache-key-1", "kb-1", utility.FileType("html"), out, nil)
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
	if !mem.ObjExist(t.Context(), "kb-1", decodedPayload.Images[digest].Key) {
		t.Fatalf("cached image %q not stored in object storage", decodedPayload.Images[digest].Key)
	}
	if decodedPayload.JSON[0][parserCacheImageMarker] != digest {
		t.Fatalf("cached item marker = %#v, want %s", decodedPayload.JSON[0][parserCacheImageMarker], digest)
	}

	restored, _, ok := decodeParserCachePayload(t.Context(), store, payload, "a.html", "English", "doc-1", "", "", "kb-1")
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

func TestParserCachePayloadCachesLargeImage(t *testing.T) {
	withParserCacheStorage(t)
	store := newMemCacheStore()
	imageBytes := bytes.Repeat([]byte{'x'}, (4<<20)+1)
	inline := "data:image/png;base64," + base64.StdEncoding.EncodeToString(imageBytes)
	out := map[string]any{
		"file_type": "html",
		"json": []parser.DocItem{parser.ImageItem{
			Text:  "caption",
			Image: inline,
		}},
	}
	payload, err := encodeParserCachePayload(t.Context(), store, "cache-key-large", "kb-1", utility.FileType("html"), out, nil)
	if err != nil {
		t.Fatalf("encodeParserCachePayload rejected a large image: %v", err)
	}
	var decodedPayload parserCachePayload
	if err := json.Unmarshal(payload, &decodedPayload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if len(decodedPayload.Images) != 1 {
		t.Fatalf("large image cache refs = %#v", decodedPayload.Images)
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
	withParserCacheStorage(t)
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
	payload, err := encodeParserCachePayload(ctx, store, "cache-key-2", "kb-1", utility.FileType("html"), out, nil)
	if err != nil {
		t.Fatalf("encodeParserCachePayload: %v", err)
	}
	restored, _, ok := decodeParserCachePayload(t.Context(), store, payload, "a.html", "English", "doc-1", "", "", "kb-1")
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

func TestParserCachePayloadFallsBackWhenImageObjectMissing(t *testing.T) {
	mem := withParserCacheStorage(t)
	store := newMemCacheStore()
	out := map[string]any{
		"file_type": "html",
		"json": []parser.DocItem{parser.ImageItem{
			Text:  "caption",
			Image: "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("image")),
		}},
	}
	payload, err := encodeParserCachePayload(t.Context(), store, "cache-key-3", "kb-1", utility.FileType("html"), out, nil)
	if err != nil {
		t.Fatalf("encodeParserCachePayload: %v", err)
	}
	var decoded parserCachePayload
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	for _, image := range decoded.Images {
		if err := mem.Remove(t.Context(), "kb-1", image.Key); err != nil {
			t.Fatalf("remove cached image: %v", err)
		}
	}
	if _, _, ok := decodeParserCachePayload(t.Context(), store, payload, "a.html", "English", "doc-1", "", "", "kb-1"); ok {
		t.Fatal("cache hit succeeded even though the cached image object is missing")
	}
}

func TestParserCacheMediaCleanupPurgesOnSuccess(t *testing.T) {
	mem := withParserCacheStorage(t)
	store := newMemCacheStore()
	ctx := parserCacheTaskContext(t, "task-success")
	out := map[string]any{
		"file_type": "html",
		"json": []parser.DocItem{parser.ImageItem{
			Text:  "caption",
			Image: "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("cleanup-image")),
		}},
	}
	payload, err := encodeParserCachePayload(ctx, store, "cache-key-cleanup", "kb-1", utility.FileType("html"), out, nil)
	if err != nil {
		t.Fatalf("encodeParserCachePayload: %v", err)
	}
	var decoded parserCachePayload
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	digest := parserCacheImageDigest([]byte("cleanup-image"))
	key := decoded.Images[digest].Key
	if key == "" || !mem.ObjExist(t.Context(), "kb-1", key) {
		t.Fatalf("cached image %q missing before cleanup", key)
	}
	if decoded.CleanupJobID == "" {
		t.Fatal("parser cache payload has no cleanup job id")
	}
	if err := PurgeParserCacheMedia(t.Context(), store, "task-success"); err != nil {
		t.Fatalf("PurgeParserCacheMedia: %v", err)
	}
	if mem.ObjExist(t.Context(), "kb-1", key) {
		t.Fatal("parser cache image survived successful task cleanup")
	}
	if jobs, err := store.SMembers(t.Context(), parserCacheMediaJobsSetKey); err != nil || len(jobs) != 0 {
		t.Fatalf("pending cleanup jobs = %v (err=%v), want none", jobs, err)
	}
}

func TestParserCacheMediaCleanupRetriesExpiredJob(t *testing.T) {
	mem := withParserCacheStorage(t)
	store := newMemCacheStore()
	out := map[string]any{
		"file_type": "html",
		"json": []parser.DocItem{parser.ImageItem{
			Text:  "caption",
			Image: "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("expired-image")),
		}},
	}
	payload, err := encodeParserCachePayload(t.Context(), store, "cache-key-expired", "kb-1", utility.FileType("html"), out, nil)
	if err != nil {
		t.Fatalf("encodeParserCachePayload: %v", err)
	}
	var decoded parserCachePayload
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	digest := parserCacheImageDigest([]byte("expired-image"))
	key := decoded.Images[digest].Key
	// Not expired yet: the retry ticker must keep the cache object.
	RetryParserCacheMediaCleanup(t.Context(), store)
	if !mem.ObjExist(t.Context(), "kb-1", key) {
		t.Fatal("unexpired parser cache image was removed")
	}
	recordKey := parserCacheMediaJobRecordKey(decoded.CleanupJobID)
	raw, err := store.Get(t.Context(), recordKey)
	if err != nil {
		t.Fatalf("load cleanup job: %v", err)
	}
	var job parserCacheMediaJob
	if err := json.Unmarshal([]byte(raw), &job); err != nil {
		t.Fatalf("decode cleanup job: %v", err)
	}
	job.ExpiresAt = time.Now().Add(-time.Minute).Unix()
	updated, err := json.Marshal(job)
	if err != nil {
		t.Fatalf("encode cleanup job: %v", err)
	}
	store.Set(t.Context(), recordKey, string(updated), parserCacheMediaJobTTL)

	RetryParserCacheMediaCleanup(t.Context(), store)
	if mem.ObjExist(t.Context(), "kb-1", key) {
		t.Fatal("expired parser cache image was not removed by retry cleanup")
	}
	if value, _ := store.Get(t.Context(), recordKey); value != "" {
		t.Fatal("expired cleanup job record was not removed")
	}
}
