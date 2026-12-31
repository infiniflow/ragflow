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

//go:build desktop

package config

import (
	"net"
	"runtime"
	"strconv"

	"github.com/shirou/gopsutil/v4/mem"
)

// ApplyDesktopIngestorDefaults runs AFTER server.Init parses service_conf.yaml.
func ApplyDesktopIngestorDefaults(c *Config) {
	var totalMem, availMem uint64
	if vm, err := mem.VirtualMemory(); err == nil {
		totalMem, availMem = vm.Total, vm.Available
	}
	applyDesktopIngestorBudget(c, totalMem, availMem)
}

func applyDesktopIngestorBudget(c *Config, totalMem, availMem uint64) {
	if c == nil {
		return
	}
	cpuBudget := runtime.GOMAXPROCS(0)
	workers, pageConc, inferConc := DeriveDesktopIngestConcurrency(totalMem, availMem, cpuBudget)

	// The shipped service_conf.yaml carries explicit values for server defaults
	// (workers=1, page=2, inference=1); on desktop those stock values should be
	// lifted to the machine's memory budget. Only non-stock YAML values or
	// environment variables (highest precedence inside the getters) override.
	if c.ingestor.ConcurrentWorkers <= 1 {
		c.ingestor.ConcurrentWorkers = workers
	}
	c.ingestor.ConcurrentWorkersSet = true
	if c.ingestor.PageConcurrency <= 2 {
		c.ingestor.PageConcurrency = pageConc
	}
	c.ingestor.PageConcurrencySet = true
	if !c.ingestor.deepDocInferenceConcurrencySet || c.ingestor.deepDocInferenceConcurrency <= 1 {
		c.ingestor.deepDocInferenceConcurrency = inferConc
		c.ingestor.deepDocInferenceConcurrencySet = true
	}

	// Loopback-only internal HTTP listeners with port-collision avoidance.
	c.ingestor.Host = "127.0.0.1"
	c.ingestor.Port = desktopInternalHTTPPort(c.ingestor.Port)
	c.syncer.Host = "127.0.0.1"
	c.syncer.Port = desktopInternalHTTPPort(c.syncer.Port)
}

func desktopInternalHTTPPort(preferred int) int {
	if preferred > 0 {
		if ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(preferred))); err == nil {
			_ = ln.Close()
			return preferred
		}
	}
	if ln, err := net.Listen("tcp", "127.0.0.1:0"); err == nil {
		port := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
		return port
	}
	return preferred
}
