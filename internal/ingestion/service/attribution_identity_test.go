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
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/entity"
	"ragflow/internal/testutil"
)

func TestAttributionUserIDForTask(t *testing.T) {
	if got := attributionUserIDForTask(context.Background(), nil, &entity.IngestionTask{UserID: "u1"}); got != "" {
		t.Fatalf("nil DB attribution = %q, want empty", got)
	}
	if got := attributionUserIDForTask(context.Background(), nil, nil); got != "" {
		t.Fatalf("nil task attribution = %q, want empty", got)
	}

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	joined := entity.TenantMembershipStatusJoined
	owned := &entity.UserTenant{
		ID: "ut-1", UserID: "owner-user", TenantID: "tenant-1",
		Role: "owner", Status: &joined,
	}
	if err := db.Create(owned).Error; err != nil {
		t.Fatalf("create membership: %v", err)
	}
	kb := &entity.Knowledgebase{ID: "kb-1", TenantID: "tenant-1", UserID: "owner-user", Name: "ds"}
	if err := db.Create(kb).Error; err != nil {
		t.Fatalf("create kb: %v", err)
	}

	ctx := context.Background()
	if got := attributionUserIDForTask(ctx, db, &entity.IngestionTask{UserID: "creator", DatasetID: "kb-1"}); got != "creator" {
		t.Fatalf("task.UserID attribution = %q, want creator", got)
	}
	if got := attributionUserIDForTask(ctx, db, &entity.IngestionTask{DatasetID: "kb-1"}); got != "owner-user" {
		t.Fatalf("owner fallback attribution = %q, want owner-user", got)
	}
	if got := attributionUserIDForTask(ctx, db, &entity.IngestionTask{DatasetID: "missing-kb"}); got != "" {
		t.Fatalf("unresolvable attribution = %q, want empty", got)
	}
}
