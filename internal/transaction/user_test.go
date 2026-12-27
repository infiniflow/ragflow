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

//go:build !ee

package transaction

import (
	"context"
	"errors"
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestCreateUserAfterCreateRollback(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	models := []any{&entity.User{}, &entity.Tenant{}, &entity.UserTenant{}, &entity.File{}}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}

	callbackErr := errors.New("after create failed")
	_, err = CreateUser(context.Background(), db,
		&entity.User{ID: "user", Email: "user@example.com", Nickname: "user"},
		&entity.Tenant{ID: "user"},
		&entity.UserTenant{ID: "membership", UserID: "user", TenantID: "user", Role: "owner"},
		&entity.File{ID: "root", ParentID: "root", UserID: "user", TenantID: "user", CreatedBy: "user", Name: "/", Type: "folder"},
		dao.NewTenantDAO(), func(tx *gorm.DB) error {
			var count int64
			if err := tx.Model(&entity.User{}).Count(&count).Error; err != nil || count != 1 {
				t.Fatalf("user inside transaction = %d, %v", count, err)
			}
			return callbackErr
		})
	if !errors.Is(err, callbackErr) {
		t.Fatalf("CreateUser error = %v", err)
	}
	for _, model := range models {
		var count int64
		if err := db.Model(model).Count(&count).Error; err != nil || count != 0 {
			t.Errorf("%T after rollback = %d, %v", model, count, err)
		}
	}
}

func TestCreateUserNormalizesEmail(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	models := []any{&entity.User{}, &entity.Tenant{}, &entity.UserTenant{}, &entity.File{}}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	user := &entity.User{ID: "user", Email: "  Alice@Example.COM ", Nickname: "alice"}
	if _, err := CreateUser(context.Background(), db,
		user,
		&entity.Tenant{ID: "user"},
		&entity.UserTenant{ID: "membership", UserID: "user", TenantID: "user", Role: "owner"},
		&entity.File{ID: "root", ParentID: "root", UserID: "user", TenantID: "user", CreatedBy: "user", Name: "/", Type: "folder"},
		dao.NewTenantDAO(), nil); err != nil {
		t.Fatal(err)
	}
	if user.Email != "alice@example.com" {
		t.Fatalf("created email = %q, want normalized value", user.Email)
	}
}
