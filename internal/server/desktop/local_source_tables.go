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
	"context"
	fsconnector "ragflow/internal/syncer/connector/filesystem"

	"ragflow/internal/dao"
	"ragflow/internal/dao/localsource"
	"ragflow/internal/server/bootstrap"
)

// EnsureLocalSourceTables creates the desktop local-source journal/skip/meta
// tables in SQLite and runs unfinished-replacement recovery once per DB handle.
// It also registers the engine's own data directory as a scan exclusion so a
// folder source rooted above data-dir never indexes our own databases/blobs.
// Server builds use the no-op stub in stub.go.
func EnsureLocalSourceTables(ctx context.Context) error {
	fsconnector.SetFilesystemInternalDataDir(bootstrap.GetDesktopEndpoints().DataDir)
	return localsource.EnsureSchema(ctx, dao.DB)
}
