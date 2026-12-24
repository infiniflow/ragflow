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

package chunkcache

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fakeStore is an in-memory Store double. Its manifest set methods remain for
// mediacache's embedded Store contract even though chunkcache no longer records
// task manifests.
type fakeStore struct {
	kv      map[string]string
	ttl     map[string]time.Duration
	failSet bool
}

func newFakeStore() *fakeStore {
	return &fakeStore{kv: map[string]string{}, ttl: map[string]time.Duration{}}
}

func (f *fakeStore) Get(_ context.Context, key string) (string, error) {
	v, ok := f.kv[key]
	if !ok {
		return "", errors.New("redis: nil")
	}
	return v, nil
}

func (f *fakeStore) Set(_ context.Context, key, value string, exp time.Duration) bool {
	if f.failSet {
		return false
	}
	f.kv[key] = value
	f.ttl[key] = exp
	return true
}

func (*fakeStore) SAdd(context.Context, string, string) bool          { return true }
func (*fakeStore) SRem(context.Context, string, string) bool          { return true }
func (*fakeStore) SMembers(context.Context, string) ([]string, error) { return nil, nil }
func (*fakeStore) Delete(context.Context, string) bool                { return true }
func (*fakeStore) DeleteMany(context.Context, ...string) bool         { return true }
func (*fakeStore) Expire(context.Context, string, time.Duration) bool { return true }

// TestTTL_IsSevenDays pins the reusable cache lifetime.
func TestTTL_IsSevenDays(t *testing.T) {
	if TTL != 7*24*time.Hour {
		t.Errorf("TTL = %v, want 168h", TTL)
	}
}

func TestKey_DistinguishesFieldSplits(t *testing.T) {
	a := Key("extractor:keywords", "model-1", "chunk-1", "ab", "c")
	b := Key("extractor:keywords", "model-1", "chunk-1", "a", "bc")
	if a == b {
		t.Fatalf("length prefix collision: %q == %q", a, b)
	}
	if Key("kind", "", "chunk-1") != "" || Key("kind", "model-1", "") != "" {
		t.Fatal("empty model or chunk identity must disable the cache key")
	}
}

func TestSet_IsReusableAcrossTasks(t *testing.T) {
	f := newFakeStore()
	if !Set(context.Background(), f, "kc:parser:abc", "payload") {
		t.Fatal("Set failed")
	}
	if got, ok := Get(context.Background(), f, "kc:parser:abc"); !ok || got != "payload" {
		t.Fatalf("Get = (%q, %v), want cached payload", got, ok)
	}
	if got := f.ttl["kc:parser:abc"]; got != TTL {
		t.Fatalf("TTL = %v, want %v", got, TTL)
	}
}

func TestSetBestEffortOnFailureAndEmptyValues(t *testing.T) {
	f := newFakeStore()
	f.failSet = true
	if Set(context.Background(), f, "key", "value") {
		t.Fatal("Set reported success despite store failure")
	}
	if Set(context.Background(), f, "", "value") || Set(context.Background(), f, "key", "") {
		t.Fatal("Set accepted an empty key or value")
	}
	if _, ok := Get(context.Background(), f, "key"); ok {
		t.Fatal("failed Set was readable")
	}
}
