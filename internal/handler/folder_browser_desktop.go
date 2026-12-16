//go:build desktop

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

package handler

import (
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
)

// hostLocalOnly refuses a request that did not arrive from this machine.
//
// Both handlers in this file act on the host itself: one lists the host's
// directories, the other draws a dialog on the host's desktop. The peer address
// is what decides, not a token and not a header: the desktop build binds
// `api.host`, 0.0.0.0 by default, so a valid token is not evidence of being
// local, and X-Forwarded-For is whatever the client chose to send.
func hostLocalOnly(c *gin.Context) bool {
	host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err != nil {
		respondNotHostLocal(c)
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		respondNotHostLocal(c)
		return false
	}
	return true
}

func respondNotHostLocal(c *gin.Context) {
	common.RespondError(c, common.CodeForbidden,
		"this endpoint only serves requests from the machine that runs the desktop backend")
}

// folderEntry is one folder the page can show or enter.
type folderEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// BrowseFolders lists the folders directly under `path`, plus the volumes to
// start from and the folder one level up.
//
// The native dialog is the desktop's own chooser, but it can only be drawn from
// a session that owns a desktop: the sidecar started from a shell on a service
// window station (an ssh login, a scheduled task) cannot show one, and neither
// can a headless host. This endpoint is the same capability without the window:
// the page walks the tree the sidecar can already read and the selected folder
// is then attached exactly like a hand-typed path.
func BrowseFolders(c *gin.Context) {
	if !hostLocalOnly(c) {
		return
	}
	includeHidden := strings.EqualFold(strings.TrimSpace(c.Query("include_hidden")), "1") ||
		strings.EqualFold(strings.TrimSpace(c.Query("include_hidden")), "true")
	current, parent, folders, err := readFolder(strings.TrimSpace(c.Query("path")), includeHidden)
	if err != nil {
		common.RespondError(c, common.CodeDataError, err.Error())
		return
	}
	common.RespondSuccess(c, gin.H{
		"path":    current,
		"parent":  parent,
		"folders": folders,
		"roots":   folderRoots(),
	}, "")
}

// readFolder resolves one directory: its absolute path, the folder above it and
// the folders it holds. An empty path lists nothing — the page starts on the
// roots, so opening the browser costs no filesystem walk it does not need.
func readFolder(path string, includeHidden bool) (string, string, []folderEntry, error) {
	if path == "" {
		return "", "", []folderEntry{}, nil
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", "", nil, fmt.Errorf("resolve %s: %w", path, err)
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return "", "", nil, fmt.Errorf("open %s: %w", absolute, err)
	}
	if !info.IsDir() {
		return "", "", nil, fmt.Errorf("%s is not a folder", absolute)
	}
	entries, err := os.ReadDir(absolute)
	if err != nil {
		return "", "", nil, fmt.Errorf("read %s: %w", absolute, err)
	}
	folders := make([]folderEntry, 0, len(entries))
	for _, entry := range entries {
		// Symlinks are skipped: a link loop would make the tree unbounded, and a
		// folder reached through one is still reachable from its real path.
		if !entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 ||
			(!includeHidden && strings.HasPrefix(entry.Name(), ".")) {
			continue
		}
		folders = append(folders, folderEntry{
			Name: entry.Name(),
			Path: filepath.Join(absolute, entry.Name()),
		})
	}
	sort.Slice(folders, func(i, j int) bool {
		return strings.ToLower(folders[i].Name) < strings.ToLower(folders[j].Name)
	})
	return absolute, folderParent(absolute), folders, nil
}

// folderParent returns the directory above absolute, or "" when absolute is a
// volume root: the page then goes back to the volume list rather than above it.
func folderParent(absolute string) string {
	parent := filepath.Dir(absolute)
	if parent == absolute || parent == "." {
		return ""
	}
	return parent
}

// folderRoots lists the volumes the browser can start from. Windows has one per
// drive letter; everywhere else the filesystem has a single root.
func folderRoots() []folderEntry {
	if runtime.GOOS != "windows" {
		return []folderEntry{{Name: "/", Path: "/"}}
	}
	roots := make([]folderEntry, 0, 4)
	for letter := 'A'; letter <= 'Z'; letter++ {
		path := string(letter) + `:\`
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			roots = append(roots, folderEntry{Name: path, Path: path})
		}
	}
	return roots
}
