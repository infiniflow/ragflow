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

package ingestor

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
)

// shutdownRecorder captures the order in which cleanup actions run.
type shutdownRecorder struct {
	order []string
}

func (r *shutdownRecorder) record(name string) { r.order = append(r.order, name) }

// The cleanup sequence must run HTTP shutdown first, then reconciler join,
// then ingestor stop — regardless of when the cleanup was registered.
func TestShutdownSequenceOrder(t *testing.T) {
	rec := &shutdownRecorder{}
	(&ingestorCleanup{
		http:       func(context.Context) error { rec.record("http"); return nil },
		reconciler: func() { rec.record("reconciler") },
		stop:       func(context.Context) { rec.record("ingestor") },
	}).run(context.Background())
	want := []string{"http", "reconciler", "ingestor"}
	if len(rec.order) != len(want) {
		t.Fatalf("cleanup order = %v, want %v", rec.order, want)
	}
	for i := range want {
		if rec.order[i] != want[i] {
			t.Fatalf("cleanup order = %v, want %v", rec.order, want)
		}
	}
}

// Adversarial: a nil HTTP shutdown (endpoint disabled) must still run the
// reconciler join and ingestor stop.
func TestShutdownSequenceWithNilHTTP(t *testing.T) {
	rec := &shutdownRecorder{}
	(&ingestorCleanup{
		http:       nil,
		reconciler: func() { rec.record("reconciler") },
		stop:       func(context.Context) { rec.record("ingestor") },
	}).run(context.Background())
	want := []string{"reconciler", "ingestor"}
	if len(rec.order) != len(want) || rec.order[0] != want[0] || rec.order[1] != want[1] {
		t.Fatalf("cleanup order = %v, want %v", rec.order, want)
	}
}

// Adversarial: the ingestor stop must receive a context with a deadline so a
// stuck worker cannot block shutdown forever.
func TestShutdownSequenceIngestorStopHasDeadline(t *testing.T) {
	var gotDeadline bool
	(&ingestorCleanup{
		http:       nil,
		reconciler: func() {},
		stop: func(ctx context.Context) {
			_, gotDeadline = ctx.Deadline()
		},
	}).run(context.Background())
	if !gotDeadline {
		t.Fatal("ingestor stop context has no deadline")
	}
}

// Regression guard for the listener-fd leak: when Serve has already returned
// (e.g. a non-ErrServerClosed serve error) its listener is untracked, so
// Shutdown alone would leave it open. The http action must close it explicitly.
func TestCleanupClosesListenerAfterServeExit(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	c := newIngestorCleanup(nil) // e is unused by the http action
	c.srv = &http.Server{}       // Serve never ran, so the listener is untracked
	c.ln = ln

	if err := c.http(context.Background()); err != nil {
		t.Fatalf("cleanup http: %v", err)
	}
	if _, err := ln.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("listener Accept after cleanup = %v, want net.ErrClosed", err)
	}
}

// Adversarial: a listen failure leaves srv set but listener nil; cleanup must
// not panic and must still report success.
func TestCleanupWithNilListener(t *testing.T) {
	c := newIngestorCleanup(nil)
	c.srv = &http.Server{}
	if err := c.http(context.Background()); err != nil {
		t.Fatalf("cleanup http with nil listener: %v", err)
	}
}
