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

package document

import (
	"ragflow/internal/utility"
)

// rejectSyncVideoForLocalFolder refuses video containers on desktop local
// folder sources at admission. Videos pass FilenameType's visual bucket but no
// parser implements video analysis, so admitting them only creates documents
// whose parse tasks later fail.
func rejectSyncVideoForLocalFolder(source, filename string) bool {
	return source == "filesystem" && utility.IsVideoFilename(filename)
}
