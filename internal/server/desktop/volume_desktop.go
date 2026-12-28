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
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// checkDataDirVolumeMounted refuses to create or open a data directory inside
// an external/removable mount point that is not currently mounted. Creating a
// fresh folder under an unplugged mount point on the system disk would otherwise
// look to the user as if all their knowledge bases vanished.
func checkDataDirVolumeMounted(path string) error {
	root, mounted := externalMountRoot(path)
	if root == "" || mounted {
		return nil
	}
	return fmt.Errorf("the volume for working directory %s is not mounted (expected at %s); mount the drive and restart, or edit %s", path, root, settingsFileHint())
}

func settingsFileHint() string {
	if p, err := ResolveSettingsFile(nil); err == nil {
		return p
	}
	return "settings.json"
}

// candidateMountRoot maps a slash-normalized absolute path to its conventional
// external-volume mount root for the given GOOS, or "" when the path is not
// under a conventional mount prefix (e.g. inside $HOME). Pure function so
// macOS, Linux and Windows rules are all unit-testable on one machine.
func candidateMountRoot(goos, absSlash string) string {
	switch goos {
	case "darwin":
		parts := strings.Split(absSlash, "/")
		// [ "", "Volumes", "<name>", ... ]
		if len(parts) >= 3 && parts[1] == "Volumes" && parts[2] != "" {
			return "/Volumes/" + parts[2]
		}
	case "linux":
		parts := strings.Split(absSlash, "/")
		// /run/media/<user>/<vol>/... (systemd-udisks default on Fedora/openSUSE/Arch)
		if len(parts) >= 5 && parts[1] == "run" && parts[2] == "media" && parts[3] != "" && parts[4] != "" {
			return "/run/media/" + parts[3] + "/" + parts[4]
		}
		// /media/<label>/... (direct mount) vs /media/<user>/<vol>/... (udisks user dir):
		// caller disambiguates with isMountPoint on /media/<parts[2]>.
		if len(parts) >= 3 && parts[1] == "media" && parts[2] != "" {
			if len(parts) >= 4 && parts[3] != "" {
				return "/media/" + parts[2] + "/" + parts[3]
			}
			return "/media/" + parts[2]
		}
		// /mnt/<vol>/...
		if len(parts) >= 3 && parts[1] == "mnt" && parts[2] != "" {
			return "/mnt/" + parts[2]
		}
	case "windows":
		norm := strings.ReplaceAll(absSlash, "/", `\`)
		// Drive-letter path: D:\... or D: -> non-system drive root D:\
		if len(norm) >= 2 && norm[1] == ':' {
			letter := strings.ToUpper(string(norm[0]))
			if letter != "C" {
				return letter + `:\`
			}
			return ""
		}
		// UNC share: \\server\share\... -> root \\server\share
		if strings.HasPrefix(norm, `\\`) {
			parts := strings.Split(strings.TrimPrefix(norm, `\\`), `\`)
			if len(parts) >= 2 && parts[0] != "" && parts[1] != "" {
				return `\\` + parts[0] + `\` + parts[1]
			}
		}
	}
	return ""
}

// externalMountRoot reports the conventional mount root of an external volume
// holding path, and whether that volume root currently exists on disk.
func externalMountRoot(path string) (root string, mounted bool) {
	clean := filepath.Clean(path)
	absSlash := filepath.ToSlash(clean)
	root = candidateMountRoot(runtime.GOOS, absSlash)

	// On Linux, if /media/<name> itself is already a separate mount point then it
	// is the mount root (e.g. /media/usbstick), not a per-user directory holding
	// /media/usbstick/ragflow. Otherwise candidateMountRoot picked <user>/<vol>.
	if runtime.GOOS == "linux" && strings.HasPrefix(absSlash, "/media/") && root != "" {
		trimmed := strings.TrimPrefix(absSlash, "/media/")
		segs := strings.Split(trimmed, "/")
		if len(segs) > 0 && segs[0] != "" {
			parentLevel := "/media/" + segs[0]
			if isMountPoint(parentLevel) {
				root = parentLevel
			}
		}
	}

	if root == "" {
		return "", true
	}
	info, err := os.Stat(root)
	if err != nil {
		return root, false
	}
	return root, info.IsDir()
}
