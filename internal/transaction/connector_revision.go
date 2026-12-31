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

package transaction

import (
	"context"
	"fmt"
	"time"

	"ragflow/internal/dao"
	"ragflow/internal/entity"

	"gorm.io/gorm"
)

// LockConnectorRevision locks a connector on the caller's transaction and reads its revision.
func LockConnectorRevision(ctx context.Context, tx *gorm.DB, id string) (*entity.Connector, error) {
	connectors := dao.NewConnectorDAO()
	if tx.Dialector.Name() == "sqlite" {
		// Acquire the WAL writer before reading the revision.
		if err := connectors.LockSQLiteWriter(ctx, tx, id); err != nil {
			return nil, err
		}
		return connectors.GetByID(ctx, tx, id)
	}
	return connectors.GetByIDForUpdate(ctx, tx, id)
}

// WithConnectorRevisionLock holds only metadata work, never remote inventory or export.
// A negative revision is reserved for a config writer that reads the latest revision.
func WithConnectorRevisionLock(ctx context.Context, db *gorm.DB, id string, revision int64, apply func(*gorm.DB, *entity.Connector) error) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		connector, err := LockConnectorRevision(ctx, tx, id)
		if err != nil {
			return err
		}
		if revision >= 0 && connector.ConfigRevision != revision {
			return fmt.Errorf("connector configuration changed: expected revision %d, got %d", revision, connector.ConfigRevision)
		}
		return apply(tx, connector)
	})
}

// UpdateConnectorByID locks the current revision when writing config.
func UpdateConnectorByID(ctx context.Context, db *gorm.DB, id string, updates map[string]interface{}) error {
	if _, changesConfig := updates["config"]; !changesConfig {
		return dao.NewConnectorDAO().UpdateByID(ctx, db, id, updates)
	}
	return WithConnectorRevisionLock(ctx, db, id, -1, func(tx *gorm.DB, connector *entity.Connector) error {
		values := make(map[string]interface{}, len(updates)+1)
		for key, value := range updates {
			values[key] = value
		}
		if nextConfig, ok := dao.PrepareConnectorConfigUpdate(connector, values["config"]); ok {
			values["config"] = nextConfig
		}
		values["config_revision"] = connector.ConfigRevision + 1
		return dao.NewConnectorDAO().UpdateByID(tx.Statement.Context, tx, id, values)
	})
}
