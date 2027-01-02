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

package admin

import (
	"context"
	"errors"
	"testing"

	"gorm.io/gorm"
	"ragflow/internal/entity"
	"ragflow/internal/storage"
)

func seedDeletionUser(t *testing.T, db *gorm.DB) *entity.User {
	t.Helper()
	user := &entity.User{ID: "user-1", Email: "user@example.com", Nickname: "User", IsActive: "0"}
	if err := db.Create(user).Error; err != nil {
		t.Fatal(err)
	}
	for _, model := range []any{
		&entity.Tenant{ID: "tenant-1", ParserIDs: "general"},
		&entity.UserTenant{ID: "membership", UserID: user.ID, TenantID: "tenant-1", Role: "owner"},
		&entity.Knowledgebase{ID: "dataset", TenantID: "tenant-1", Name: "Test", CreatedBy: user.ID, ParserID: "general", EmbdID: "embd", Permission: "me"},
	} {
		if err := db.Create(model).Error; err != nil {
			t.Fatal(err)
		}
	}
	return user
}

type usageDeletionEngine struct{ deletionEngine }

func (*usageDeletionEngine) GetIndexStatsBytes(_ context.Context, indices []string) ([]map[string]interface{}, error) {
	if indices[0] != "ragflow_tenant-1" {
		return nil, nil
	}
	return []map[string]interface{}{{"index": indices[0], "docs.count": "12", "store.size": "456"}}, nil
}

func TestUserDeletionScanAndConfirm(t *testing.T) {
	db := setupUserDeletionDB(t)
	user := seedDeletionUser(t, db)
	store := storage.NewMemoryStorage()
	for _, item := range []struct{ bucket, key, value string }{{"dataset", "doc.pdf", "1234"}, {"dataset", "image.png", "123"}, {"user-1-downloads", "download", "12"}, {"other", "keep", "12345"}} {
		if err := store.Put(t.Context(), item.bucket, item.key, []byte(item.value)); err != nil {
			t.Fatal(err)
		}
	}
	svc := userDeletionService{engine: &usageDeletionEngine{}, storage: store}
	report, err := svc.scan(t.Context(), db, user, map[string]int64{"knowledgebase": 100, "user": 80, "tenant": 0, "user_tenant": 0})
	if err != nil {
		t.Fatal(err)
	}
	if report.SQL.Count != 4 || report.SQL.Bytes != 180 || report.S3.Count != 3 || report.S3.Bytes != 9 || report.ES.Count != 12 || report.ES.Bytes != 456 {
		t.Fatalf("unexpected scan: %+v", report)
	}
	var count int64
	if err := db.Model(&entity.User{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("scan modified SQL: %d, %v", count, err)
	}
	if !store.ObjExist(t.Context(), "dataset", "doc.pdf") {
		t.Fatal("scan deleted storage")
	}
	result, err := svc.confirm(t.Context(), db, user.ID, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.UserCount != 1 || result.TenantCount != 1 || result.UserTenantCount != 1 {
		t.Fatalf("unexpected deletion: %+v", result)
	}
	if store.BucketExists(t.Context(), "dataset") || store.BucketExists(t.Context(), "user-1-downloads") || !store.ObjExist(t.Context(), "other", "keep") {
		t.Fatal("incorrect storage scope")
	}
}

func TestConfirmedUserDeletionRetriesAfterExternalFailure(t *testing.T) {
	db := setupUserDeletionDB(t)
	user := seedDeletionUser(t, db)
	store := &deletionStorage{bucketErr: errors.New("storage failure")}
	svc := userDeletionService{engine: &deletionEngine{}, storage: store}
	if _, err := svc.confirm(t.Context(), db, user.ID, false, nil, nil); err == nil {
		t.Fatal("expected failure")
	}
	store.bucketErr = nil
	if _, err := svc.confirm(t.Context(), db, user.ID, false, nil, nil); err != nil {
		t.Fatal(err)
	}
}

type emptySharedDeletionStorage struct{ storage.Storage }

func (emptySharedDeletionStorage) UsesSharedBucket() bool { return true }
func (emptySharedDeletionStorage) BucketExistsWithError(context.Context, string) (bool, error) {
	return true, nil
}
func (emptySharedDeletionStorage) WalkObjects(context.Context, string, func(string, int64)) error {
	return nil
}

func TestUserDeletionScanOmitsEmptySharedBucketPrefixes(t *testing.T) {
	data := &userDeletionData{userID: "user-with-no-downloads"}
	var totals UserResourceTotals
	if err := data.scanStorage(t.Context(), emptySharedDeletionStorage{}, &totals); err != nil {
		t.Fatal(err)
	}
	if totals.ResourceCount != 0 || totals.Count != 0 {
		t.Fatalf("empty prefix was counted as a user bucket: %+v", totals)
	}
}
