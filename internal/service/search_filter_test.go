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
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

func TestSearchServiceListSearchFiltersCountsOwners(t *testing.T) {
	setupSearchServiceTestDB(t)

	status := string(entity.StatusValid)
	if err := dao.DB.Create(&entity.User{ID: "user-1", Nickname: "Alice", Status: &status}).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	for _, search := range []*entity.Search{
		{ID: "search-1", UserID: "user-1", TenantID: "tenant-1", Name: "One", CreatedBy: "user-1", SearchConfig: entity.JSONMap{}, Status: &status},
		{ID: "search-2", UserID: "user-1", TenantID: "tenant-1", Name: "Two", CreatedBy: "user-1", SearchConfig: entity.JSONMap{}, Status: &status},
	} {
		if err := dao.DB.Create(search).Error; err != nil {
			t.Fatalf("create search %s: %v", search.ID, err)
		}
	}

	ctx := serviceTestContext(t, "user-1", "tenant-1")
	filters, err := NewSearchService().ListSearchFilters(ctx)
	if err != nil {
		t.Fatalf("ListSearchFilters: %v", err)
	}
	if filters.Total != 2 || len(filters.Filter.Owner) != 1 {
		t.Fatalf("filters = %+v, want total=2 and one owner", filters)
	}
	owner := filters.Filter.Owner[0]
	if owner.ID != "user-1" || owner.Label != "Alice" || owner.Count != 2 {
		t.Fatalf("owner filter = %+v, want user-1/Alice/2", owner)
	}

	list, err := NewSearchService().ListSearches(ctx, "", 0, 0, nil, []string{"user-1"}, 0)
	if err != nil {
		t.Fatalf("ListSearches: %v", err)
	}
	if list.Total != 2 || len(list.SearchApps) != 2 {
		t.Fatalf("owner filter returned total=%d rows=%d, want 2", list.Total, len(list.SearchApps))
	}
}
