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

	"ragflow/internal/entity"

	"gorm.io/gorm"
)

func TestSharePointPruneRevision(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.Connector{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.Connector{ID: "sp", Name: "sharepoint", Source: "sharepoint", TenantID: "owner", ConfigRevision: 2, InputType: "poll", Config: entity.ConnectorConfig{}}).Error; err != nil {
		t.Fatal(err)
	}
	var steps string
	prepare := func() error { steps += "prepare "; return nil }
	remove := func(*gorm.DB) error { steps += "remove "; return nil }
	if err := RunDocumentRemoval(t.Context(), prepare, remove); err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(t.Context(), pruneRevisionKey{}, pruneRevision{"sp", 2})
	if err := RunDocumentRemoval(ctx, prepare, remove); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&entity.Connector{}).Where("id = ?", "sp").Update("config_revision", 3).Error; err != nil {
		t.Fatal(err)
	}
	if err := RunDocumentRemoval(ctx, prepare, remove); err == nil {
		t.Fatal("stale prune allowed")
	}
	if steps != "prepare remove prepare remove " {
		t.Fatalf("unexpected removal steps: %q", steps)
	}
}
