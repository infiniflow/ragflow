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

package utility

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGetHardwareInfoDetectsGPUs(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf 'NVIDIA H100 80GB HBM3, 81559\\nNVIDIA GeForce RTX 4090, 24564\\n'\n"
	if err := os.WriteFile(filepath.Join(dir, "nvidia-smi"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	info, err := GetHardwareInfo()
	if err != nil {
		t.Fatalf("GetHardwareInfo: %v", err)
	}
	want := []GPUInfo{
		{Index: 0, Model: "NVIDIA H100 80GB HBM3", MemoryMB: 81559},
		{Index: 1, Model: "NVIDIA GeForce RTX 4090", MemoryMB: 24564},
	}
	if len(info.GPUs) != len(want) {
		t.Fatalf("GPUs = %+v, want %+v", info.GPUs, want)
	}
	for i := range want {
		if info.GPUs[i] != want[i] {
			t.Fatalf("GPUs[%d] = %+v, want %+v", i, info.GPUs[i], want[i])
		}
	}
}

func TestGetHardwareInfoWithoutGPU(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)

	info, err := GetHardwareInfo()
	if err != nil {
		t.Fatalf("GetHardwareInfo must not fail without nvidia-smi: %v", err)
	}
	if len(info.GPUs) != 0 {
		t.Fatalf("GPUs = %+v, want empty", info.GPUs)
	}
}
