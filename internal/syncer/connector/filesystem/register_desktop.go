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

import (
	"context"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/storage"
	syncerconnector "ragflow/internal/syncer/connector"
)

func init() {
	// Register the zero-copy byte resolver once when the desktop filesystem
	// package is linked. sync.Map Store is idempotent for this source key.
	storage.Register(SourceFilesystem, filesystemReader{})
}

// Register adds the local folder connector to a connector registry. The local
// folder source only exists in the desktop build: it requires the parse worker
// to run on the host that owns the directory path.
func Register(registry *syncerconnector.Registry) {
	registry.RegisterConfigFactory(SourceFilesystem, func(config map[string]any) (syncerconnector.Connector, error) {
		return NewFilesystemConnector(config)
	})
	registry.Register(SourceFilesystem, func(ctx context.Context, taskContext dao.SyncTaskContext) (syncerconnector.Connector, error) {
		config, err := common.DecryptConnectorCredentials(taskContext.Connector.Config)
		if err != nil {
			return nil, err
		}
		// Volume identity lives in connector.root_identity column, not in the
		// Config JSON map. Inject it explicitly (with a DB fallback if the task
		// query did not populate the column on the struct) so checkVolume always
		// has the recorded identity for scan and prune.
		rootIdentity := taskContext.Connector.RootIdentity
		if rootIdentity == "" && dao.DB != nil && taskContext.Connector.ID != "" {
			var stored string
			if err := dao.DB.WithContext(ctx).Model(&entity.Connector{}).
				Where("id = ?", taskContext.Connector.ID).
				Pluck("root_identity", &stored).Error; err == nil {
				rootIdentity = stored
			}
		}
		config["root_identity"] = rootIdentity
		return NewFilesystemConnector(config)
	})
}
