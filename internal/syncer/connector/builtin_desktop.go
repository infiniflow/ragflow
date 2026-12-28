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

package connector

import "ragflow/internal/storage"

// registerDesktopBuiltIns adds the sources only the desktop build can serve.
//
// The local folder source requires the parse worker to run on the host that
// owns the path, which is true of the desktop build by construction and false
// of a deployed cluster. Keeping it here means the deployed binary does not
// link the implementation at all.
func registerDesktopBuiltIns(registry *Registry) {
	registerBuiltIn(registry, SourceFilesystem, NewFilesystemConnector)
	storage.Register(SourceFilesystem, filesystemReader{})
}
