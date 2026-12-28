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

package config

import "testing"

func TestMemorySafeZoneBytes(t *testing.T) {
	const gib = 1 << 30
	// 16 GiB total, 10 GiB available: reserve 2 GiB, headroom 8 GiB, cap total/2 = 8 GiB.
	if got := MemorySafeZoneBytes(16*gib, 10*gib); got != 8*gib {
		t.Fatalf("safe zone = %d, want 8 GiB", got)
	}
	// Low available: floor of 256 MiB applies.
	if got := MemorySafeZoneBytes(16*gib, 1*gib); got != 256<<20 {
		t.Fatalf("low-avail floor = %d, want 256 MiB", got)
	}
	if got := MemorySafeZoneBytes(0, 5*gib); got != 0 {
		t.Fatalf("unknown total must return 0, got %d", got)
	}
}

func TestDeriveDesktopIngestConcurrencyBoundsByMemory(t *testing.T) {
	const gib = 1 << 30
	// Generous 32 GiB RAM on 12 cores: parallelism exceeds the old default of 1.
	workers, pages, infer := DeriveDesktopIngestConcurrency(32*gib, 24*gib, 12)
	if workers < 2 || pages < 4 || infer < 2 {
		t.Fatalf("expected higher defaults on a 32GiB/12core machine, got w=%d p=%d k=%d", workers, pages, infer)
	}
	// Tiny/low-memory host: never more than 1 worker.
	wLow, _, _ := DeriveDesktopIngestConcurrency(2*gib, 512<<20, 12)
	if wLow != 1 {
		t.Fatalf("low-memory host must cap workers at 1, got %d", wLow)
	}
}
