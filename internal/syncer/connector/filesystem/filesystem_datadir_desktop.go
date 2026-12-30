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

package filesystem

import (
	"path/filepath"
	"strings"
	"sync"
)

var filesystemDataDirState struct {
	mu   sync.RWMutex
	path string // canonical absolute data directory path, "" when unset
}

func canonicalDirPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	p = filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	return p
}

// SetFilesystemInternalDataDir records the desktop engine's own data directory
// so a folder source rooted above it never indexes the engine's own SQLite DB,
// object blobs or index files (self-indexing feedback loop). Called once at
// desktop startup from EnsureLocalSourceTables. Both sides are canonicalized
// with EvalSymlinks so macOS /var vs /private/var symlink forms always match.
func SetFilesystemInternalDataDir(dir string) {
	canon := canonicalDirPath(dir)
	filesystemDataDirState.mu.Lock()
	filesystemDataDirState.path = canon
	filesystemDataDirState.mu.Unlock()
}

func internalDataDirPath() string {
	filesystemDataDirState.mu.RLock()
	defer filesystemDataDirState.mu.RUnlock()
	return filesystemDataDirState.path
}

// FilesystemPathIsDataDir reports whether root IS the data directory itself.
func FilesystemPathIsDataDir(root string) bool {
	dataDir := internalDataDirPath()
	if dataDir == "" || root == "" {
		return false
	}
	return canonicalDirPath(root) == dataDir
}

// isInternalDataDirRel reports whether relSlash (a path relative to root)
// points at or into the internal data directory when dataDir sits inside root.
func isInternalDataDirRel(root, relSlash string) bool {
	dataDir := internalDataDirPath()
	if dataDir == "" || root == "" {
		return false
	}
	relToData, err := filepath.Rel(canonicalDirPath(root), dataDir)
	if err != nil {
		return false
	}
	relData := filepath.ToSlash(relToData)
	if relData == "." || relData == ".." || strings.HasPrefix(relData, "../") {
		return false
	}
	return relSlash == relData || strings.HasPrefix(relSlash, relData+"/")
}
