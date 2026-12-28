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
	"fmt"
	"os"
)

// filesystemIdentity falls back to the relative path on Windows: os.FileInfo
// carries no file index there, and opening every file again just to read one
// would make the scan an order of magnitude more expensive. The consequence is
// documented in the source settings: a rename is seen as a delete plus an add
// and re-parses that file.
func filesystemIdentity(_ os.FileInfo, rel string) string {
	return "path:" + rel
}

// filesystemRevision is the cheap change token: nanosecond mtime plus size.
func filesystemRevision(info os.FileInfo) string {
	return fmt.Sprintf("%d:%d", info.ModTime().UnixNano(), info.Size())
}
