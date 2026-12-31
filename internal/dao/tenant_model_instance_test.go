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
	"slices"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/testutil"
)

func setupTenantModelInstanceDAOTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger(), TranslateError: true})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	if err = db.AutoMigrate(&entity.TenantModelInstance{}); err != nil {
		t.Fatalf("failed to migrate tenant_model_instance: %v", err)
	}
	return db
}

func seedTenantModelInstance(t *testing.T, db *gorm.DB, instance *entity.TenantModelInstance) {
	t.Helper()
	if err := db.Create(instance).Error; err != nil {
		t.Fatalf("failed to seed tenant model instance: %v", err)
	}
}

// The random-token primary keys make the storage order unrelated to creation
// time, so the DAO must sort by create_time explicitly (mirroring Python's
// list_provider_instances).
func TestTenantModelInstanceDAOGetAllInstancesByProviderIDOrdersByCreateTimeDesc(t *testing.T) {
	db := setupTenantModelInstanceDAOTestDB(t)

	mkTime := func(v int64) *int64 { return &v }
	// Inserted so that primary-key order differs from creation order.
	seedTenantModelInstance(t, db, &entity.TenantModelInstance{ID: "c-instance-middle", InstanceName: "middle", ProviderID: "provider-1", APIKey: "k", BaseModel: entity.BaseModel{CreateTime: mkTime(2000)}})
	seedTenantModelInstance(t, db, &entity.TenantModelInstance{ID: "a-instance-oldest", InstanceName: "oldest", ProviderID: "provider-1", APIKey: "k", BaseModel: entity.BaseModel{CreateTime: mkTime(1000)}})
	seedTenantModelInstance(t, db, &entity.TenantModelInstance{ID: "b-instance-newest", InstanceName: "newest", ProviderID: "provider-1", APIKey: "k", BaseModel: entity.BaseModel{CreateTime: mkTime(3000)}})
	seedTenantModelInstance(t, db, &entity.TenantModelInstance{ID: "d-other-provider", InstanceName: "other", ProviderID: "provider-2", APIKey: "k", BaseModel: entity.BaseModel{CreateTime: mkTime(4000)}})

	instances, err := NewTenantModelInstanceDAO().GetAllInstancesByProviderID(t.Context(), db, "provider-1")
	if err != nil {
		t.Fatalf("failed to list instances: %v", err)
	}

	var names []string
	for _, instance := range instances {
		names = append(names, instance.InstanceName)
	}
	// Pin the provider filter explicitly: the provider-2 row must be absent.
	if slices.Contains(names, "other") {
		t.Fatalf("expected only provider-1 instances, got %v", names)
	}
	want := []string{"newest", "middle", "oldest"}
	if len(names) != len(want) {
		t.Fatalf("expected %d instances, got %v", len(want), names)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("expected instance order %v, got %v", want, names)
		}
	}
}

func TestTenantModelInstanceDAOCreateUsesCallerTransaction(t *testing.T) {
	db := setupTenantModelInstanceDAOTestDB(t)
	dao := NewTenantModelInstanceDAO()
	instance := &entity.TenantModelInstance{
		ID: "transactional-instance", InstanceName: "transactional", ProviderID: "provider-1",
		APIKey: "key", Status: "active", Extra: "{}",
	}

	tx := db.Begin()
	if tx.Error != nil {
		t.Fatalf("begin transaction: %v", tx.Error)
	}
	if err := dao.Create(t.Context(), tx, instance); err != nil {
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
}

const testTenantModelInstanceConnectorKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

func TestTenantModelInstanceDAOReadsWithoutSecretAfterKeyLoss(t *testing.T) {
	db := setupTenantModelInstanceDAOTestDB(t)
	d := NewTenantModelInstanceDAO()

	t.Setenv(common.EnvRAGFlowConnectorKey, testTenantModelInstanceConnectorKey)
	seedTenantModelInstance(t, db, &entity.TenantModelInstance{
		ID: "instance-1", InstanceName: "default", ProviderID: "provider-1",
		APIKey: common.EncryptedString("sk-secret"), Status: "active", Extra: "{}",
	})

	// With the key gone, stored ciphertext cannot be read back. Metadata
	// reads must still work; full reads keep failing closed.
	t.Setenv(common.EnvRAGFlowConnectorKey, "")

	list, err := d.ListInstancesByProviderID(t.Context(), db, "provider-1")
	if err != nil {
		t.Fatalf("list instances without secret: %v", err)
	}
	if len(list) != 1 || list[0].ID != "instance-1" {
		t.Fatalf("list instances without secret: got %v, want [instance-1]", list)
	}
	if _, err := d.GetByIDWithoutSecret(t.Context(), db, "instance-1"); err != nil {
		t.Fatalf("get by id without secret: %v", err)
	}
	if _, err := d.GetByProviderIDAndInstanceNameWithoutSecret(t.Context(), db, "provider-1", "default"); err != nil {
		t.Fatalf("get by name without secret: %v", err)
	}
	ids, err := d.ListInstanceIDsByProviderID(t.Context(), db, "provider-1")
	if err != nil {
		t.Fatalf("list instance ids: %v", err)
	}
	if !slices.Equal(ids, []string{"instance-1"}) {
		t.Fatalf("list instance ids: got %v, want [instance-1]", ids)
	}
	if _, err := d.GetAllInstancesByProviderID(t.Context(), db, "provider-1"); err == nil {
		t.Fatal("full read without key: expected decrypt error, got nil")
	}
}
