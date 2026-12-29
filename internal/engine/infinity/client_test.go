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

package infinity

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"ragflow/internal/common"

	infinity "github.com/infiniflow/infinity-go-sdk"
)

// TestPoolExhaustedError_Contract exercises the real poolExhaustedError type
// that checkoutConn returns when the connection pool is saturated. It is the
// exact value the admin PingEngine handler surfaces as HTTP 503, so it must
// keep reporting CodeConnectionPoolExhausted. No live Infinity is required.
func TestPoolExhaustedError_Contract(t *testing.T) {
	pe := &poolExhaustedError{caller: "SearchMetadata", cause: context.DeadlineExceeded}

	if pe.Code() != common.CodeConnectionPoolExhausted {
		t.Fatalf("Code() = %v, want %v", pe.Code(), common.CodeConnectionPoolExhausted)
	}

	wantMsg := "Infinity connection pool exhausted while SearchMetadata"
	if pe.Error() != wantMsg {
		t.Fatalf("Error() = %q, want %q", pe.Error(), wantMsg)
	}
	if pe.Message() != wantMsg {
		t.Fatalf("Message() = %q, want %q", pe.Message(), wantMsg)
	}

	// When wrapped, errors.As must still extract it and keep the same code.
	wrapped := fmt.Errorf("outer: %w", pe)
	if !errors.Is(wrapped, context.DeadlineExceeded) {
		t.Fatalf("wrapped pool error lost checkout deadline: %v", wrapped)
	}
	var extracted *poolExhaustedError
	if !errors.As(wrapped, &extracted) {
		t.Fatalf("errors.As failed to extract *poolExhaustedError from %v", wrapped)
	}
	if extracted.Code() != common.CodeConnectionPoolExhausted {
		t.Fatalf("extracted Code() = %v, want %v", extracted.Code(), common.CodeConnectionPoolExhausted)
	}
}

// TestResolvePoolMaxSize covers the INFINITY_POOL_MAX_SIZE knob: unset/invalid
// values fall back to the default rather than becoming unbounded.
func TestResolvePoolMaxSize(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want int
	}{
		{"unset", "", defaultPoolMaxSize},
		{"valid", "16", 16},
		{"zero rejected", "0", defaultPoolMaxSize},
		{"negative rejected", "-3", defaultPoolMaxSize},
		{"non-numeric rejected", "many", defaultPoolMaxSize},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("INFINITY_POOL_MAX_SIZE", tc.raw)
			if got := resolvePoolMaxSize(); got != tc.want {
				t.Fatalf("resolvePoolMaxSize() = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestResolvePoolMaxIdle covers the INFINITY_POOL_MAX_IDLE knob: unset/invalid
// values fall back to the default, and the result is always clamped to MaxOpen.
func TestResolvePoolMaxIdle(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		maxOpen int
		want    int
	}{
		{"unset falls back to default", "", 8, defaultMaxIdleConnections},
		{"valid value used", "5", 8, 5},
		{"clamped to maxOpen", "5", 3, 3},
		{"default clamped to small maxOpen", "", 1, 1},
		{"zero rejected", "0", 8, defaultMaxIdleConnections},
		{"negative rejected", "-2", 8, defaultMaxIdleConnections},
		{"non-numeric rejected", "lots", 8, defaultMaxIdleConnections},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("INFINITY_POOL_MAX_IDLE", tc.raw)
			if got := resolvePoolMaxIdle(tc.maxOpen); got != tc.want {
				t.Fatalf("resolvePoolMaxIdle(%d) = %d, want %d", tc.maxOpen, got, tc.want)
			}
		})
	}
}

// TestEnsureDeadline covers the core of the bounded-latency fix: callers that
// pass context.Background() (no deadline) must get one applied, while callers
// that already carry a deadline are left untouched and their cancel is not
// hijacked by the no-op cancel returned for them.
func TestEnsureDeadline(t *testing.T) {
	// nil ctx -> gets a deadline and a real cancel func.
	ctx, cancel := ensureDeadline(nil, 50*time.Millisecond)
	defer cancel()
	if _, ok := ctx.Deadline(); !ok {
		t.Fatal("expected deadline on ctx built from nil")
	}

	// ctx already carrying a deadline -> returned unchanged with a no-op cancel.
	base, baseCancel := context.WithTimeout(context.Background(), time.Second)
	defer baseCancel()
	got, noop := ensureDeadline(base, 50*time.Millisecond)
	if got != base {
		t.Fatal("expected same context when a deadline already exists")
	}
	noop() // must be safe to call and must not cancel the caller's context.
	select {
	case <-got.Done():
		t.Fatal("no-op cancel must not cancel the caller's context")
	default:
	}

	// plain Background -> gets a deadline applied.
	bctx, bcancel := ensureDeadline(context.Background(), 50*time.Millisecond)
	defer bcancel()
	if _, ok := bctx.Deadline(); !ok {
		t.Fatal("expected deadline on Background-derived ctx")
	}
}

func TestRecordSearchTableOpenError(t *testing.T) {
	missing := infinity.NewInfinityException(int(infinity.ErrorCodeTableNotExist), "missing")
	other := errors.New("permission check failed: policy not found")
	if recordSearchTableOpenError(missing, true) {
		t.Fatal("a table not yet written should not fail strict lookup")
	}
	if !recordSearchTableOpenError(other, true) {
		t.Fatal("strict lookup must surface errors other than a typed missing table")
	}
	if recordSearchTableOpenError(other, false) {
		t.Fatal("ordinary search must retain its existing policy")
	}
}
