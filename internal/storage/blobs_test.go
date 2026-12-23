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

package storage

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"ragflow/internal/entity"
)

type fakeResolver struct {
	mu      sync.Mutex
	data    map[string]string
	opened  []string
	failure error
}

func (f *fakeResolver) OpenLocator(_ context.Context, _ string, locator string) (io.ReadCloser, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened = append(f.opened, locator)
	if f.failure != nil {
		return nil, 0, f.failure
	}
	content, ok := f.data[locator]
	if !ok {
		return nil, 0, errors.New("no such locator")
	}
	return io.NopCloser(strings.NewReader(content)), int64(len(content)), nil
}

func registerFake(t *testing.T, name string, resolver *fakeResolver) {
	t.Helper()
	Register(name, resolver)
	t.Cleanup(func() { registry.Delete(name) })
}

// A document that carries a locator is read at its source, even when the row
// also happens to have an object location.
func TestResolvePrefersLocator(t *testing.T) {
	locator := "2024/q4.md"
	location := "some/object/key"
	doc := &entity.Document{ID: "doc-1", KbID: "kb-1", Location: &location, SourceLocator: &locator, SourceType: "filesystem/connector-1"}

	ref, err := Resolve(context.Background(), nil, doc)
	if err != nil {
		t.Fatal(err)
	}
	if ref.Kind != KindLocator {
		t.Fatalf("kind = %v, want locator", ref.Kind)
	}
	if ref.Locator != locator || ref.SourceType != "filesystem/connector-1" {
		t.Fatalf("ref = %+v", ref)
	}
}

// A document without a locator keeps the object-storage resolution uploads use.
func TestResolveKeepsObjectAddress(t *testing.T) {
	location := "uploads/report.pdf"
	doc := &entity.Document{ID: "doc-1", KbID: "kb-1", Location: &location}

	ref, err := Resolve(context.Background(), nil, doc)
	if err != nil {
		t.Fatal(err)
	}
	if ref.Kind != KindObject || ref.Bucket != "kb-1" || ref.Key != location {
		t.Fatalf("ref = %+v, want object kb-1/%s", ref, location)
	}
}

// Fetch routes a locator to its registered source.
func TestFetchReadsLocator(t *testing.T) {
	resolver := &fakeResolver{data: map[string]string{"notes/a.md": "hello"}}
	registerFake(t, "testfs", resolver)

	data, err := Fetch(context.Background(), Ref{Kind: KindLocator, SourceType: "testfs/connector-1", Locator: "notes/a.md"})
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hello" {
		t.Fatalf("data = %q", data)
	}
	if len(resolver.opened) != 1 || resolver.opened[0] != "notes/a.md" {
		t.Fatalf("opened = %v", resolver.opened)
	}
}

// The size ceiling has to hold even when the source reports a small size but
// hands over more bytes than it promised.
func TestFetchLimitedEnforcesCeiling(t *testing.T) {
	resolver := &fakeResolver{data: map[string]string{"big.bin": strings.Repeat("x", 64)}}
	registerFake(t, "testfs", resolver)

	if _, err := FetchLimited(context.Background(), Ref{Kind: KindLocator, SourceType: "testfs/connector-1", Locator: "big.bin"}, 16); err == nil {
		t.Fatal("expected the read to be refused")
	}
}

// A source nothing registered cannot be read, and the error names it.
func TestFetchUnknownSource(t *testing.T) {
	_, err := Fetch(context.Background(), Ref{Kind: KindLocator, SourceType: "missing/connector-1", Locator: "a.md"})
	if err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("err = %v, want an unknown-source error", err)
	}
}

// SourceName splits the "<source>/<connectorID>" namespace.
func TestSourceName(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"filesystem/abc", "filesystem"},
		{"s3", "s3"},
		{"", ""},
	} {
		if got := SourceName(tc.in); got != tc.want {
			t.Fatalf("SourceName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
