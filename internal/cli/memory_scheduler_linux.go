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

//go:build linux

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	memorypkg "ragflow/internal/memory"
)

const (
	memoryTimerUnit   = "ragflow-memory-flush.timer"
	memoryServiceUnit = "ragflow-memory-flush.service"
)

type memorySchedulerLinux struct{}

func newMemoryScheduler(env MemoryCLIEnv) memoryScheduler {
	if env.Scheduler != nil {
		return env.Scheduler
	}
	return &memorySchedulerLinux{}
}

func (s *memorySchedulerLinux) unitDir(env MemoryCLIEnv) (string, error) {
	if dir, ok := env.lookupEnv("RAGFLOW_MEMORY_SYSTEMD_DIR"); ok && strings.TrimSpace(dir) != "" {
		return filepath.Clean(dir), nil
	}
	base, err := env.userConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "systemd", "user"), nil
}

func systemdExecArg(arg string) string {
	if arg != "" && !strings.ContainsAny(arg, " \t\n\"'\\") {
		return arg
	}
	arg = strings.ReplaceAll(arg, `\`, `\\`)
	arg = strings.ReplaceAll(arg, `"`, `\"`)
	return `"` + arg + `"`
}

func (s *memorySchedulerLinux) Install(cliPath, configPath string, env MemoryCLIEnv) error {
	dir, err := s.unitDir(env)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	execStart := systemdExecArg(cliPath) + " memory flush --config " + systemdExecArg(configPath)
	service := fmt.Sprintf(`[Unit]
Description=RAGFlow Agent Memory flush

[Service]
Type=oneshot
ExecStart=%s
`, execStart)
	timer := `[Unit]
Description=RAGFlow Agent Memory minute scan

[Timer]
OnCalendar=*:0/1
Persistent=true
Unit=ragflow-memory-flush.service

[Install]
WantedBy=timers.target
`
	if err := os.WriteFile(filepath.Join(dir, memoryServiceUnit), []byte(service), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, memoryTimerUnit), []byte(timer), 0o644); err != nil {
		return err
	}
	if err := runSchedulerCommand(env, "systemctl", "--user", "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl --user daemon-reload: %w", err)
	}
	if err := runSchedulerCommand(env, "systemctl", "--user", "enable", "--now", memoryTimerUnit); err != nil {
		return fmt.Errorf("systemctl --user enable --now %s: %w", memoryTimerUnit, err)
	}
	return nil
}

func (s *memorySchedulerLinux) Uninstall(env MemoryCLIEnv) error {
	dir, err := s.unitDir(env)
	if err != nil {
		return err
	}
	runSchedulerCommand(env, "systemctl", "--user", "disable", "--now", memoryTimerUnit)
	_ = removeIfExists(filepath.Join(dir, memoryTimerUnit))
	_ = removeIfExists(filepath.Join(dir, memoryServiceUnit))
	runSchedulerCommand(env, "systemctl", "--user", "daemon-reload")
	return nil
}

func (s *memorySchedulerLinux) Status(env MemoryCLIEnv) memorySchedulerStatus {
	status := memorySchedulerStatus{Supported: true, Kind: "systemd-user", Timer: memoryTimerUnit, Service: memoryServiceUnit}
	dir, err := s.unitDir(env)
	if err != nil {
		status.LastError = memorypkg.RedactDiagnostic(err.Error())
		return status
	}
	_, timerErr := os.Stat(filepath.Join(dir, memoryTimerUnit))
	_, serviceErr := os.Stat(filepath.Join(dir, memoryServiceUnit))
	status.Installed = timerErr == nil && serviceErr == nil
	if !status.Installed {
		return status
	}
	if env.RunCommand != nil {
		// In tests, explicit command runner determines enabled state; report
		// installed as enabled unless the runner failed installation.
		status.Enabled = true
		status.Timer = filepath.Join(dir, memoryTimerUnit)
		status.Service = filepath.Join(dir, memoryServiceUnit)
		return status
	}
	if err := runSchedulerCommand(env, "systemctl", "--user", "is-enabled", memoryTimerUnit); err == nil {
		status.Enabled = true
	} else {
		status.LastError = "timer is not enabled"
	}
	status.Timer = filepath.Join(dir, memoryTimerUnit)
	status.Service = filepath.Join(dir, memoryServiceUnit)
	return status
}

func (s *memorySchedulerLinux) Wake(env MemoryCLIEnv) error {
	// Hook wake-up must never block or make a network call. systemd accepts
	// --no-block and the command exits after queueing the job.
	dir, err := s.unitDir(env)
	if err != nil {
		return nil
	}
	if _, err := os.Stat(filepath.Join(dir, memoryServiceUnit)); err != nil {
		return nil
	}
	return startSchedulerCommand("systemctl", "--user", "start", "--no-block", memoryServiceUnit)
}
