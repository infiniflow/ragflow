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

// Windows file attribute bits for cloud/placeholder files (pure constants so
// the predicate is unit-testable on any host OS).
const (
	winFileAttrOffline            uint32 = 0x00001000 // FILE_ATTRIBUTE_OFFLINE
	winFileAttrRecallOnOpen       uint32 = 0x00040000 // FILE_ATTRIBUTE_RECALL_ON_OPEN
	winFileAttrRecallOnDataAccess uint32 = 0x00400000 // FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS
)

// isWindowsCloudPlaceholderAttrs reports whether attributes mark a cloud file
// placeholder (OneDrive / cloud storage provider on-demand file) whose bytes
// are not materialized locally and would trigger a cloud download on read.
func isWindowsCloudPlaceholderAttrs(attrs uint32) bool {
	return attrs&(winFileAttrOffline|winFileAttrRecallOnOpen|winFileAttrRecallOnDataAccess) != 0
}
