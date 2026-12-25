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

//go:build !linux

package cli

import (
	"errors"
	"os/exec"
)

type memorySchedulerUnsupported struct{}

func newMemoryScheduler(env MemoryCLIEnv) memoryScheduler {
	if env.Scheduler != nil {
		return env.Scheduler
	}
	return &memorySchedulerUnsupported{}
}

func (s *memorySchedulerUnsupported) Install(string, string, MemoryCLIEnv) error {
	return errors.New("user-level scheduling is supported on Linux only")
}

func (s *memorySchedulerUnsupported) Uninstall(MemoryCLIEnv) error { return nil }

func (s *memorySchedulerUnsupported) Status(MemoryCLIEnv) memorySchedulerStatus {
	return memorySchedulerStatus{Supported: false, Kind: "unsupported"}
}

func (s *memorySchedulerUnsupported) Wake(env MemoryCLIEnv) error {
	// Non-Linux has no user timer; wake a detached local flush process instead
	// of silently dropping the wake-up.
	exe, err := env.executable()
	if err != nil || exe == "" {
		return nil
	}
	configPath, err := resolveMemoryAgentConfigPath("", false, env)
	if err != nil {
		return nil
	}
	cmd := exec.Command(exe, "memory", "flush", "--config", configPath)
	return cmd.Start()
}
