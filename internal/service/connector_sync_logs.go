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

package service

import (
	"context"

	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

// ListConnectorSyncLogsByTaskIDs lists sync logs for the given sync-task ids,
// scoped to one dataset.
func ListConnectorSyncLogsByTaskIDs(ctx context.Context, connectorDAO *dao.ConnectorDAO, taskIDs []string, datasetID string, offset, limit int) ([]*entity.ConnectorSyncLog, int64, error) {
	if len(taskIDs) == 0 {
		return []*entity.ConnectorSyncLog{}, 0, nil
	}
	return listConnectorSyncLogs(ctx, connectorDAO, dao.SyncLogTaskIDs(taskIDs), datasetID, offset, limit)
}

func listConnectorSyncLogs(ctx context.Context, connectorDAO *dao.ConnectorDAO, applyScope func(*gorm.DB) *gorm.DB, datasetID string, offset, limit int) ([]*entity.ConnectorSyncLog, int64, error) {
	total, err := connectorDAO.CountLogs(ctx, dao.DB, applyScope, datasetID)
	if err != nil {
		return nil, 0, err
	}
	logs, err := connectorDAO.ListLogs(ctx, dao.DB, applyScope, datasetID, offset, limit)
	if err != nil {
		return nil, 0, err
	}
	return logs, total, nil
}
