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

package forwardheaders

import (
	"context"
	"net/http"
	"testing"
)

// TestNewAllowlistNormalisesAndFilters checks that configured names are split
// on commas, canonicalised, and that credential or connection headers are
// always dropped.
func TestNewAllowlistNormalisesAndFilters(t *testing.T) {
	allowlist := NewAllowlist([]string{
		"x-request-id, X-Tenant ",
		"Authorization", "cookie", "Host",
		"te", "Keep-Alive", "trailer", "proxy-authenticate", "proxy-connection",
		"accept", "Accept-Encoding",
		"",
	})

	collected := allowlist.Collect(http.Header{
		"X-Request-Id": {"req-1"},
		"X-Tenant":     {"tenant-a"},
		"Authorization": {
			"Bearer secret",
		},
		"Cookie":             {"session=1"},
		"Te":                 {"trailers"},
		"Keep-Alive":         {"timeout=5"},
		"Trailer":            {"Expires"},
		"Proxy-Authenticate": {`Basic realm="mcp"`},
		"Proxy-Connection":   {"keep-alive"},
		"Accept":             {"text/html"},
		"Accept-Encoding":    {"gzip"},
	})

	if len(collected) != 2 {
		t.Fatalf("collected %v, want only the two allowlisted headers", collected)
	}
	if collected["X-Request-Id"] != "req-1" || collected["X-Tenant"] != "tenant-a" {
		t.Fatalf("collected %v, want canonical names preserved", collected)
	}
	if _, ok := collected["Authorization"]; ok {
		t.Fatal("Authorization must never be forwarded")
	}
}

// TestCollectSkipsConnectionScopedFields covers the inbound Connection header:
// a field it nominates belongs to that single hop, so it must not travel on.
func TestCollectSkipsConnectionScopedFields(t *testing.T) {
	allowlist := NewAllowlist([]string{"X-Request-Id", "X-Tenant"})

	collected := allowlist.Collect(http.Header{
		"X-Request-Id": {"req-42"},
		"X-Tenant":     {"tenant-a"},
		"Connection":   {"x-request-id, keep-alive"},
	})

	if len(collected) != 1 || collected["X-Tenant"] != "tenant-a" {
		t.Fatalf("collected %v, want only the header the hop did not nominate", collected)
	}

	// An ordinary allowlisted header keeps flowing when nothing nominates it.
	plain := allowlist.Collect(http.Header{
		"X-Request-Id": {"req-42"},
		"Connection":   {"close"},
	})
	if plain["X-Request-Id"] != "req-42" {
		t.Fatalf("collected %v, want the header to be forwarded", plain)
	}
}

// TestAllowlistEmpty covers the disabled-by-default behaviour.
func TestAllowlistEmpty(t *testing.T) {
	if !NewAllowlist(nil).Empty() {
		t.Fatal("nil configuration must forward nothing")
	}
	if !NewAllowlist([]string{"Authorization"}).Empty() {
		t.Fatal("an allowlist made only of blocked names must forward nothing")
	}
	if NewAllowlist([]string{"X-Request-Id"}).Empty() {
		t.Fatal("a configured header must not report empty")
	}
}

// TestCollectSkipsEmptyValues makes sure a header present with no value is not
// stored on the context.
func TestCollectSkipsEmptyValues(t *testing.T) {
	allowlist := NewAllowlist([]string{"X-Request-Id"})
	if got := allowlist.Collect(http.Header{"X-Request-Id": {""}}); got != nil {
		t.Fatalf("Collect()=%v, want nil for an empty value", got)
	}
}

// TestWithFromRoundTrip checks the context carrier, including nil safety and
// the defensive copy taken by With.
func TestWithFromRoundTrip(t *testing.T) {
	if From(nil) != nil {
		t.Fatal("From(nil) must be nil")
	}
	if got := From(context.Background()); got != nil {
		t.Fatalf("From()=%v, want nil when nothing was stored", got)
	}

	source := map[string]string{"X-Request-Id": "req-1"}
	ctx := With(context.Background(), source)
	source["X-Request-Id"] = "mutated"

	got := From(ctx)
	if len(got) != 1 || got["X-Request-Id"] != "req-1" {
		t.Fatalf("From()=%v, want the value captured by With", got)
	}

	type sentinelKey struct{}
	base := context.WithValue(context.Background(), sentinelKey{}, "value")
	if got := With(base, nil); got != base {
		t.Fatal("With must return the input context when there is nothing to store")
	}
}

// TestDetachStopsForwarding checks that a call site which owns the destination
// can veto forwarding even when the request context carries headers.
func TestDetachStopsForwarding(t *testing.T) {
	ctx := With(context.Background(), map[string]string{"X-Request-Id": "req-1"})

	if got := From(Detach(ctx)); got != nil {
		t.Fatalf("From(Detach(ctx))=%v, want nil", got)
	}
	if got := Merge(nil, From(Detach(ctx))); got != nil {
		t.Fatalf("merge after detach=%v, want nil", got)
	}
	if got := From(ctx); len(got) != 1 {
		t.Fatalf("Detach must not mutate its input, From()=%v", got)
	}
	if Detach(nil) != nil {
		t.Fatal("Detach(nil) must be nil")
	}
}

// TestMergeKeepsConfiguredHeaders checks that an explicitly configured MCP
// header is never overwritten by a forwarded one.
func TestMergeKeepsConfiguredHeaders(t *testing.T) {
	configured := map[string]string{"Authorization": "Bearer mcp-token"}
	merged := Merge(configured, map[string]string{
		"Authorization": "Bearer caller-token",
		"X-Request-Id":  "req-1",
	})

	if merged["Authorization"] != "Bearer mcp-token" {
		t.Fatalf("Authorization=%q, want the configured value to win", merged["Authorization"])
	}
	if merged["X-Request-Id"] != "req-1" {
		t.Fatalf("X-Request-Id=%q, want the forwarded value", merged["X-Request-Id"])
	}
}

// TestMergeIgnoresHeaderNameCase covers a configured name that keeps the
// operator's spelling: the forwarded copy must still lose, otherwise the
// request would carry the header twice with conflicting values.
func TestMergeIgnoresHeaderNameCase(t *testing.T) {
	merged := Merge(map[string]string{"x-request-id": "configured"}, map[string]string{"X-Request-Id": "forwarded"})

	if len(merged) != 1 || merged["x-request-id"] != "configured" {
		t.Fatalf("merged=%v, want only the configured header", merged)
	}
}

// TestMergeIntoNilMap checks that Merge allocates a destination when the caller
// has no configured headers.
func TestMergeIntoNilMap(t *testing.T) {
	merged := Merge(nil, map[string]string{"X-Tenant": "tenant-a"})
	if merged["X-Tenant"] != "tenant-a" {
		t.Fatalf("merged=%v, want the forwarded header", merged)
	}
	if nilMerge := Merge(nil, nil); nilMerge != nil {
		t.Fatalf("Merge(nil, nil)=%v, want nil", nilMerge)
	}
}
