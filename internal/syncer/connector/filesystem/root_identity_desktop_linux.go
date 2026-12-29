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

//go:build desktop && linux

package filesystem

import (
	"fmt"
	"syscall"
)

// rootIdentity reads the filesystem id of the volume holding path. Both halves
// of the kernel fsid take part: a reformatted volume may reuse one of them, and
// the pair is what statfs promises to keep stable for the life of the mount.
func rootIdentity(path string) string {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return ""
	}
	return fmt.Sprintf("v1:%d:%d", stat.Fsid.X__val[0], stat.Fsid.X__val[1])
}
