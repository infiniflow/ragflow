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

//go:build desktop && windows

package filesystem

import (
	"errors"
	"syscall"
)

// isTransientSourceFileLockErr classifies Windows sharing/lock violations
// (ERROR_SHARING_VIOLATION=32, ERROR_LOCK_VIOLATION=33) as transient. Blanket
// ACCESS_DENIED is deliberately NOT treated as a lock so genuinely unreadable
// ACL files do not masquerade as temporarily locked.
func isTransientSourceFileLockErr(err error) bool {
	return errors.Is(err, syscall.Errno(32)) || errors.Is(err, syscall.Errno(33))
}
