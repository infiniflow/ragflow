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
	"encoding/json"
	"math"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

func testDatasetListService(t *testing.T) *DatasetService {
	t.Helper()

	return &DatasetService{
		kbDAO:       dao.NewKnowledgebaseDAO(),
		documentDAO: dao.NewDocumentDAO(),
		tenantDAO:   dao.NewTenantDAO(),
	}
}

func TestDatasetServiceListDatasetsFiltersByIDs(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Alpha")
	insertDatasetUpdateKB(t, "kb-2", "tenant-1", "Beta")

	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	data, total, code, err := testDatasetListService(t).ListDatasets(ctx,
		"", "", 1, 30, []dao.OrderTerm{{Column: "create_time", Desc: true}},
		"", nil, "", "", []string{"kb-1"}, 0,
	)
	if err != nil {
		t.Fatalf("ListDatasets failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected success code, got %d", code)
	}
	if total != 1 || len(data) != 1 {
		t.Fatalf("expected exactly one dataset, got total=%d len=%d", total, len(data))
	}
	if data[0]["id"] != "kb-1" {
		t.Fatalf("expected kb-1, got %#v", data[0]["id"])
	}
	if got, ok := data[0]["keywords_similarity_weight"].(float64); !ok || math.Abs(got-0.7) > 1e-9 {
		t.Fatalf("keywords_similarity_weight = %#v, want 0.7", data[0]["keywords_similarity_weight"])
	}
	if _, exists := data[0]["vector_similarity_weight"]; exists {
		t.Fatal("response must not include vector_similarity_weight")
	}
}

func TestDatasetServiceListDatasetsIDsAccessibleViaTeamTenant(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-team", "owner-1", "Shared")
	tenant := entity.Tenant{ID: "owner-1", Name: sptr("owner"), Status: sptr("1")}
	if err := dao.DB.Where("id = ?", tenant.ID).FirstOrCreate(&tenant).Error; err != nil {
		t.Fatalf("insert owner tenant: %v", err)
	}
	insertDatasetUpdateTeamMember(t, "user-1", "owner-1")
	grantDatasetTestResource(t, "owner-1", "kb", "kb-team", "user-1", "read")
	if err := dao.DB.Model(&entity.Knowledgebase{}).
		Where("id = ?", "kb-team").
		Update("permission", string(entity.TenantPermissionTeam)).Error; err != nil {
		t.Fatalf("update kb permission: %v", err)
	}

	ctx := withDatasetTestContext(t.Context(), "user-1", "owner-1")
	data, total, code, err := testDatasetListService(t).ListDatasets(ctx,
		"", "", 1, 30, []dao.OrderTerm{{Column: "create_time", Desc: true}},
		"", nil, "", "", []string{"kb-team"}, 0,
	)
	if err != nil {
		t.Fatalf("ListDatasets failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected success code, got %d", code)
	}
	if total != 1 || len(data) != 1 || data[0]["id"] != "kb-team" {
		t.Fatalf("expected the shared dataset, got total=%d data=%#v", total, data)
	}
}

func TestDatasetServiceListDatasetsAndFiltersUseAuthorizedScope(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-team", "owner-1", "Team")
	insertDatasetUpdateKB(t, "kb-private", "owner-1", "Private")
	insertDatasetUpdateTeamMember(t, "user-1", "owner-1")
	if err := dao.DB.Model(&entity.Knowledgebase{}).
		Where("id = ?", "kb-team").
		Update("permission", string(entity.TenantPermissionTeam)).Error; err != nil {
		t.Fatalf("share team dataset: %v", err)
	}
	grantDatasetTestResource(t, "owner-1", "kb", "kb-team", "user-1", "read")

	ctx := withDatasetTestContext(t.Context(), "user-1", "owner-1")
	data, total, code, err := testDatasetListService(t).ListDatasets(ctx,
		"", "", 1, 30, []dao.OrderTerm{{Column: "create_time", Desc: true}},
		"", []string{"owner-1"}, "", "", nil, 0,
	)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ListDatasets = (%#v, %d, %v), want success", data, code, err)
	}
	if total != 1 || len(data) != 1 || data[0]["id"] != "kb-team" {
		t.Fatalf("ListDatasets returned %#v (total=%d), want only the shared dataset", data, total)
	}

	filters, code, err := testDatasetListService(t).ListDatasetFilters(ctx)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ListDatasetFilters = (%#v, %v, %v), want success", filters, code, err)
	}
	if filters["total"] != int64(1) {
		t.Fatalf("ListDatasetFilters total = %#v, want one visible dataset", filters["total"])
	}
	owners, ok := filters["filter"].(map[string]interface{})["owner"].([]*entity.DatasetOwnerFilter)
	if !ok || len(owners) != 1 {
		t.Fatalf("ListDatasetFilters owners = %#v, want one visible owner group", filters["filter"])
	}
}

// The owner filter is keyed by user_id. One user can own datasets across
// workspaces, and a workspace can have several different resource owners.
func TestDatasetOwnerLabelsMatchListAndFilter(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	for _, team := range []entity.Tenant{
		{ID: "ops", Name: sptr("\u3000Operations\t")},
		{ID: "eng", Name: sptr("Engineering")},
		{ID: "legacy", Name: sptr("Unjoined workspace")},
	} {
		if err := db.Create(&team).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []struct{ id, team, owner string }{
		{"kb-1", "ops", "ops"},
		{"kb-2", "ops", "bob"},
		{"kb-3", "eng", "bob"},
		{"kb-4", "eng", "legacy"},
	} {
		insertDatasetUpdateKB(t, row.id, row.team, row.id)
		insertDatasetUpdateTeamMember(t, "viewer", row.team)
		if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", row.id).Updates(map[string]any{
			"user_id": row.owner, "created_by": row.owner, "permission": string(entity.TenantPermissionTeam),
		}).Error; err != nil {
			t.Fatal(err)
		}
		grantDatasetTestResource(t, row.team, "kb", row.id, "viewer", "read")
	}
	if err := db.Model(&entity.User{}).Where("id = ?", "ops").Update("nickname", " \t\u3000\n").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.User{ID: "bob", Nickname: "\u00a0Bob\t", Email: "bob@example.test"}).Error; err != nil {
		t.Fatal(err)
	}

	ctx := withDatasetTestContext(t.Context(), "viewer", "ops")
	svc := testDatasetListService(t)
	filters, code, err := svc.ListDatasetFilters(ctx)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ListDatasetFilters: code=%v err=%v", code, err)
	}
	want := map[string]string{"ops": "Operations", "bob": "Bob", "legacy": "legacy"}
	owners := filters["filter"].(map[string]any)["owner"].([]*entity.DatasetOwnerFilter)
	if filters["total"] != int64(4) || len(owners) != len(want) {
		t.Fatalf("got %v datasets in %d owner groups, want 4 in %d groups", filters["total"], len(owners), len(want))
	}
	for _, owner := range owners {
		label, ok := want[owner.ID]
		if !ok || owner.Label != label {
			t.Errorf("filter owner %q: got %q, want %q", owner.ID, owner.Label, label)
		}
		delete(want, owner.ID)
		items, total, code, err := svc.ListDatasets(ctx, "", "", 1, 10, nil, "", []string{owner.ID}, "", "", nil, 0)
		if err != nil || code != common.CodeSuccess || total != owner.Count || int64(len(items)) != total {
			t.Fatalf("owner %q: got %d items, total=%d count=%d code=%v err=%v", owner.ID, len(items), total, owner.Count, code, err)
		}
		for _, item := range items {
			if item["user_id"] != owner.ID || item["nickname"] != label {
				t.Errorf("dataset %s: got owner %q / %q, want %q / %q", item["id"], item["user_id"], item["nickname"], owner.ID, label)
			}
		}
	}
}

func TestDatasetServiceListDatasetsForAccessUserUsesCallerOwnerIntersection(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-caller-only", "user-1", "Caller only")
	insertDatasetUpdateKB(t, "kb-shared", "owner-1", "Shared")
	insertDatasetUpdateKB(t, "kb-owner-only", "owner-1", "Owner only")
	insertDatasetUpdateTeamMember(t, "user-1", "owner-1")
	if err := dao.DB.Model(&entity.Knowledgebase{}).
		Where("id = ?", "kb-shared").
		Update("permission", string(entity.TenantPermissionTeam)).Error; err != nil {
		t.Fatalf("share dataset with tenant: %v", err)
	}
	grantDatasetTestResource(t, "owner-1", "kb", "kb-shared", "user-1", "read")

	service := testDatasetListService(t)
	data, total, code, err := service.ListDatasets(withDatasetTestContext(t.Context(), "user-1", "owner-1"), "", "", 1, 30,
		[]dao.OrderTerm{{Column: "create_time", Desc: true}}, "", nil, "owner-1", "", nil, 0)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ListDatasets(access user) = (%#v, %d, %v), want success", data, code, err)
	}
	if total != 1 || len(data) != 1 || data[0]["id"] != "kb-shared" {
		t.Fatalf("intersected dataset list = %#v (total=%d), want only kb-shared", data, total)
	}

	data, total, code, err = service.ListDatasets(withDatasetTestContext(t.Context(), "user-1", "owner-1"), "", "", 1, 30,
		[]dao.OrderTerm{{Column: "create_time", Desc: true}}, "", nil, "owner-1", "",
		[]string{"kb-caller-only", "kb-shared", "kb-owner-only"}, 0)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ListDatasets(access user, ids) = (%#v, %d, %v), want success", data, code, err)
	}
	if total != 1 || len(data) != 1 || data[0]["id"] != "kb-shared" {
		t.Fatalf("intersected dataset lookup = %#v (total=%d), want only kb-shared", data, total)
	}
}

func TestDatasetServiceListDatasetsPaginatesInsidePermissionScope(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-own", "owner-1", "Own")
	insertDatasetUpdateKB(t, "kb-team", "owner-1", "Shared")
	insertDatasetUpdateKB(t, "kb-private", "owner-1", "Private")
	insertDatasetUpdateKB(t, "kb-outside", "other-owner", "Outside")
	insertDatasetUpdateTeamMember(t, "user-1", "owner-1")
	if err := dao.DB.Model(&entity.Knowledgebase{}).
		Where("id = ?", "kb-own").
		Update("permission", string(entity.TenantPermissionTeam)).Error; err != nil {
		t.Fatalf("share first dataset with tenant: %v", err)
	}
	if err := dao.DB.Model(&entity.Knowledgebase{}).
		Where("id = ?", "kb-team").
		Update("permission", string(entity.TenantPermissionTeam)).Error; err != nil {
		t.Fatalf("share team dataset: %v", err)
	}
	grantDatasetTestResource(t, "owner-1", "kb", "kb-own", "user-1", "read")
	grantDatasetTestResource(t, "owner-1", "kb", "kb-team", "user-1", "read")

	service := testDatasetListService(t)
	terms := []dao.OrderTerm{{Column: "name"}}
	pageOne, total, code, err := service.ListDatasets(withDatasetTestContext(t.Context(), "user-1", "owner-1"), "", "", 1, 1, terms, "", nil, "", "", nil, 0)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ListDatasets(page 1) = (%#v, %d, %v), want success", pageOne, code, err)
	}
	if total != 2 || len(pageOne) != 1 || pageOne[0]["id"] != "kb-own" {
		t.Fatalf("page 1 = %#v (total=%d), want kb-own and two accessible datasets", pageOne, total)
	}

	pageTwo, secondTotal, code, err := service.ListDatasets(withDatasetTestContext(t.Context(), "user-1", "owner-1"), "", "", 2, 1, terms, "", nil, "", "", nil, 0)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ListDatasets(page 2) = (%#v, %d, %v), want success", pageTwo, code, err)
	}
	if secondTotal != 2 || len(pageTwo) != 1 || pageTwo[0]["id"] != "kb-team" {
		t.Fatalf("page 2 = %#v (total=%d), want kb-team and two accessible datasets", pageTwo, secondTotal)
	}
}

func TestDatasetServiceListDatasetFiltersReturnsEmptyOwnerList(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	ensureDatasetTestMembership(t, "user-without-datasets", "user-without-datasets", "owner")

	filters, code, err := testDatasetListService(t).ListDatasetFilters(withDatasetTestContext(t.Context(), "user-without-datasets", "user-without-datasets"))
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ListDatasetFilters = (%#v, %v, %v), want success", filters, code, err)
	}

	owners, ok := filters["filter"].(map[string]interface{})["owner"].([]*entity.DatasetOwnerFilter)
	if !ok || owners == nil || len(owners) != 0 {
		t.Fatalf("ListDatasetFilters owners = %#v, want a non-nil empty slice", filters["filter"])
	}

	encoded, err := json.Marshal(filters)
	if err != nil {
		t.Fatalf("marshal filters: %v", err)
	}
	var response map[string]interface{}
	if err := json.Unmarshal(encoded, &response); err != nil {
		t.Fatalf("unmarshal filters: %v", err)
	}
	ownerJSON := response["filter"].(map[string]interface{})["owner"]
	if ownerJSON == nil {
		t.Fatal(`serialized owner is null; want []`)
	}
	if ownerList, ok := ownerJSON.([]interface{}); !ok || len(ownerList) != 0 {
		t.Fatalf("serialized owner = %#v, want []", ownerJSON)
	}
}

func TestDatasetServiceListDatasetsRejectsIDAndIDsTogether(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Alpha")

	ctx := withDatasetTestContext(t.Context(), "user-1", "tenant-1")
	_, _, code, err := testDatasetListService(t).ListDatasets(ctx,
		"kb-1", "", 1, 30, []dao.OrderTerm{{Column: "create_time", Desc: true}},
		"", nil, "", "", []string{"kb-1"}, 0,
	)
	if err == nil {
		t.Fatal("expected id/ids conflict error")
	}
	if code != common.CodeDataError {
		t.Fatalf("expected data error code, got %d", code)
	}
	expected := "should not provide both 'id':kb-1 and 'ids':['kb-1']"
	if err.Error() != expected {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDatasetServiceListDatasetsFiltersInaccessibleIDs(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-valid", "user-1", "Valid")
	insertDatasetUpdateKB(t, "kb-private", "owner-1", "Private")

	ctx := withDatasetTestContext(t.Context(), "user-1", "user-1")
	data, total, code, err := testDatasetListService(t).ListDatasets(ctx,
		"", "", 1, 30, []dao.OrderTerm{{Column: "create_time", Desc: true}},
		"", nil, "", "", []string{"kb-valid", "kb-private", "kb-missing"}, 0,
	)
	if err != nil {
		t.Fatalf("ListDatasets failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected success code, got %d", code)
	}
	if total != 1 || len(data) != 1 || data[0]["id"] != "kb-valid" {
		t.Fatalf("expected only the valid dataset, got total=%d data=%#v", total, data)
	}
}

func TestDatasetServiceListDatasetsReturnsEmptyForAllInaccessibleIDs(t *testing.T) {
	db := setupDatasetUpdateTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, "kb-private", "owner-1", "Private")

	ctx := withDatasetTestContext(t.Context(), "user-1", "user-1")
	data, total, code, err := testDatasetListService(t).ListDatasets(ctx,
		"", "", 1, 30, []dao.OrderTerm{{Column: "create_time", Desc: true}},
		"", nil, "", "", []string{"kb-private", "kb-missing"}, 0,
	)
	if err != nil {
		t.Fatalf("ListDatasets failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected success code, got %d", code)
	}
	if data == nil || len(data) != 0 || total != 0 {
		t.Fatalf("expected a non-nil empty result, got total=%d data=%#v", total, data)
	}
}
