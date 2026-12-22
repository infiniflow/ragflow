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

//go:build integration

package dao

import (
	"errors"
	"testing"

	"ragflow/internal/entity"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Point RAGFLOW_TEST_MYSQL_DSN at an empty disposable database. SQLite omits FOR UPDATE.
func TestDecisionDefaultCheckLocksInvitedMemberships(t *testing.T) {
	db := openMigrationTestDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	for _, table := range []any{&entity.TenantModel{}, &entity.UserTenant{}} {
		if err := db.Migrator().CreateTable(table); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := db.Migrator().DropTable(table); err != nil {
				t.Error(err)
			}
		})
	}
	model := entity.TenantModel{ID: "model", ProviderID: "provider", InstanceID: "instance", ModelType: int(entity.ModelTypeDecision)}
	if err := db.Create(&model).Error; err != nil {
		t.Fatal(err)
	}
	invited := entity.TenantMembershipStatusInvited
	ids := []string{"a", "b"}
	for _, id := range ids {
		if err := db.Create(&entity.UserTenant{ID: id, UserID: id, TenantID: "tenant", Status: &invited, DecisionID: &model.ID}).Error; err != nil {
			t.Fatal(err)
		}
	}

	drop := db.Begin()
	if drop.Error != nil {
		t.Fatal(drop.Error)
	}
	defer drop.Rollback()
	joined, err := NewUserTenantDAO().HasJoinedDecisionDefaultForInstances(t.Context(), drop, "tenant", []string{"instance"})
	if err != nil || joined {
		t.Fatalf("invited memberships should allow deletion: joined=%v err=%v", joined, err)
	}
	// Try AcceptInvite's locking read from another connection before cleanup.
	// NOWAIT makes this deterministic without sleeps or goroutine scheduling.
	for _, id := range ids {
		err := db.Transaction(func(accept *gorm.DB) error {
			return accept.Clauses(clause.Locking{Strength: "UPDATE", Options: "NOWAIT"}).
				Where("user_id = ? AND tenant_id = ?", id, "tenant").Take(&entity.UserTenant{}).Error
		})
		var lockErr *mysql.MySQLError
		if !errors.As(err, &lockErr) || lockErr.Number != 3572 { // ER_LOCK_NOWAIT
			t.Errorf("membership %s: got %v, want deletion to hold the row lock", id, err)
		}
	}
}
