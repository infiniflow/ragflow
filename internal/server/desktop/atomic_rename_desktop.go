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
	"errors"
	"os"
	"runtime"
	"syscall"
	"time"
)

// renameAtomicReplace renames tmp -> dst, retrying transient Windows locks
// (ERROR_ACCESS_DENIED=5, ERROR_SHARING_VIOLATION=32, ERROR_LOCK_VIOLATION=33
// caused by antivirus/indexer transient scans) up to 6 times with linear
// 10..60ms backoff.
func renameAtomicReplace(tmp, dst string) error {
	const attempts = 6
	var err error
	for i := 0; i < attempts; i++ {
		err = os.Rename(tmp, dst)
		if err == nil || !shouldRetryAtomicRenameForOS(runtime.GOOS, err) {
			return err
		}
		time.Sleep(time.Duration(i+1) * 10 * time.Millisecond)
	}
	return err
}

// shouldRetryAtomicRenameForOS is pure for unit testing on non-Windows hosts.
func shouldRetryAtomicRenameForOS(goos string, err error) bool {
	if goos != "windows" || err == nil {
		return false
	}
	return errors.Is(err, syscall.Errno(5)) ||
		errors.Is(err, syscall.Errno(32)) ||
		errors.Is(err, syscall.Errno(33))
}
