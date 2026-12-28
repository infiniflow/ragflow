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

//go:build desktop && !windows

package filesystem

import (
	"io"
	"os"
	"syscall"
)

// readIgnoreFileBounded opens an ignore file without following symlinks
// (O_NOFOLLOW) and without blocking on FIFOs (O_NONBLOCK), then rejects any
// non-regular file (character devices like /dev/zero, FIFOs, sockets) via the
// open fd's fstat. Reads at most maxBytes+1 bytes and drops an incomplete final
// line on cutoff so a partial rule is never compiled. Race-free on symlink swaps.
func readIgnoreFileBounded(path string, maxBytes int64) ([]byte, bool) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, false
	}
	f := os.NewFile(uintptr(fd), path)
	if f == nil {
		_ = syscall.Close(fd)
		return nil, false
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, false
	}
	return completeIgnoreLinesWithinLimit(data, maxBytes), true
}
