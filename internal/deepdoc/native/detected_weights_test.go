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

package native

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDetectedWeightsMBUsesPassedDir pins that adaptive-K weight detection
// reads the directory passed by the caller, not by a process env var. Four
// 1-MiB ort files (plus a 1-MiB ocr.res) are written into the passed dir; only
// the four ort files are summed, so 4 MiB must be detected even when a stale
// env points elsewhere with real weights of its own.
func TestDetectedWeightsMBUsesPassedDir(t *testing.T) {
	dir := t.TempDir()
	// One ocr.res + four fake ort files, each sized 1 MiB.
	if err := os.WriteFile(filepath.Join(dir, "ocr.res"), make([]byte, 1024*1024), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"layout.ort", "tsr.ort", "det.ort", "rec.ort"} {
		if err := os.WriteFile(filepath.Join(dir, f), make([]byte, 1024*1024), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A stale env with real weights must NOT be consulted: if the helper fell
	// back to it, this test would see 1 MiB instead of the passed dir's 4 MiB.
	stale := t.TempDir()
	for _, f := range []string{"det.ort", "rec.ort"} {
		if err := os.WriteFile(filepath.Join(stale, f), make([]byte, 1024*1024), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("EE_MODEL_DIR", stale)

	got := detectedWeightsMB([]string{"layout.ort", "tsr.ort", "det.ort", "rec.ort"}, dir)
	if got != 4 {
		t.Fatalf("detectedWeightsMB = %d MiB, want 4 MiB from the passed dir", got)
	}
}

// TestDetectedWeightsMBEmptyDir pins that an empty/unresolvable dir yields 0
// instead of falling back to any env value. The stale env holds a real weight
// so an accidental fallback is detected rather than passing vacuously.
func TestDetectedWeightsMBEmptyDir(t *testing.T) {
	stale := t.TempDir()
	if err := os.WriteFile(filepath.Join(stale, "det.ort"), make([]byte, 1024*1024), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EE_MODEL_DIR", stale)
	if got := detectedWeightsMB([]string{"det.ort"}, ""); got != 0 {
		t.Fatalf("detectedWeightsMB = %d, want 0 for an empty dir (env must not be consulted)", got)
	}
}
