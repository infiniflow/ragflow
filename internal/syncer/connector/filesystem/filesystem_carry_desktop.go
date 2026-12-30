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
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
)

const (
	maxCarryDirtyEntries = 20000
	maxCarryBytesPerFile = 1 << 30 // refuse to hash >1GiB into CPU cache loops (caller skips oversized first)
)

// filesystemCarryCache is a double-condition digest cache: a file is only
// exempt from re-hashing when BOTH its (size, mtime_ns, dev:ino identity) match
// the hash-time fingerprint AND no filesystem notification named the file, its
// parent directory or an ancestor directory since the hash. Queue overflow or a
// burst over maxCarryDirtyEntries invalidates the whole tree once. The cache
// lives in process memory only, so a restart always hashes fresh once.
type filesystemCarryCache struct {
	mu       sync.Mutex
	entries  map[string]carryDigest // key: root + "\x00" + rel
	dirtyRel map[string]map[string]uint64
	dirtyDir map[string]map[string]uint64
	overflow map[string]uint64
	seq      uint64
}

type carryDigest struct {
	statKey string
	digest  string
	seq     uint64
}

var carryStore = &filesystemCarryCache{
	entries:  map[string]carryDigest{},
	dirtyRel: map[string]map[string]uint64{},
	dirtyDir: map[string]map[string]uint64{},
	overflow: map[string]uint64{},
}

func carryStatKey(info os.FileInfo, rel string) string {
	return fmt.Sprintf("%d:%d:%s", info.Size(), info.ModTime().UnixNano(), filesystemIdentity(info, rel))
}

// contentDigest returns the cached SHA-256 hex digest if both carry conditions
// hold, or hashes the file (streaming 128 KiB chunks) and stores it. When
// fileChangedDuringRead (size/mtime changed while hashing) is detected it
// returns ok=false so the caller can defer this file rather than trust a hash
// of half-written bytes.
func (c *filesystemCarryCache) digestFor(root, rel, absPath string, info os.FileInfo) (digest string, ok bool) {
	if info.Size() > maxCarryBytesPerFile {
		return "", false
	}
	statKey := carryStatKey(info, rel)
	key := root + "\x00" + rel

	c.mu.Lock()
	c.seq++
	nowSeq := c.seq
	if e, found := c.entries[key]; found && e.statKey == statKey {
		if c.isCleanLocked(root, rel, e.seq) {
			c.mu.Unlock()
			return e.digest, true
		}
	}
	c.mu.Unlock()

	// Hash outside the lock so parallel readers are not blocked; verify the
	// file's stat before and after reading to avoid caching a torn digest.
	before := info
	f, err := os.Open(absPath)
	if err != nil {
		return "", false
	}
	h := sha256.New()
	_, copyErr := io.CopyBuffer(h, f, make([]byte, 128*1024))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		return "", false
	}
	after, statErr := os.Stat(absPath)
	if statErr != nil || carryStatKey(after, rel) != carryStatKey(before, rel) {
		// File changed while we were hashing: do not cache, report failure so
		// caller skips this round and re-syncs on a later pass.
		return "", false
	}
	// 16 bytes -> 32 hex chars, matching the content_hash varchar(32) column
	// convention while giving 128 bits of content identity.
	sum := hex.EncodeToString(h.Sum(nil)[:16])

	c.mu.Lock()
	c.entries[key] = carryDigest{statKey: statKey, digest: sum, seq: nowSeq}
	c.mu.Unlock()
	return sum, true
}

func (c *filesystemCarryCache) isCleanLocked(root, rel string, entrySeq uint64) bool {
	if ov := c.overflow[root]; ov > entrySeq {
		return false
	}
	if dr := c.dirtyRel[root]; dr != nil && dr[rel] > entrySeq {
		return false
	}
	dd := c.dirtyDir[root]
	if dd[""] > entrySeq {
		return false
	}
	for dir := path.Dir(rel); dir != "." && dir != "/" && dir != ""; dir = path.Dir(dir) {
		if dd[dir] > entrySeq {
			return false
		}
	}
	return true
}

// NotifyFilesystemChanged invalidates Carry entries affected by a watcher
// event. Pass overflow=true when the OS notification queue overflowed or burst
// bounds were exceeded.
func NotifyFilesystemChanged(root, absPath string, isDir bool, overflow bool) {
	if root == "" {
		return
	}
	carryStore.mu.Lock()
	defer carryStore.mu.Unlock()
	carryStore.seq++
	seq := carryStore.seq
	if overflow {
		carryStore.overflow[root] = seq
		carryStore.dirtyRel[root] = nil
		carryStore.dirtyDir[root] = nil
		return
	}
	rel := "."
	if absPath != "" {
		if r, err := filepath.Rel(root, absPath); err == nil {
			rel = filepath.ToSlash(r)
		}
	}
	if rel == "." {
		rel = ""
	}
	if isDir {
		if carryStore.dirtyDir[root] == nil {
			carryStore.dirtyDir[root] = map[string]uint64{}
		}
		carryStore.dirtyDir[root][rel] = seq
	} else {
		if carryStore.dirtyRel[root] == nil {
			carryStore.dirtyRel[root] = map[string]uint64{}
		}
		carryStore.dirtyRel[root][rel] = seq
	}
	total := len(carryStore.dirtyRel[root]) + len(carryStore.dirtyDir[root])
	if total > maxCarryDirtyEntries {
		carryStore.overflow[root] = seq
		carryStore.dirtyRel[root] = nil
		carryStore.dirtyDir[root] = nil
	}
}

// pruneCarryRoots drops cached digests for paths no longer seen under root.
func pruneCarryRoot(root string, seenRels map[string]bool) {
	carryStore.mu.Lock()
	defer carryStore.mu.Unlock()
	prefix := root + "\x00"
	for key := range carryStore.entries {
		if strings.HasPrefix(key, prefix) {
			rel := strings.TrimPrefix(key, prefix)
			if !seenRels[rel] {
				delete(carryStore.entries, key)
			}
		}
	}
}
