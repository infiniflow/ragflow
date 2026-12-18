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
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

func setupSearchServiceTestDB(t *testing.T) {
	t.Helper()
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.Search{}); err != nil {
		t.Fatalf("failed to migrate search: %v", err)
	}
	pushServiceDB(t, db)
}

func createSearchServiceTestSearch(t *testing.T, id, tenantID, name string) {
	t.Helper()

	status := string(entity.StatusValid)
	if err := dao.DB.Create(&entity.Search{
		ID:           id,
		UserID:       tenantID,
		TenantID:     tenantID,
		Name:         name,
		CreatedBy:    tenantID,
		SearchConfig: entity.JSONMap{},
		Status:       &status,
	}).Error; err != nil {
		t.Fatalf("failed to create search: %v", err)
	}
}

func TestSearchServiceCreateRejectsEmptyName(t *testing.T) {
	setupSearchServiceTestDB(t)

	ctx := serviceTestContext(t, "tenant-1", "tenant-1")
	_, err := NewSearchService().CreateSearch(ctx, "   ", nil)
	if err == nil {
		t.Fatal("expected empty name validation error")
	}
	if !strings.Contains(err.Error(), "empty") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSearchServiceUpdateRejectsOverlongName(t *testing.T) {
	setupSearchServiceTestDB(t)
	ctx := serviceTestContext(t, "tenant-1", "tenant-1")
	created, err := NewSearchService().CreateSearch(ctx, "Search", nil)
	if err != nil {
		t.Fatalf("CreateSearch failed: %v", err)
	}

	_, err = NewSearchService().UpdateSearch(ctx, created.SearchID, &UpdateSearchRequest{
		Name:         strings.Repeat("a", common.NameLimit128+1),
		SearchConfig: map[string]interface{}{},
	})
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("UpdateSearch overlong name error = %v, want length error", err)
	}
}

func TestSearchServiceUpdateRejectsUnauthorizedSearchID(t *testing.T) {
	setupSearchServiceTestDB(t)

	ctx := serviceTestContext(t, "user-2", "user-2")
	req := &UpdateSearchRequest{
		Name:         "New Name",
		SearchConfig: map[string]interface{}{},
	}
	_, err := NewSearchService().UpdateSearch(ctx, "invalid_search_id", req)
	if err == nil {
		t.Fatal("expected authorization error")
	}
	if !errors.Is(err, permission.ErrResourceNotFound) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSearchServiceCreateAndUpdateRoundTrip(t *testing.T) {
	setupSearchServiceTestDB(t)
	ctx := serviceTestContext(t, "tenant-1", "tenant-1", "user-2")
	created, err := NewSearchService().CreateSearch(ctx, "My Search", nil)
	if err != nil {
		t.Fatalf("CreateSearch failed: %v", err)
	}
	if created.SearchID == "" {
		t.Fatal("expected non-empty search_id")
	}

	// A different user must not be able to update it.
	req := &UpdateSearchRequest{
		Name:         "Hijacked Name",
		SearchConfig: map[string]interface{}{},
	}
	_, err = NewSearchService().UpdateSearch(serviceTestContext(t, "user-2", "tenant-1", "tenant-1"), created.SearchID, req)
	if !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("expected permission denied, got %v", err)
	}

	// The owner can update name + merge config.
	req = &UpdateSearchRequest{
		Name:         "Updated Name",
		SearchConfig: map[string]interface{}{"summary": true, "keywords_similarity_weight": 0.7},
	}
	updated, err := NewSearchService().UpdateSearch(ctx, created.SearchID, req)
	if err != nil {
		t.Fatalf("owner UpdateSearch failed: %v", err)
	}
	if updated.Name != "Updated Name" {
		t.Fatalf("expected updated name, got %q", updated.Name)
	}
	if updated.SearchConfig["summary"] != true {
		t.Fatalf("expected merged search_config, got %#v", updated.SearchConfig)
	}
	keywordsWeight, keywordsOK := updated.SearchConfig["keywords_similarity_weight"].(float64)
	vectorWeight, vectorOK := updated.SearchConfig["vector_similarity_weight"].(float64)
	if !keywordsOK || !vectorOK || math.Abs(keywordsWeight-0.7) > similarityWeightTolerance || math.Abs(vectorWeight-0.3) > similarityWeightTolerance {
		t.Fatalf("similarity weights were not normalized: %#v", updated.SearchConfig)
	}

	persisted, err := dao.NewSearchDAO().GetByID(ctx, dao.DB, created.SearchID)
	if err != nil {
		t.Fatalf("get updated search: %v", err)
	}
	if persisted.Name != "Updated Name" {
		t.Fatalf("expected persisted name, got %q", persisted.Name)
	}
}

func TestSearchCrossLanguagesRoundTrip(t *testing.T) {
	setupSearchServiceTestDB(t)
	ctx := serviceTestContext(t, "tenant-1", "tenant-1")
	createSearchServiceTestSearch(t, "s1", "tenant-1", "Multilingual search")
	svc := NewSearchService()
	selected := []string{"French", "German"}
	_, err := svc.UpdateSearch(ctx, "s1", &UpdateSearchRequest{
		Name:         "Multilingual search",
		SearchConfig: map[string]interface{}{"cross_languages": selected},
	})
	if err != nil {
		t.Fatal(err)
	}
	detail, err := svc.GetDetail(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	config := searchConfigMapFromValue(detail["search_config"])
	if got := BuildAskStreamOptions("s1", config).CrossLanguages; !slices.Equal(got, selected) {
		t.Fatalf("summary retrieval languages = %v, want %v", got, selected)
	}
	for _, tc := range []struct {
		name      string
		requested []string
		want      []string
	}{
		{"inherit saved languages", nil, selected},
		{"override for this query", []string{"Italian"}, []string{"Italian"}},
		{"disable for this query", []string{}, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveSearchCrossLanguages(tc.requested, config); !slices.Equal(got, tc.want) {
				t.Errorf("retrieval languages = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBuildSearchConfigResponseOmitsVectorSimilarityWeight(t *testing.T) {
	searchConfig := map[string]interface{}{
		"similarity_threshold":     0.2,
		"vector_similarity_weight": 0.3,
	}

	response := BuildSearchConfigResponse(searchConfig)
	if got, ok := response["keywords_similarity_weight"].(float64); !ok || math.Abs(got-0.7) > similarityWeightTolerance {
		t.Fatalf("keywords_similarity_weight = %#v, want 0.7", response["keywords_similarity_weight"])
	}
	if _, exists := response["vector_similarity_weight"]; exists {
		t.Fatal("response must not include vector_similarity_weight")
	}
	if _, exists := searchConfig["keywords_similarity_weight"]; exists {
		t.Fatal("BuildSearchConfigResponse must not mutate the stored search config")
	}
}

func TestSearchServiceListSearchesReturnsOwnerDisplayFields(t *testing.T) {
	setupSearchServiceTestDB(t)

	if err := dao.DB.Create(&entity.User{
		ID:       "user-1",
		Nickname: "search owner",
		Status:   sptr("1"),
	}).Error; err != nil {
		t.Fatalf("failed to create user: %v", err)
	}
	createSearchServiceTestSearch(t, "search-1", "user-1", "Search One")

	ctx := serviceTestContext(t, "user-1", "user-1")
	result, err := NewSearchService().ListSearches(ctx, "", 0, 0, []dao.OrderTerm{{Column: "create_time", Desc: true}}, nil, 0)
	if err != nil {
		t.Fatalf("ListSearches failed: %v", err)
	}
	if result.Total != 1 || len(result.SearchApps) != 1 {
		t.Fatalf("expected one search app, got total=%d len=%d", result.Total, len(result.SearchApps))
	}
	if got, want := result.SearchApps[0]["nickname"], "search owner"; got != want {
		t.Fatalf("nickname = %v, want %v", got, want)
	}
}

func TestSearchServiceListSearchesNicknameFallsBackToUserID(t *testing.T) {
	setupSearchServiceTestDB(t)

	createSearchServiceTestSearch(t, "search-1", "user-1", "Search One")

	ctx := serviceTestContext(t, "user-1", "user-1")
	result, err := NewSearchService().ListSearches(ctx, "", 0, 0, []dao.OrderTerm{{Column: "create_time", Desc: true}}, nil, 0)
	if err != nil {
		t.Fatalf("ListSearches failed: %v", err)
	}
	if result.Total != 1 || len(result.SearchApps) != 1 {
		t.Fatalf("expected one search app, got total=%d len=%d", result.Total, len(result.SearchApps))
	}
	if got, want := result.SearchApps[0]["nickname"], "user-1"; got != want {
		t.Fatalf("nickname = %v, want %v", got, want)
	}
}

func TestSearchServiceListSearchesUsesPermissionScope(t *testing.T) {
	setupSearchServiceTestDB(t)
	valid := string(entity.StatusValid)
	for _, row := range []entity.Search{
		{ID: "team-search", TenantID: "team-tenant", CreatedBy: "team-owner", Name: "Team Search", SearchConfig: entity.JSONMap{}, Status: &valid},
		{ID: "member-search", TenantID: "team-tenant", CreatedBy: "member-1", Name: "Member Search", SearchConfig: entity.JSONMap{}, Status: &valid},
		{ID: "unshared-search", TenantID: "other-tenant", CreatedBy: "other-owner", Name: "Unshared Search", SearchConfig: entity.JSONMap{}, Status: &valid},
	} {
		search := row
		if err := dao.DB.Create(&search).Error; err != nil {
			t.Fatalf("create search %s: %v", search.ID, err)
		}
	}
	for _, membership := range []entity.UserTenant{
		{ID: "member-team", UserID: "member-1", TenantID: "team-tenant", Role: string(permission.RoleNormal), Status: &valid},
		{ID: "owner-team", UserID: "team-owner", TenantID: "team-tenant", Role: string(permission.RoleOwner), Status: &valid},
	} {
		row := membership
		if err := dao.DB.Create(&row).Error; err != nil {
			t.Fatalf("create membership %s: %v", row.ID, err)
		}
	}

	ctx := serviceTestContext(t, "member-1", "team-tenant", "team-owner")
	result, err := NewSearchService().ListSearches(ctx, "", 0, 0, nil, nil, 0)
	if err != nil {
		t.Fatalf("ListSearches failed: %v", err)
	}
	if result.Total != 1 || len(result.SearchApps) != 1 {
		t.Fatalf("ListSearches returned total=%d rows=%d, want only the member-owned app", result.Total, len(result.SearchApps))
	}
	ids := map[string]bool{}
	for _, app := range result.SearchApps {
		ids[app["id"].(string)] = true
	}
	if ids["team-search"] || !ids["member-search"] || ids["unshared-search"] {
		t.Fatalf("ListSearches returned unauthorized scope: %v", ids)
	}
}

func TestSearchServiceSeparatesSearchReadFromRunPermission(t *testing.T) {
	setupSearchServiceTestDB(t)
	valid := string(entity.StatusValid)
	search := entity.Search{
		ID:           "team-search",
		TenantID:     "team-tenant",
		CreatedBy:    "team-owner",
		Name:         "Team Search",
		SearchConfig: entity.JSONMap{},
		Status:       &valid,
	}
	if err := dao.DB.Create(&search).Error; err != nil {
		t.Fatalf("create search: %v", err)
	}
	membership := entity.UserTenant{
		ID:       "member-team",
		UserID:   "member-1",
		TenantID: "team-tenant",
		Role:     string(permission.RoleNormal),
		Status:   &valid,
	}
	if err := dao.DB.Create(&membership).Error; err != nil {
		t.Fatalf("create membership: %v", err)
	}

	service := NewSearchService()
	ctx := serviceTestContext(t, "member-1", "team-tenant", "team-owner")
	if _, err := service.GetSearchDetail(ctx, search.ID); !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("tenant member should not be able to read another user's Search App metadata, got %v", err)
	}
	if _, err := service.GetDetail(ctx, search.ID); !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("tenant member should not be able to run another user's Search App, got %v", err)
	}
}

// TestSearchServiceListSearchesPaginatesOwnerFilter verifies that owner_ids
// filtering and pagination happen in SQL while total counts all matching rows.
func TestSearchServiceListSearchesPaginatesOwnerFilter(t *testing.T) {
	setupSearchServiceTestDB(t)
	ctx := serviceTestContext(t, "tenant-1", "tenant-1")

	for i := 1; i <= 5; i++ {
		createTime := int64(i * 100)
		status := string(entity.StatusValid)
		if err := dao.DB.Create(&entity.Search{
			ID:           fmt.Sprintf("search-%d", i),
			UserID:       "tenant-1",
			TenantID:     "tenant-1",
			Name:         fmt.Sprintf("Search %d", i),
			CreatedBy:    "tenant-1",
			SearchConfig: entity.JSONMap{},
			Status:       &status,
			BaseModel:    entity.BaseModel{CreateTime: &createTime},
		}).Error; err != nil {
			t.Fatalf("failed to create search %d: %v", i, err)
		}
	}

	tests := []struct {
		name     string
		page     int
		pageSize int
		wantIDs  []string
	}{
		{name: "middle page", page: 2, pageSize: 2, wantIDs: []string{"search-3", "search-2"}},
		{name: "unpaginated returns every row", page: 0, pageSize: 0, wantIDs: []string{"search-5", "search-4", "search-3", "search-2", "search-1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := NewSearchService().ListSearches(ctx, "", tt.page, tt.pageSize, []dao.OrderTerm{{Column: "create_time", Desc: true}}, []string{"tenant-1"}, 0)
			if err != nil {
				t.Fatalf("ListSearches failed: %v", err)
			}
			if result.Total != 5 {
				t.Fatalf("total = %d, want 5", result.Total)
			}
			if len(result.SearchApps) != len(tt.wantIDs) {
				t.Fatalf("got %d search apps, want %d", len(result.SearchApps), len(tt.wantIDs))
			}
			for i, app := range result.SearchApps {
				if got := app["id"]; got != tt.wantIDs[i] {
					t.Fatalf("search app %d id = %v, want %s", i, got, tt.wantIDs[i])
				}
			}
		})
	}
}
