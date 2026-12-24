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
	"encoding/json"
	"testing"
	"time"
)

func TestTryParseJSONObjectWithNumberPreservesLargeIntegers(t *testing.T) {
	parsed, ok := tryParseJSONObjectWithNumber(`{"knowledgeId":2032273011357839367,"sourceTime":4102415999000}`)
	if !ok {
		t.Fatal("tryParseJSONObjectWithNumber failed")
	}
	if parsed["knowledgeId"] != json.Number("2032273011357839367") {
		t.Fatalf("knowledgeId = %#v (%T), want json.Number exact", parsed["knowledgeId"], parsed["knowledgeId"])
	}
	if parsed["sourceTime"] != json.Number("4102415999000") {
		t.Fatalf("sourceTime = %#v (%T), want json.Number exact", parsed["sourceTime"], parsed["sourceTime"])
	}
}

func TestMetadataLLMCachePreservesLargeNumbers(t *testing.T) {
	store := newFakeCacheStore()
	ctx := cacheTaskCtx("task-number")
	key := metadataLLMCacheKey("model-1", `{"knowledgeId":"number"}`, "chunk-1", "body")
	if !store.Set(context.Background(), key, `{"knowledgeId":2032273011357839367,"sourceTime":4102415999000}`, time.Minute) {
		t.Fatal("seed cache failed")
	}
	got, hit := getMetadataLLMCache(ctx, store, "model-1", `{"knowledgeId":"number"}`, "chunk-1", "body")
	if !hit {
		t.Fatal("cache miss")
	}
	if got["knowledgeId"] != json.Number("2032273011357839367") {
		t.Fatalf("knowledgeId = %#v (%T), want json.Number exact", got["knowledgeId"], got["knowledgeId"])
	}
	if got["sourceTime"] != json.Number("4102415999000") {
		t.Fatalf("sourceTime = %#v (%T), want json.Number exact", got["sourceTime"], got["sourceTime"])
	}
	setMetadataLLMCache(ctx, store, "model-1", `{"knowledgeId":"number"}`, "chunk-2", "body", got)
	roundTrip, hit := getMetadataLLMCache(ctx, store, "model-1", `{"knowledgeId":"number"}`, "chunk-2", "body")
	if !hit || roundTrip["knowledgeId"] != json.Number("2032273011357839367") {
		t.Fatalf("cache round trip = %#v (hit=%v), want exact json.Number", roundTrip, hit)
	}
}
