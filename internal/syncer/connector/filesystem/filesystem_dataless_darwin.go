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

//go:build desktop && darwin

package filesystem

import (
	"os"

	"golang.org/x/sys/unix"
)

// filesystemIsDataless detects macOS cloud (iCloud Drive) placeholder files.
// Reading one triggers an on-demand download of potentially gigabytes from the
// cloud; the scanner skips hashing/reading them and never treats them as gone.
func filesystemIsDataless(info os.FileInfo) bool {
	st, ok := info.Sys().(*unix.Stat_t)
	return ok && st.Flags&unix.SF_DATALESS != 0
}
