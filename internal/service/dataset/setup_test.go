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

package dataset

import (
	"context"
	"net/url"
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/testutil"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// setupServiceTestDB initializes an in-memory SQLite database for tests.
func setupServiceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	return setupServiceTestDBWithDSN(t, "file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared")
}

func setupServiceTestDBWithDSN(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger:         testutil.NewDBLogger(),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to access sqlite db: %v", err)
	}
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})
	models := []interface{}{
		&entity.Document{},
		&entity.Knowledgebase{},
		&entity.DatasetModelRef{},
		&entity.Task{},
		&entity.IngestionTask{},
		&entity.IngestionTaskLog{},
		&entity.File2Document{},
		&entity.File{},
		&entity.User{},
		&entity.Tenant{},
		&entity.UserTenant{},
		&entity.API4Conversation{},
		&entity.Connector{},
		&entity.Connector2Kb{},
		&entity.SyncLogs{},
		&entity.TenantModelProvider{},
		&entity.TenantModelInstance{},
		&entity.TenantModel{},
		&entity.UserCanvas{},
		// A dataset delete drops its recorded metadata field types in the same
		// transaction, so the table has to exist here.
		&entity.DatasetMetadataField{},
	}
	models = append(models, datasetTestExtraModels()...)
	if err = db.AutoMigrate(models...); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}
	installDatasetTestChunkHistory(t)
	return db
}

// pushServiceDB swaps dao.DB for the test and restores after.
func pushServiceDB(t *testing.T, testDB *gorm.DB) {
	t.Helper()
	oldDB := dao.DB
	dao.DB = testDB
	t.Cleanup(func() { dao.DB = oldDB })
}

func ensureDatasetTestMembership(t *testing.T, userID, tenantID, role string) {
	t.Helper()
	user := entity.User{
		ID: userID, Nickname: userID, Email: userID + "@test.local",
		IsAuthenticated: "1", IsActive: "1", IsAnonymous: "0",
	}
	if err := dao.DB.Where("id = ?", userID).FirstOrCreate(&user).Error; err != nil {
		t.Fatalf("ensure test user: %v", err)
	}
	role = datasetTestMembershipRole(t, tenantID, role)
	var count int64
	if err := dao.DB.Model(&entity.UserTenant{}).
		Where("user_id = ? AND tenant_id = ? AND status = ?", userID, tenantID, string(entity.StatusValid)).
		Count(&count).Error; err != nil {
		t.Fatalf("count test tenant memberships: %v", err)
	}
	if count == 0 {
		if err := dao.DB.Create(&entity.UserTenant{
			ID:        userID + "-" + tenantID,
			UserID:    userID,
			TenantID:  tenantID,
			Role:      role,
			InvitedBy: tenantID,
			Status:    sptr(string(entity.StatusValid)),
		}).Error; err != nil {
			t.Fatalf("insert test tenant membership: %v", err)
		}
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(dao.DB, tenantID, userID); err != nil {
		t.Fatalf("prepare test tenant permission fixture: %v", err)
	}
}

func withDatasetTestContext(ctx context.Context, userID, tenantID string) context.Context {
	return permission.WithIdentity(ctx, userID, tenantID)
}

func sptr(s string) *string { return &s }
