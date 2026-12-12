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

//go:build cgo && integration

package native

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDetectedWeightsMBUsesPassedDir pins that weight detection is driven by
// the directory passed by the caller, not by a process env var. This keeps the
// shared machinery EE-agnostic and free of EE-specific env reads.
func TestDetectedWeightsMBUsesPassedDir(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"det.ort", "rec.ort"} {
		if err := os.WriteFile(filepath.Join(dir, f), make([]byte, 1024*1024), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("EE_MODEL_DIR", t.TempDir()) // stale env must NOT be consulted
	if got := detectedWeightsMB([]string{"det.ort", "rec.ort"}, dir); got != 2 {
		t.Fatalf("detectedWeightsMB = %d MiB, want 2 MiB from the passed dir", got)
	}
}

// TestDetectedWeightsMBEmptyDir pins that an empty/unresolvable dir yields 0
// instead of falling back to any env value.
func TestDetectedWeightsMBEmptyDir(t *testing.T) {
	t.Setenv("EE_MODEL_DIR", t.TempDir())
	if got := detectedWeightsMB([]string{"det.ort"}, ""); got != 0 {
		t.Fatalf("detectedWeightsMB = %d, want 0 for empty dir", got)
	}
}
