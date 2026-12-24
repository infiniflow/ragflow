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

package knowledge_compile

import (
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

// TestKCCompileConcurrencyOverride locks the KC_COMPILE_CONCURRENCY env
// override: unset / zero / negative / non-numeric all mean "no override" (0),
// and a positive value is returned as-is. Mirrors TestStructureBatchCap.
func TestKCCompileConcurrencyOverride(t *testing.T) {
	const key = "KC_COMPILE_CONCURRENCY"
	cases := []struct {
		name string
		set  string // "" means unset
		want int
	}{
		{"unset", "", 0},
		{"zero", "0", 0},
		{"negative", "-2", 0},
		{"non-numeric", "xyz", 0},
		{"positive", "8", 8},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			orig, had := os.LookupEnv(key)
			if c.set == "" {
				os.Unsetenv(key)
			} else {
				os.Setenv(key, c.set)
			}
			t.Cleanup(func() {
				if had {
					os.Setenv(key, orig)
				} else {
					os.Unsetenv(key)
				}
			})
			if got := kcCompileConcurrencyOverride(); got != c.want {
				t.Fatalf("kcCompileConcurrencyOverride() = %d, want %d (env=%q)", got, c.want, c.set)
			}
		})
	}
}

func TestRunCompilerJobsDoesNotCancelSiblingsOnTransientError(t *testing.T) {
	var ran atomic.Int32
	jobs := make([]CompilerJob, 0, 40)
	jobs = append(jobs, func() error {
		return errors.New("API request failed with status 429")
	})
	for i := 0; i < 39; i++ {
		jobs = append(jobs, func() error {
			time.Sleep(5 * time.Millisecond)
			ran.Add(1)
			return nil
		})
	}
	if err := runCompilerJobs(t.Context(), jobs); err == nil {
		t.Fatal("runCompilerJobs returned nil for a failing job")
	}
	if got := ran.Load(); got != 39 {
		t.Fatalf("sibling jobs completed = %d, want 39 (transient error must not cancel queued work)", got)
	}
}
