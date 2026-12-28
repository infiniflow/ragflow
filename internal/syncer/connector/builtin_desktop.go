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

import (
	"context"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/storage"
)

// registerDesktopBuiltIns adds the sources only the desktop build can serve.
//
// The local folder source requires the parse worker to run on the host that
// owns the path, which is true of the desktop build by construction and false
// of a deployed cluster. Keeping it here means the deployed binary does not
// link the implementation at all.
func registerDesktopBuiltIns(registry *Registry) {
	registry.RegisterConfigFactory(SourceFilesystem, func(config map[string]any) (Connector, error) {
		c, err := NewFilesystemConnector(config)
		if err != nil {
			return nil, err
		}
		return c, nil
	})
	registry.Register(SourceFilesystem, func(ctx context.Context, taskContext dao.SyncTaskContext) (Connector, error) {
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
		config["connector_id"] = taskContext.Connector.ID
		c, err := NewFilesystemConnector(config)
		if err != nil {
			return nil, err
		}
		return c, nil
	})
	storage.Register(SourceFilesystem, filesystemReader{})
}
