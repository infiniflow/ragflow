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

// Regression guard for the listener-fd leak: when Serve has already returned
// (e.g. a non-ErrServerClosed serve error) its listener is untracked, so
// Shutdown alone would leave it open. closeHTTPServer must close it explicitly.
func TestCloseHTTPServerClosesListenerAfterServeExit(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	srv := &http.Server{} // Serve never ran, so the listener is untracked

	if err := closeHTTPServer(context.Background(), srv, ln); err != nil {
		t.Fatalf("closeHTTPServer: %v", err)
	}
	if _, err := ln.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("listener Accept after cleanup = %v, want net.ErrClosed", err)
	}
}

// Adversarial: a listen failure leaves srv set but listener nil; cleanup must
// not panic and must still report success.
func TestCloseHTTPServerWithNilListener(t *testing.T) {
	srv := &http.Server{}
	if err := closeHTTPServer(context.Background(), srv, nil); err != nil {
		t.Fatalf("closeHTTPServer with nil listener: %v", err)
	}
}
