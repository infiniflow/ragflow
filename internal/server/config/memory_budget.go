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

// MemorySafeZoneBytes computes the memory budget background indexing may use
// without starving the OS, UI and foreground API:
// reserve = max(total/8, 1 GiB), headroom = max(available - reserve, 0), and
// safe = clamp(headroom, min(256 MiB, total/2), total/2). Returns 0 when total
// memory is unknown/zero.
func MemorySafeZoneBytes(total, available uint64) uint64 {
	if total == 0 {
		return 0
	}
	const gib = 1 << 30
	reserve := total / 8
	if reserve < gib {
		reserve = gib
	}
	var headroom uint64
	if available > reserve {
		headroom = available - reserve
	}
	half := total / 2
	floor := uint64(256 << 20)
	if half < floor {
		floor = half
	}
	safe := headroom
	if safe > half {
		safe = half
	}
	if safe < floor {
		safe = floor
	}
	return safe
}

// DeriveDesktopIngestConcurrency picks default ingestor worker, page and ONNX
// inference concurrency from machine memory and CPU cores. Pure function so
// policy is unit-testable without depending on the test host's RAM.
func DeriveDesktopIngestConcurrency(totalMem, availableMem uint64, numCPU int) (workers, pageConcurrency, inferenceConcurrency int) {
	if numCPU < 1 {
		numCPU = 1
	}
	safe := MemorySafeZoneBytes(totalMem, availableMem)
	// Reserve 512 MiB per concurrent document ingest worker (pages + chunks +
	// transient buffers).
	byMem := uint64(1)
	if safe >= 512<<20 {
		byMem = safe / (512 << 20)
	}
	cpuWorkers := max(2, numCPU/3)
	workers = min(int(byMem), cpuWorkers, 6)
	if workers < 1 {
		workers = 1
	}

	byPageMem := uint64(1)
	if safe >= 256<<20 {
		byPageMem = safe / (256 << 20)
	}
	pageConcurrency = min(max(4, numCPU/2), 8, int(byPageMem), 16)
	if pageConcurrency < 1 {
		pageConcurrency = 1
	}

	inferenceConcurrency = min(max(1, numCPU/2), 4, numCPU)
	if inferenceConcurrency < 1 {
		inferenceConcurrency = 1
	}
	return workers, pageConcurrency, inferenceConcurrency
}
