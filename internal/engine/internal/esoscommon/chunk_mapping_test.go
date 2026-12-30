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

package esoscommon_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"ragflow/internal/engine/internal/esoscommon"
	"ragflow/internal/engine/types"
)

func TestChunkObjectMappingCache(t *testing.T) {
	var mappings esoscommon.ChunkMappings
	var gets, puts int
	perform := func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet {
			gets++
			return mappingResponse(200, `{"ragflow_test":{"mappings":{"properties":{}}}}`), nil
		}
		puts++
		if puts == 1 {
			return mappingResponse(404, "unknown endpoint"), nil
		}
		return mappingResponse(200, "{}"), nil
	}
	ensure := func() error { return mappings.Ensure(t.Context(), perform, "ragflow_test") }
	if len(types.ChunkObjectColumns()) == 0 {
		if err := ensure(); err != nil || gets != 0 || puts != 0 {
			t.Fatalf("no object columns: GET=%d PUT=%d err=%v", gets, puts, err)
		}
		return
	}
	if err := ensure(); err == nil {
		t.Fatal("missing mapping error")
	}
	for range 2 {
		if err := ensure(); err != nil {
			t.Fatal(err)
		}
	}
	if gets != 2 || puts != 2 {
		t.Fatalf("after retry: GET=%d PUT=%d", gets, puts)
	}
	mappings.Forget("ragflow_test")
	if err := ensure(); err != nil || gets != 3 || puts != 3 {
		t.Fatalf("after dropping the index: GET=%d PUT=%d err=%v", gets, puts, err)
	}
}

func mappingResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}

func TestChunkObjectMappingAliasAndConflict(t *testing.T) {
	keys := types.ChunkObjectColumns()
	if len(keys) < 2 {
		t.Skip("need two dedicated columns")
	}
	var mappings esoscommon.ChunkMappings
	// An alias can move between writes. Never overwrite a conflicting mapping.
	body := `{"backing_1":{"mappings":{"properties":{"` + keys[0] + `":{"enabled":false},"` + keys[1] + `":{"enabled":false}}}}}`
	var puts int
	perform := func(req *http.Request) (*http.Response, error) {
		if req.Method == "GET" {
			return mappingResponse(200, body), nil
		}
		puts++
		var patch struct{ Properties map[string]any }
		if err := json.NewDecoder(req.Body).Decode(&patch); err != nil {
			t.Fatal(err)
		}
		if len(patch.Properties) != 1 || patch.Properties[keys[1]] == nil {
			t.Fatalf("unexpected columns %v", patch)
		}
		return mappingResponse(200, "{}"), nil
	}
	ensure := func() error { return mappings.Ensure(t.Context(), perform, "alias") }
	if err := ensure(); err != nil || puts != 0 {
		t.Fatalf("mapped alias: puts=%d err=%v", puts, err)
	}
	body = `{"backing_2":{"mappings":{"properties":{"` + keys[0] + `":{"enabled":false}}}}}`
	if err := ensure(); err != nil || puts != 1 {
		t.Fatalf("missing column: puts=%d err=%v", puts, err)
	}
	body = `{"backing_3":{"mappings":{"properties":{"` + keys[0] + `":{"type":"text"}}}}}`
	if err := ensure(); err == nil || !strings.Contains(err.Error(), keys[0]) || puts != 1 {
		t.Fatalf("incompatible column: puts=%d err=%v", puts, err)
	}
}

func TestChunkObjectMappingConcurrent(t *testing.T) {
	keys := types.ChunkObjectColumns()
	if len(keys) == 0 {
		t.Skip("no dedicated columns")
	}
	var mappings esoscommon.ChunkMappings
	var gets, puts atomic.Int32
	perform := func(req *http.Request) (*http.Response, error) {
		if req.Method == "GET" {
			gets.Add(1)
			return mappingResponse(200, `{"ragflow_test":{"mappings":{"properties":{}}}}`), nil
		}
		puts.Add(1)
		return mappingResponse(200, "{}"), nil
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := mappings.Ensure(t.Context(), perform, "ragflow_test"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if gets.Load() != 1 || puts.Load() != 1 {
		t.Fatalf("GET=%d PUT=%d", gets.Load(), puts.Load())
	}
}
