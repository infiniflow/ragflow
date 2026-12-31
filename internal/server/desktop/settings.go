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
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/alecthomas/kingpin/v2"

	"ragflow/internal/server/bootstrap"
)

const (
	// settingsDirectory and settingsFileName name the file under the platform
	// config directory: macOS ~/Library/Application Support, Linux
	// $XDG_CONFIG_HOME (or ~/.config), Windows %AppData%.
	settingsDirectory = "ragflow-desktop"
	settingsFileName  = "settings.json"
)

// DesktopSettings is what the desktop UI may change about the process. It is
// deliberately tiny and deliberately outside the data directory: it answers
// "where is the data directory", so it cannot live inside it.
type DesktopSettings struct {
	// DataDir is the absolute working directory the next start uses. Empty
	// means "not chosen": startup falls back to the default.
	DataDir string `json:"data_dir"`
}

// ResolveSettingsFile returns the settings file this process uses:
// --settings-file first, then RAGFLOW_DESKTOP_SETTINGS, then the platform
// config directory. The window shell passes the flag so both halves agree on one
// path without duplicating the platform rules in Rust and Go.
func ResolveSettingsFile(flagValue *string) (string, error) {
	if flagValue != nil && strings.TrimSpace(*flagValue) != "" {
		return filepath.Clean(strings.TrimSpace(*flagValue)), nil
	}
	if env := strings.TrimSpace(os.Getenv("RAGFLOW_DESKTOP_SETTINGS")); env != "" {
		return filepath.Clean(env), nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate the platform config directory: %w", err)
	}
	return filepath.Join(dir, settingsDirectory, settingsFileName), nil
}

// LoadDesktopSettings reads the file. A missing file is not an error: first run
// has no settings yet. A malformed file is an error the caller reports and
// ignores, so a half-written editor save cannot stop the app from starting.
func LoadDesktopSettings(path string) (DesktopSettings, error) {
	if strings.TrimSpace(path) == "" {
		return DesktopSettings{}, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return DesktopSettings{}, nil
		}
		return DesktopSettings{}, err
	}
	var settings DesktopSettings
	if err := json.Unmarshal(raw, &settings); err != nil {
		return DesktopSettings{}, fmt.Errorf("parse %s: %w", path, err)
	}
	settings.DataDir = strings.TrimSpace(settings.DataDir)
	return settings, nil
}

// SaveDesktopSettings writes the file atomically: a crash mid-write leaves the
// previous settings intact rather than a truncated JSON file.
func SaveDesktopSettings(path string, settings DesktopSettings) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("settings file is not configured")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	encoded, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')

	temp, err := os.CreateTemp(dir, ".settings-*.json")
	if err != nil {
		return fmt.Errorf("create a temporary settings file in %s: %w", dir, err)
	}
	tempName := temp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tempName)
		}
	}()

	if _, err := temp.Write(encoded); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write %s: %w", tempName, err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("flush %s: %w", tempName, err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close %s: %w", tempName, err)
	}
	if err := os.Chmod(tempName, 0o600); err != nil {
		return fmt.Errorf("restrict %s: %w", tempName, err)
	}
	if err := renameAtomicReplace(tempName, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	cleanup = false
	return nil
}

// ValidateDataDir turns a user-supplied path into the working directory the next
// start will use. It is strict on purpose: a bad value must be rejected while
// the user is looking at the form, not on the restart where the app would fail
// to open its stores.
func ValidateDataDir(path string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", errors.New("working directory is required")
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		trimmed = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(trimmed, "~"), "/"))
	}
	if !filepath.IsAbs(trimmed) {
		return "", fmt.Errorf("%s is not an absolute path", trimmed)
	}
	clean := filepath.Clean(trimmed)

	// The filesystem root (and a Windows drive root, whose Clean form keeps the
	// separator) would scatter metadata.db and the stores across a whole volume.
	if clean == string(filepath.Separator) {
		return "", errors.New("the filesystem root cannot be the working directory")
	}
	if volume := filepath.VolumeName(clean); volume != "" && clean == volume+string(filepath.Separator) {
		return "", fmt.Errorf("a drive root (%s) cannot be the working directory", clean)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && clean == filepath.Clean(home) {
		return "", errors.New("choose a dedicated directory rather than the home directory")
	}

	if err := checkDataDirVolumeMounted(clean); err != nil {
		return "", err
	}
	if info, err := os.Stat(clean); err == nil {
		if !info.IsDir() {
			return "", fmt.Errorf("%s is a file, not a directory", clean)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("inspect %s: %w", clean, err)
	} else if err := os.MkdirAll(clean, 0o755); err != nil {
		return "", fmt.Errorf("create %s: %w", clean, err)
	}

	// Creating the directory is not proof it is writable (read-only volume,
	// permission on the parent, quota). Prove it and leave nothing behind.
	probe, err := os.CreateTemp(clean, ".ragflow-write-*")
	if err != nil {
		return "", fmt.Errorf("%s is not writable: %w", clean, err)
	}
	probeName := probe.Name()
	if err := probe.Close(); err != nil {
		_ = os.Remove(probeName)
		return "", fmt.Errorf("%s is not writable: %w", clean, err)
	}
	if err := os.Remove(probeName); err != nil {
		return "", fmt.Errorf("%s is not writable: %w", clean, err)
	}
	return clean, nil
}

// RegisterSettingsFlag adds the desktop-only --settings-file flag. The server
// build's stub adds nothing, so its --help and argv do not mention a file it
// would never read.
func RegisterSettingsFlag(app *kingpin.Application, args *bootstrap.ServerArgs) {
	args.DesktopSettingsFile = app.Flag("settings-file",
		"Desktop settings file naming the working directory (desktop build only)").String()
}

// PrintSettingsFlagHelp prints the matching --help line.
func PrintSettingsFlagHelp() {
	fmt.Fprintln(os.Stderr, "  --settings-file string\tDesktop settings file naming the working directory")
}
