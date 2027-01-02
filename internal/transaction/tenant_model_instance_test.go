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
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

func setupTenantModelInstanceTransactionTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&entity.TenantModelInstance{}); err != nil {
		t.Fatalf("failed to migrate tenant_model_instance: %v", err)
	}
	return db
}

func TestCreateTenantModelInstanceUsesCallerTransaction(t *testing.T) {
	db := setupTenantModelInstanceTransactionTestDB(t)
	instances := dao.NewTenantModelInstanceDAO()
	instance := &entity.TenantModelInstance{
		ID: "transactional-instance", InstanceName: "transactional", ProviderID: "provider-1",
		APIKey: "key", Status: "active", Extra: "{}",
	}

	tx := db.Begin()
	if tx.Error != nil {
		t.Fatalf("begin transaction: %v", tx.Error)
	}
	if err := CreateTenantModelInstance(t.Context(), tx, instances, instance); err != nil {
		t.Fatalf("create instance inside caller transaction: %v", err)
	}
	if err := tx.Rollback().Error; err != nil {
		t.Fatalf("rollback caller transaction: %v", err)
	}
	var count int64
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", instance.ID).Count(&count).Error; err != nil {
		t.Fatalf("count created instances: %v", err)
	}
	if count != 0 {
		t.Fatalf("instance count after rollback = %d, want 0", count)
	}

	tx = db.Begin()
	if tx.Error != nil {
		t.Fatalf("begin transaction: %v", tx.Error)
	}
	if err := CreateTenantModelInstance(t.Context(), tx, instances, instance); err != nil {
		t.Fatalf("create instance inside caller transaction: %v", err)
	}
	if err := tx.Commit().Error; err != nil {
		t.Fatalf("commit caller transaction: %v", err)
	}
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", instance.ID).Count(&count).Error; err != nil {
		t.Fatalf("count committed instances: %v", err)
	}
	if count != 1 {
		t.Fatalf("instance count after commit = %d, want 1", count)
	}
}

func TestCreateTenantModelInstanceRejectsDuplicate(t *testing.T) {
	db := setupTenantModelInstanceTransactionTestDB(t)
	instances := dao.NewTenantModelInstanceDAO()
	first := &entity.TenantModelInstance{
		ID: "instance-1", InstanceName: "duplicate", ProviderID: "provider-1",
		APIKey: "key", Status: "active", Extra: "{}",
	}
	if err := CreateTenantModelInstance(t.Context(), db, instances, first); err != nil {
		t.Fatalf("create first instance: %v", err)
	}
	second := &entity.TenantModelInstance{
		ID: "instance-2", InstanceName: "duplicate", ProviderID: "provider-1",
		APIKey: "key", Status: "active", Extra: "{}",
	}
	err := CreateTenantModelInstance(t.Context(), db, instances, second)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected duplicate error, got %v", err)
	}
	var count int64
	if err := db.Model(&entity.TenantModelInstance{}).Where("provider_id = ? AND instance_name = ?", "provider-1", "duplicate").Count(&count).Error; err != nil {
		t.Fatalf("count instances: %v", err)
	}
	if count != 1 {
		t.Fatalf("instance count = %d, want 1", count)
	}
}
