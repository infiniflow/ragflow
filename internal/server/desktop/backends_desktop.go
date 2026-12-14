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

package desktop

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"ragflow/internal/desktop"
	"ragflow/internal/server/bootstrap"
)

// defaultDesktopDataDir is created under the user's home when neither
// --data-dir, RAGFLOW_DESKTOP_DATA_DIR nor the settings file names one.
const defaultDesktopDataDir = ".ragflow"

// startDesktopBackends boots the in-process document engine, cache, message
// queue and object store under one data directory, repoints the parsed
// configuration at them and returns the function that stops them. That function
// is never nil, so main() can defer it unconditionally.
//
// The desktop build has no entry point of its own: ragflow_server.go's main runs
// this before the configuration is read, so the tag decides which backends exist
// rather than how the server starts.
func StartDesktopBackends(ctx context.Context, arguments *bootstrap.ServerArgs) (func(), error) {
	// The settings file is read before the data directory is known: it is what
	// names it. A malformed file is reported and ignored, so a half-written
	// editor save cannot stop the app from starting.
	settingsFile, settingsErr := ResolveSettingsFile(arguments.DesktopSettingsFile)
	if settingsErr != nil {
		// Without a config directory the app still starts on its default or
		// --data-dir; only the in-app setting is unavailable, and the handler
		// says that explicitly.
		fmt.Fprintf(os.Stderr, "Desktop settings are unavailable: %v\n", settingsErr)
		settingsFile = ""
	}
	settings, loadErr := LoadDesktopSettings(settingsFile)
	if loadErr != nil {
		fmt.Fprintf(os.Stderr, "Ignoring the desktop settings in %s: %v\n", settingsFile, loadErr)
	}
	dataDir, source, err := desktopDataDir(arguments.DataDir, settings)
	if err != nil {
		return nil, fmt.Errorf("resolve the data directory: %w", err)
	}
	// Say which directory this run owns and why: when the UI changed it, the
	// next start is the only place the change becomes visible.
	// A saved directory can disappear between runs (an external disk that is
	// not mounted). Falling back keeps the app usable — and says why — instead
	// of refusing to start with no window in which to fix the setting.
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		fallback, fallbackErr := defaultDesktopDataDirPath()
		if fallbackErr != nil || fallback == dataDir {
			return nil, fmt.Errorf("create the data directory %s: %w", dataDir, err)
		}
		fmt.Fprintf(os.Stderr, "Working directory %s is unusable (%v); falling back to %s\n", dataDir, err, fallback)
		dataDir = fallback
		if err := os.MkdirAll(dataDir, 0o755); err != nil {
			return nil, fmt.Errorf("create the data directory %s: %w", dataDir, err)
		}
		source = "the default (fallback)"
	}
	fmt.Fprintf(os.Stderr, "Desktop data directory: %s (from %s)\n", dataDir, source)

	// A desktop installation keeps its configuration next to its data unless
	// -f points elsewhere.
	if arguments.ConfigPath == nil {
		cfg := filepath.Join(dataDir, "service_conf.yaml")
		if _, statErr := os.Stat(cfg); statErr == nil {
			arguments.ConfigPath = &cfg
		}
	}

	if arguments.Mode != nil && *arguments.Mode == "migrate" {
		if err := os.MkdirAll(dataDir, 0o755); err != nil {
			return nil, fmt.Errorf("create desktop data directory: %w", err)
		}
		bootstrap.SetDesktopEndpoints(bootstrap.DesktopEndpoints{
			DataDir:      dataDir,
			SettingsFile: settingsFile,
		})
		return func() {}, nil
	}

	runtime, err := desktop.Start(ctx, dataDir)
	if err != nil {
		return nil, fmt.Errorf("start the backends in %s: %w", dataDir, err)
	}

	bootstrap.SetDesktopEndpoints(bootstrap.DesktopEndpoints{
		KvrocksAddr:     runtime.KvrocksAddr,
		KvrocksPassword: runtime.KvrocksPassword,
		NATSHost:        runtime.NATSHost,
		NATSPort:        runtime.NATSPort,
		S3Endpoint:      runtime.S3Endpoint,
		S3AccessKey:     runtime.S3AccessKey,
		S3SecretKey:     runtime.S3SecretKey,
		InfinityAddr:    runtime.InfinityAddr,
		DataDir:         runtime.DataDir,
		SettingsFile:    settingsFile,
	})

	return func() {
		if closeErr := runtime.Close(); closeErr != nil {
			fmt.Fprintf(os.Stderr, "Failed to stop the desktop backends: %v\n", closeErr)
		}
	}, nil
}

// desktopDataDir resolves where the in-process backends keep their state:
// --data-dir first, then RAGFLOW_DESKTOP_DATA_DIR, then the working directory
// the UI saved, then ~/.ragflow. The second return value names the source for
// the startup log.
func desktopDataDir(flagValue *string, settings DesktopSettings) (string, string, error) {
	if flagValue != nil && strings.TrimSpace(*flagValue) != "" {
		return strings.TrimSpace(*flagValue), "the --data-dir flag", nil
	}
	if env := strings.TrimSpace(os.Getenv("RAGFLOW_DESKTOP_DATA_DIR")); env != "" {
		return env, "RAGFLOW_DESKTOP_DATA_DIR", nil
	}
	if settings.DataDir != "" {
		return settings.DataDir, "the settings file", nil
	}
	dir, err := defaultDesktopDataDirPath()
	if err != nil {
		return "", "", err
	}
	// 0.24 kept its data one level deeper. Say so instead of starting empty and
	// looking like the index was lost; the UI can point at the old directory.
	if _, err := os.Stat(filepath.Join(dir, "metadata.db")); errors.Is(err, fs.ErrNotExist) {
		legacy := filepath.Join(dir, "desktop")
		if _, legacyErr := os.Stat(filepath.Join(legacy, "metadata.db")); legacyErr == nil {
			fmt.Fprintf(os.Stderr, "Note: an older working directory exists at %s; choose it in Settings -> Preferences to keep using its data.\n", legacy)
		}
	}
	return dir, "the default", nil
}

// defaultDesktopDataDirPath is ~/.ragflow on every platform.
func defaultDesktopDataDirPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, defaultDesktopDataDir), nil
}
