//go:build desktop && !windows

//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package connector

import (
	"fmt"
	"os"
	"syscall"
)

// filesystemIdentity returns the source identity a document keeps across
// renames. On unix the inode is stable for the life of the file, so renaming a
// folder changes only the locator.
func filesystemIdentity(info os.FileInfo, rel string) string {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Ino != 0 {
		return fmt.Sprintf("v1:%d:%d", stat.Dev, stat.Ino)
	}
	// A filesystem that does not report an inode (some network and FUSE mounts
	// report 0 for every file) degrades to path identity: renames then look like
	// a delete plus an add. The fallback is mandatory, not cosmetic — an inode
	// of 0 shared by every file would give every document one id, and each scan
	// would overwrite the previous document instead of adding the next one.
	return "path:" + rel
}

// filesystemRevision is the cheap change token: nanosecond mtime plus size.
func filesystemRevision(info os.FileInfo) string {
	return fmt.Sprintf("%d:%d", info.ModTime().UnixNano(), info.Size())
}
