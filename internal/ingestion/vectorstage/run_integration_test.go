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

//go:build integration

package vectorstage

import (
	"math"
	"os"
	"reflect"
	"testing"

	"github.com/redis/go-redis/v9"
)

func TestRunRoundTripWithKvrocks(t *testing.T) {
	addr := os.Getenv("RAGFLOW_TEST_KVROCKS_ADDR")
	if addr == "" {
		t.Skip("set RAGFLOW_TEST_KVROCKS_ADDR for an isolated Kvrocks instance")
	}
	client := NewClient(&redis.Options{Addr: addr, Password: os.Getenv("RAGFLOW_TEST_KVROCKS_PASSWORD")})
	defer client.Close()
	ctx := t.Context()
	r := New(client)
	defer r.Cleanup(ctx)
	if err := r.Begin(70); err != nil {
		t.Fatal(err)
	}
	for i := range 70 {
		if i%3 == 0 {
			continue
		}
		if err := r.Put(ctx, i, []float64{float64(i), math.Pi, 0, -1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if left, err := client.TTL(ctx, r.key(1)).Result(); err != nil || left <= 0 || left > vectorTTL {
		t.Fatalf("temporary key TTL = %s, err=%v", left, err)
	}
	for start := 0; start < 70; start += 13 {
		loaded, err := r.Load(ctx, start, min(13, 70-start))
		if err != nil {
			t.Fatal(err)
		}
		for j, row := range loaded {
			i := start + j
			var want []float64
			if i%3 != 0 {
				want = []float64{float64(i), math.Pi, 0, -1}
			}
			if !reflect.DeepEqual(row, want) {
				t.Fatalf("row %d: %v", i, row)
			}
		}
	}
	if err := r.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	if n, err := client.Exists(ctx, r.key(1), r.key(68)).Result(); err != nil || n != 0 {
		t.Fatalf("leftover keys=%d err=%v", n, err)
	}
}
