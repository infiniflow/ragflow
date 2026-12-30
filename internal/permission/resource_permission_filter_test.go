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

package permission

import (
	"context"
	"reflect"
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/testutil"
)

type permissionFilterTestRow struct {
	ID    string `gorm:"primaryKey"`
	Level int32
}

func TestCountResourcePermissionFiltersUsesStableOrderAndKeepsZeroCounts(t *testing.T) {
	query := ScopeQuery{Kind: ResourceKindDocument, Operation: OperationRead, PermissionFilter: ResourcePermissionOwner}
	var resolved []int32
	nextCount := int64(0)
	filters, err := CountResourcePermissionFiltersWithCounter(
		context.Background(),
		query,
		func(_ context.Context, filterQuery ScopeQuery) (QueryScope, error) {
			resolved = append(resolved, filterQuery.PermissionFilter)
			return QueryScope{}, nil
		},
		func(QueryScope) (int64, error) {
			nextCount++
			return nextCount - 1, nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := resolved, []int32{ResourcePermissionRead, ResourcePermissionWrite, ResourcePermissionManage, ResourcePermissionOwner}; !reflect.DeepEqual(got, want) {
		t.Fatalf("resolved permission filters = %v, want %v", got, want)
	}
	want := []ResourcePermissionFilterCount{
		{ID: "read", Count: 0},
		{ID: "write", Count: 1},
		{ID: "manage", Count: 2},
		{ID: "owner", Count: 3},
	}
	if !reflect.DeepEqual(filters, want) {
		t.Fatalf("permission filters = %#v, want %#v", filters, want)
	}
	if query.PermissionFilter != ResourcePermissionOwner {
		t.Fatalf("input query was mutated: permission filter = %d", query.PermissionFilter)
	}
}

func TestCountResourcePermissionFiltersCountsBaseQuery(t *testing.T) {
	db := testutil.OpenTestSQLite(t)
	if err := db.AutoMigrate(&permissionFilterTestRow{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&[]permissionFilterTestRow{
		{ID: "read-1", Level: ResourcePermissionRead},
		{ID: "read-2", Level: ResourcePermissionRead},
		{ID: "write-1", Level: ResourcePermissionWrite},
		{ID: "manage-1", Level: ResourcePermissionManage},
	}).Error; err != nil {
		t.Fatal(err)
	}
	filters, err := CountResourcePermissionFilters(
		t.Context(),
		ScopeQuery{Kind: ResourceKindDocument, Operation: OperationRead},
		func(_ context.Context, query ScopeQuery) (QueryScope, error) {
			return QueryScope{apply: func(db *gorm.DB) *gorm.DB {
				return db.Where("level = ?", query.PermissionFilter)
			}}, nil
		},
		db.Model(&permissionFilterTestRow{}),
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []ResourcePermissionFilterCount{
		{ID: "read", Count: 2},
		{ID: "write", Count: 1},
		{ID: "manage", Count: 1},
		{ID: "owner", Count: 0},
	}
	if !reflect.DeepEqual(filters, want) {
		t.Fatalf("permission filters = %#v, want %#v", filters, want)
	}
}
