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

package utils

import (
	"net/url"
	"testing"
)

func TestAPIPath(t *testing.T) {
	cases := []struct {
		name     string
		prefix   string
		segments []string
		want     string
	}{
		{"no segments", "/api/v1/datasets", nil, "/api/v1/datasets"},
		{"plain segment", "/api/v1/datasets", []string{"abc"}, "/api/v1/datasets/abc"},
		{"multiple segments", "/api/v1", []string{"datasets", "abc"}, "/api/v1/datasets/abc"},
		{"slash cannot break out", "/api/v1/datasets", []string{"a/b"}, "/api/v1/datasets/a%2Fb"},
		{"question mark cannot start query", "/api/v1/datasets", []string{"a?x=1"}, "/api/v1/datasets/a%3Fx=1"},
		{"hash cannot start fragment", "/api/v1/datasets", []string{"a#frag"}, "/api/v1/datasets/a%23frag"},
		{"each segment escaped independently", "/api/v1", []string{"a/b", "c?d"}, "/api/v1/a%2Fb/c%3Fd"},
		{"spaces escaped", "/api/v1", []string{"a b"}, "/api/v1/a%20b"},
		{"empty segment", "/api/v1", []string{""}, "/api/v1/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := APIPath(tc.prefix, tc.segments...); got != tc.want {
				t.Errorf("APIPath(%q, %q) = %q, want %q", tc.prefix, tc.segments, got, tc.want)
			}
		})
	}
}

func TestAPIPathDoesNotDoubleEscape(t *testing.T) {
	// Callers with already-encoded values must bypass APIPath; this test pins
	// the documented contract that a raw "%2F" is escaped to "%252F".
	if got := APIPath("/api/v1", "a%2Fb"); got != "/api/v1/a%252Fb" {
		t.Errorf("APIPath with encoded input = %q, want /api/v1/a%%252Fb", got)
	}
}

func TestAPIQuery(t *testing.T) {
	cases := []struct {
		name  string
		pairs []string
		want  string
	}{
		{"no pairs", nil, ""},
		{"single pair", []string{"page", "2"}, "page=2"},
		{"multiple pairs sorted", []string{"b", "2", "a", "1"}, "a=1&b=2"},
		{"ampersand in value cannot inject", []string{"q", "a&admin=1"}, "q=a%26admin%3D1"},
		{"equals in value", []string{"q", "a=b"}, "q=a%3Db"},
		{"space encoded as plus", []string{"q", "a b"}, "q=a+b"},
		{"odd trailing key silently dropped", []string{"a", "1", "orphan"}, "a=1"},
		{"last value wins on duplicate key", []string{"a", "1", "a", "2"}, "a=2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := APIQuery(tc.pairs...); got != tc.want {
				t.Errorf("APIQuery(%q) = %q, want %q", tc.pairs, got, tc.want)
			}
		})
	}
}

func TestAPIQueryRoundTripsThroughURLParseQuery(t *testing.T) {
	q := APIQuery("name", "a/b?c=d&e", "page", "2")
	parsed, err := url.ParseQuery(q)
	if err != nil {
		t.Fatalf("ParseQuery(%q): %v", q, err)
	}
	if got := parsed.Get("name"); got != "a/b?c=d&e" {
		t.Errorf("name = %q, want a/b?c=d&e", got)
	}
	if got := parsed.Get("page"); got != "2" {
		t.Errorf("page = %q, want 2", got)
	}
}
