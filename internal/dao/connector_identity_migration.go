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

package dao

import (
	"context"
	"fmt"

	"gorm.io/gorm"
)

// ConnectorIdentitySchemaNeedsMigration checks the unnumbered connector schema upgrades without writing.
func ConnectorIdentitySchemaNeedsMigration(ctx context.Context, db *gorm.DB) bool {
	m := db.WithContext(ctx).Migrator()
	return (m.HasTable(&connectorConfigRevision{}) && !m.HasColumn(&connectorConfigRevision{}, "ConfigRevision")) ||
		connectorIdentityBindingsNeedMigration(ctx, db)
}

// MigrateConnectorIdentitySchema applies the historical connector schema upgrades.
func MigrateConnectorIdentitySchema(ctx context.Context, db *gorm.DB) error {
	if err := migrateConnectorConfigRevision(ctx, db); err != nil {
		return fmt.Errorf("add connector config revision: %w", err)
	}
	return migrateConnectorIdentityBindings(ctx, db)
}

type connectorConfigRevision struct {
	ConfigRevision int64 `gorm:"column:config_revision;not null;default:0"`
}

func (connectorConfigRevision) TableName() string { return "connector" }
func migrateConnectorConfigRevision(ctx context.Context, db *gorm.DB) error {
	model := &connectorConfigRevision{}
	migrator := db.WithContext(ctx).Migrator()
	if !migrator.HasTable(model) || migrator.HasColumn(model, "ConfigRevision") {
		return nil
	}
	return migrator.AddColumn(model, "ConfigRevision")
}
