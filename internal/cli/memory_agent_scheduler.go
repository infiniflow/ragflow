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

package cli

import (
	"os/exec"
	"time"
)

type memorySchedulerStatus struct {
	Supported bool   `json:"supported"`
	Installed bool   `json:"installed"`
	Enabled   bool   `json:"enabled"`
	Kind      string `json:"kind,omitempty"`
	Timer     string `json:"timer,omitempty"`
	Service   string `json:"service,omitempty"`
	LastError string `json:"last_error,omitempty"`
}

type memoryScheduler interface {
	Install(cliPath, configPath string, env MemoryCLIEnv) error
	Uninstall(env MemoryCLIEnv) error
	Status(env MemoryCLIEnv) memorySchedulerStatus
	Wake(env MemoryCLIEnv) error
}

func defaultMemoryScheduler(env MemoryCLIEnv) memoryScheduler {
	if env.Scheduler != nil {
		return env.Scheduler
	}
	return newMemoryScheduler(env)
}

func runSchedulerCommand(env MemoryCLIEnv, name string, args ...string) error {
	if env.RunCommand != nil {
		return env.RunCommand(name, args...)
	}
	cmd := exec.Command(name, args...)
	cmd.WaitDelay = 5 * time.Second
	return cmd.Run()
}

func startSchedulerCommand(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.WaitDelay = 2 * time.Second
	return cmd.Start()
}
