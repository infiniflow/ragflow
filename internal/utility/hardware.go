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
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/mem"
)

// GPUInfo describes one detected GPU card.
type GPUInfo struct {
	Index    int    `json:"index"`
	Model    string `json:"model"`
	MemoryMB uint64 `json:"memory_mb"`
}

type HardwareInfo struct {
	Arch     string    `json:"Arch"`
	CPUCores int       `json:"CPUCores"`
	Memory   uint64    `json:"Memory"`
	OS       string    `json:"OS"`
	GPUs     []GPUInfo `json:"GPUs,omitempty"`
}

func GetHardwareInfo() (*HardwareInfo, error) {
	logicalCores, err := cpu.Counts(true)
	if err != nil {
		return nil, fmt.Errorf("fail to get logical cores count: %w", err)
	}

	vmStat, err := mem.VirtualMemory()
	if err != nil {
		return nil, fmt.Errorf("fail to get virtual memory info: %w", err)
	}

	return &HardwareInfo{
		Arch:     runtime.GOARCH,
		CPUCores: logicalCores,
		Memory:   vmStat.Total,
		OS:       runtime.GOOS,
		GPUs:     detectGPUs(),
	}, nil
}

// detectGPUs queries nvidia-smi for every GPU's model and total VRAM (MiB).
// GPU detection is best-effort: a host without nvidia-smi or with no GPUs
// returns nil rather than failing the hardware endpoint.
func detectGPUs() []GPUInfo {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=name,memory.total", "--format=csv,noheader,nounits").Output()
	if err != nil {
		return nil
	}
	var gpus []GPUInfo
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, ",")
		if len(parts) < 2 {
			continue
		}
		model := strings.TrimSpace(parts[0])
		mb, err := strconv.ParseUint(strings.TrimSpace(parts[1]), 10, 64)
		if err != nil || model == "" {
			continue
		}
		gpus = append(gpus, GPUInfo{Index: len(gpus), Model: model, MemoryMB: mb})
	}
	return gpus
}
