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

//go:build cgo

// Package pdfsync provides a single process-wide mutex that serializes ALL
// access to the PDFium C library, regardless of which Go binding issues the
// call.
//
// Both the cgo pdfium binding (package pdfium) and the Rust pdf_oxide binding
// (package pdfoxide) are linked into the same final binary against the same
// PDFium static library. build.sh collapses the duplicate FPDF_* symbols with
// --allow-multiple-definition, so the process contains exactly ONE PDFium
// instance. PDFium is documented as NOT thread-safe for any call — concurrent
// calls corrupt the global heap and crash with SIGSEGV even when the calls
// operate on different documents.
//
// Therefore every native entry point in either binding must hold this one
// shared lock. Two independent mutexes would give the illusion of safety
// while still allowing a cgo pdfium call and a Rust pdf_oxide call to
// interleave onto the same PDFium instance. A single shared mutex is correct
// in both the one-instance and the (hypothetical, build-breaking) two-instance
// cases; two mutexes are only correct in the two-instance case.
package pdfsync

import (
	"context"

	"golang.org/x/sync/semaphore"
)

// Mu serializes all PDFium C API calls across every binding linked into the
// process. A single permit lets callers cancel a wait without interrupting
// a native call or leaving a goroutine queued on the lock.
var Mu = semaphore.NewWeighted(1)

// WithContext waits for the shared PDFium mutex or ctx cancellation.
// Once started, f runs to completion under the lock.
func WithContext(ctx context.Context, f func()) error {
	if err := Mu.Acquire(ctx, 1); err != nil {
		return err
	}
	defer Mu.Release(1)
	f()
	return nil
}

// With runs f while holding the shared PDFium mutex.
func With(f func()) {
	_ = WithContext(context.Background(), f)
}

// WithErr runs f while holding the shared PDFium mutex and propagates its
// error unchanged.
func WithErr(f func() error) (err error) {
	With(func() { err = f() })
	return err
}
