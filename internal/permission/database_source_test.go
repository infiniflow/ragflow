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

//go:build !enterprise

package permission

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/testutil"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

type permissionTestIdentity struct {
	UserID   string
	TenantID string
}

func newCommunityDatabaseChecker(db *gorm.DB) *Checker {
	return &Checker{policy: &communityPolicy{source: &databaseSource{db: db}}}
}

func TestDatabaseCheckerAuthorizesDatasetFromPersistedRows(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}

	valid := string(entity.StatusValid)
	dataset := entity.Knowledgebase{
		ID: "dataset-1", UserID: "tenant-owner", TenantID: "tenant-1", CreatedBy: "creator-1",
		Permission: string(entity.TenantPermissionTeam), Status: &valid,
	}
	ownerMembership := entity.UserTenant{
		ID: "owner-membership", UserID: "tenant-owner", TenantID: dataset.TenantID,
		Role: string(RoleOwner), Status: &valid,
	}
	membership := entity.UserTenant{
		ID: "membership-1", UserID: "member-1", TenantID: dataset.TenantID,
		Role: string(RoleNormal), Status: &valid,
	}
	if err := db.Create(&dataset).Error; err != nil {
		t.Fatalf("create dataset: %v", err)
	}
	if err := db.Create(&membership).Error; err != nil {
		t.Fatalf("create membership: %v", err)
	}
	if err := db.Create(&ownerMembership).Error; err != nil {
		t.Fatalf("create owner membership: %v", err)
	}

	checker := newCommunityDatabaseChecker(db)
	subject := permissionTestIdentity{UserID: membership.UserID}
	resources, err := (&databaseSource{db: db}).GetResources(context.Background(), []ResourceRef{{
		Kind: ResourceKindDataset,
		ID:   dataset.ID,
	}})
	if err != nil {
		t.Fatalf("load dataset authorization facts: %v", err)
	}
	if len(resources) != 1 || resources[0].OwnerUserID != dataset.UserID || resources[0].CreatedBy != dataset.CreatedBy {
		t.Fatalf("dataset resource = %+v, want resource owner %q and creator %q", resources, dataset.UserID, dataset.CreatedBy)
	}

	ref := ResourceRef{Kind: ResourceKindDataset, ID: dataset.ID}
	if err := checker.CheckResource(WithIdentity(context.Background(), subject.UserID, subject.TenantID), ref, OperationRead); err != nil {
		t.Errorf("CheckResource(%+v) error = %v, want nil", ref, err)
	}
	adminMembership := entity.UserTenant{
		ID: "admin-membership", UserID: "admin-1", TenantID: dataset.TenantID,
		Role: string(RoleAdmin), Status: &valid,
	}
	operations := []Operation{OperationRead, OperationCreate, OperationUpdate, OperationDelete, OperationDeleteContent, OperationShare, OperationRun, OperationUse}
	for _, operation := range operations {
		if err := checker.CheckResource(WithIdentity(context.Background(), subject.UserID, subject.TenantID), ref, operation); err != nil {
			t.Errorf("shared dataset CheckResource(%s) error = %v, want nil", operation, err)
		}
	}
	if err := db.Create(&adminMembership).Error; err != nil {
		t.Fatalf("create admin membership: %v", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), adminMembership.UserID, ""), ref, OperationRead); err != nil {
		t.Errorf("CheckResource(admin member) error = %v, want nil", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), ownerMembership.UserID, ""), ref, OperationDelete); err != nil {
		t.Errorf("tenant owner CheckResource(delete dataset) error = %v, want nil", err)
	}

	access, err := checker.ResolveAccess(WithIdentity(context.Background(), subject.UserID, subject.TenantID), ref)
	if err != nil {
		t.Fatalf("ResolveAccess(dataset) error = %v", err)
	}
	if access.TenantID != dataset.TenantID || access.Source != AccessSourceTenant {
		t.Fatalf("dataset access = %+v, want tenant access", access)
	}
}

func TestDatabaseCheckerValidatesTenantRoleIDsAndLegacyMembershipRoles(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.UserTenant{}); err != nil {
		t.Fatalf("migrate membership table: %v", err)
	}
	if err := db.Exec("CREATE TABLE role (id INTEGER PRIMARY KEY, tenant_id TEXT NOT NULL)").Error; err != nil {
		t.Fatalf("create tenant role table: %v", err)
	}
	if err := db.Exec("INSERT INTO role (id, tenant_id) VALUES (17, 'tenant-1')").Error; err != nil {
		t.Fatalf("create tenant role: %v", err)
	}
	if !tenantRoleMembershipEnabled(db) {
		t.Skip("Tenant feature roles are not enabled")
	}

	valid := string(entity.StatusValid)
	invited := entity.TenantMembershipStatusInvited
	memberships := []entity.UserTenant{
		{ID: "role-member", UserID: "role-user", TenantID: "tenant-1", Role: "17", Status: &valid},
		{ID: "wrong-tenant-role", UserID: "foreign-role-user", TenantID: "tenant-2", Role: "17", Status: &valid},
		{ID: "unknown-role", UserID: "unknown-role-user", TenantID: "tenant-1", Role: "not-a-role", Status: &valid},
		{ID: "admin", UserID: "admin-user", TenantID: "tenant-1", Role: string(RoleAdmin), Status: &valid},
		{ID: "normal", UserID: "normal-user", TenantID: "tenant-1", Role: string(RoleNormal), Status: &valid},
		{ID: "invite", UserID: "invite-user", TenantID: "tenant-1", Status: &invited},
	}
	if err := db.Create(&memberships).Error; err != nil {
		t.Fatalf("create memberships: %v", err)
	}

	checker := newCommunityDatabaseChecker(db)
	if err := checker.CheckTenant(WithIdentity(t.Context(), "role-user", ""), "tenant-1", TenantMember); err != nil {
		t.Fatalf("valid Tenant role ID should be normalized to an ordinary member: %v", err)
	}
	for _, test := range []struct {
		userID   string
		tenantID string
	}{
		{userID: "foreign-role-user", tenantID: "tenant-2"},
		{userID: "unknown-role-user", tenantID: "tenant-1"},
		{userID: "invite-user", tenantID: "tenant-1"},
	} {
		if err := checker.CheckTenant(WithIdentity(t.Context(), test.userID, ""), test.tenantID, TenantMember); !errors.Is(err, ErrMembershipNotFound) {
			t.Errorf("CheckTenant(%q) error = %v, want %v", test.userID, err, ErrMembershipNotFound)
		}
	}
	if err := checker.CheckTenant(WithIdentity(t.Context(), "admin-user", ""), "tenant-1", TenantNormalMember); !errors.Is(err, ErrMembershipNotFound) {
		t.Errorf("admin CheckTenant(normal member) error = %v, want %v", err, ErrMembershipNotFound)
	}
	if err := checker.CheckTenant(WithIdentity(t.Context(), "normal-user", ""), "tenant-1", TenantNormalMember); err != nil {
		t.Errorf("normal member CheckTenant(normal member) error = %v, want nil", err)
	}

	tenantIDs, err := (&databaseSource{db: db}).activeTenantIDsForUser(t.Context(), "role-user")
	if err != nil {
		t.Fatalf("load member Tenant IDs: %v", err)
	}
	if len(tenantIDs) != 1 || tenantIDs[0] != "tenant-1" {
		t.Fatalf("activeTenantIDsForUser() = %v, want [tenant-1]", tenantIDs)
	}
}

func TestDatabaseCheckerRejectsPrivateDatasetForOtherTenantMember(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}

	valid := string(entity.StatusValid)
	dataset := entity.Knowledgebase{
		ID: "dataset-private", TenantID: "tenant-1", CreatedBy: "creator-1",
		Permission: string(entity.TenantPermissionMe), Status: &valid,
	}
	membership := entity.UserTenant{
		ID: "membership-1", UserID: "member-1", TenantID: "tenant-1",
		Role: string(RoleNormal), Status: &valid,
	}
	ownerMembership := entity.UserTenant{
		ID: "owner-membership", UserID: "tenant-owner", TenantID: "tenant-1",
		Role: string(RoleOwner), Status: &valid,
	}
	if err := db.Create(&dataset).Error; err != nil {
		t.Fatalf("create dataset: %v", err)
	}
	if err := db.Create(&membership).Error; err != nil {
		t.Fatalf("create membership: %v", err)
	}
	if err := db.Create(&ownerMembership).Error; err != nil {
		t.Fatalf("create owner membership: %v", err)
	}

	err = newCommunityDatabaseChecker(db).CheckResource(WithIdentity(context.Background(), membership.UserID, ""), ResourceRef{
		Kind: ResourceKindDataset,
		ID:   dataset.ID,
	}, OperationRead)
	if !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("CheckResource(private dataset) error = %v, want %v", err, ErrPermissionDenied)
	}
}

func TestDisabledDocumentRemainsReadableWithinDataset(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.Document{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}

	valid := string(entity.StatusValid)
	disabled := "0"
	ownerID := "owner-1"
	tenantID := "tenant-1"
	dataset := entity.Knowledgebase{
		ID: "dataset-1", UserID: ownerID, TenantID: tenantID, Name: "dataset",
		EmbdID: "embedding", Permission: string(entity.TenantPermissionMe), Status: &valid,
	}
	document := entity.Document{
		ID: "document-1", KbID: dataset.ID, UserID: ownerID, CreatedBy: ownerID,
		Status: &disabled, ParserConfig: entity.JSONMap{},
	}
	membership := entity.UserTenant{
		ID: "owner-membership", UserID: ownerID, TenantID: tenantID,
		Role: string(RoleOwner), Status: &valid,
	}
	if err := db.Create(&dataset).Error; err != nil {
		t.Fatalf("create dataset: %v", err)
	}
	if err := db.Create(&document).Error; err != nil {
		t.Fatalf("create disabled document: %v", err)
	}
	if err := db.Create(&membership).Error; err != nil {
		t.Fatalf("create owner membership: %v", err)
	}
	if err := prepareEnterpriseDatabaseSourceFixture(db, tenantID); err != nil {
		t.Fatalf("prepare Enterprise permission fixture: %v", err)
	}

	checker := newCommunityDatabaseChecker(db)
	ctx := WithIdentity(context.Background(), ownerID, tenantID)
	ref := ResourceRef{Kind: ResourceKindDocument, ID: document.ID}
	if err := checker.CheckResource(ctx, ref, OperationRead); err != nil {
		t.Fatalf("CheckResource(disabled document) error = %v, want nil", err)
	}

	scope, err := checker.Scope(ctx, ScopeQuery{
		Kind: ResourceKindDocument, Parent: ResourceRef{Kind: ResourceKindDataset, ID: dataset.ID}, Operation: OperationRead,
	})
	if err != nil {
		t.Fatalf("Scope(disabled document) error = %v", err)
	}
	if len(scope.ResourceIDs) != 1 || scope.ResourceIDs[0] != document.ID {
		t.Fatalf("Scope(disabled document) IDs = %v, want [%s]", scope.ResourceIDs, document.ID)
	}

	queryScope, err := checker.QueryScope(ctx, ScopeQuery{
		Kind: ResourceKindDocument, Parent: ResourceRef{Kind: ResourceKindDataset, ID: dataset.ID}, Operation: OperationRead,
	})
	if err != nil {
		t.Fatalf("QueryScope(disabled document) error = %v", err)
	}
	var ids []string
	if err := queryScope.Apply(db.Table("document")).Pluck("document.id", &ids).Error; err != nil {
		t.Fatalf("list documents in query scope: %v", err)
	}
	if len(ids) != 1 || ids[0] != document.ID {
		t.Fatalf("QueryScope(disabled document) IDs = %v, want [%s]", ids, document.ID)
	}

	retrievalIDs, err := ListReadableDocumentIDs(ctx, db, []string{dataset.ID}, nil)
	if err != nil {
		t.Fatalf("ListReadableDocumentIDs(disabled document) error = %v", err)
	}
	if len(retrievalIDs) != 0 {
		t.Fatalf("ListReadableDocumentIDs(disabled document) = %v, want no retrieval candidates", retrievalIDs)
	}
}

func TestDatasetAndDocumentQueryScopesUseResourceOwners(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	seedResourceOwnerScope(t, db)
	if _, err := ListReadableDocumentIDs(WithIdentity(context.Background(), "team-reader", "tenant-1"), db, []string{"private-dataset"}, []string{}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("ListReadableDocumentIDs(private dataset, empty selection) error = %v, want permission denied", err)
	}
	if documentIDs, err := ListReadableDocumentIDs(WithIdentity(context.Background(), "team-reader", "tenant-1"), db, []string{"team-dataset"}, []string{}); err != nil || len(documentIDs) != 0 {
		t.Fatalf("ListReadableDocumentIDs(team dataset, empty selection) = %v, %v, want no documents", documentIDs, err)
	}
	ctx := WithIdentity(context.Background(), "dataset-owner", "tenant-1")
	documentIDs, err := ListReadableDocumentIDs(ctx, db,
		[]string{" team-dataset ", "private-dataset", "team-dataset"},
		[]string{"private-owned-document", "private-other-document", "team-document"})
	if err != nil || strings.Join(documentIDs, ",") != "team-document,private-owned-document" {
		t.Fatalf("ListReadableDocumentIDs across datasets = %v, %v", documentIDs, err)
	}

	checker := newEditionDatabaseChecker(db)
	tenantOwnerCanReadTeamDataset := !teamDatasetRequiresResourceACL()
	var tenantOwnerDatasetIDs []string
	if tenantOwnerCanReadTeamDataset {
		tenantOwnerDatasetIDs = []string{"team-dataset"}
	}
	for _, tc := range []struct {
		userID    string
		wantIDs   []string
		wantCheck map[string]bool
		wantDocs  map[string]bool
	}{
		{userID: "dataset-owner", wantIDs: []string{"private-dataset", "team-dataset"}, wantCheck: map[string]bool{"private-dataset": true, "team-dataset": true}, wantDocs: map[string]bool{"private-owned-document": true, "private-other-document": false, "team-document": true}},
		{userID: "tenant-owner", wantIDs: tenantOwnerDatasetIDs, wantCheck: map[string]bool{"private-dataset": false, "team-dataset": tenantOwnerCanReadTeamDataset}, wantDocs: map[string]bool{"private-owned-document": false, "private-other-document": false, "team-document": tenantOwnerCanReadTeamDataset}},
		{userID: "team-reader", wantIDs: []string{"team-dataset"}, wantCheck: map[string]bool{"private-dataset": false, "team-dataset": true}, wantDocs: map[string]bool{"private-owned-document": false, "private-other-document": false, "team-document": true}},
	} {
		t.Run(tc.userID, func(t *testing.T) {
			ctx := WithIdentity(context.Background(), tc.userID, "tenant-1")
			datasetScope, err := checker.QueryScope(ctx, ScopeQuery{Kind: ResourceKindDataset, Operation: OperationRead})
			if err != nil {
				t.Fatalf("QueryScope(datasets) error: %v", err)
			}
			var datasetIDs []string
			if err := datasetScope.Apply(db.Model(&entity.Knowledgebase{})).Order("knowledgebase.id").Pluck("knowledgebase.id", &datasetIDs).Error; err != nil {
				t.Fatalf("query datasets: %v", err)
			}
			if len(datasetIDs) != len(tc.wantIDs) {
				t.Fatalf("dataset QueryScope IDs = %v, want %v", datasetIDs, tc.wantIDs)
			}
			for i := range datasetIDs {
				if datasetIDs[i] != tc.wantIDs[i] {
					t.Fatalf("dataset QueryScope IDs = %v, want %v", datasetIDs, tc.wantIDs)
				}
			}
			for datasetID, wantAllowed := range tc.wantCheck {
				err := checker.CheckResource(ctx, ResourceRef{Kind: ResourceKindDataset, ID: datasetID}, OperationRead)
				if allowed := err == nil; allowed != wantAllowed {
					t.Errorf("CheckResource(%s) allowed = %v, want %v (err=%v)", datasetID, allowed, wantAllowed, err)
				}
			}
			for documentID, wantAllowed := range tc.wantDocs {
				err := checker.CheckResource(ctx, ResourceRef{Kind: ResourceKindDocument, ID: documentID}, OperationRead)
				if allowed := err == nil; allowed != wantAllowed {
					t.Errorf("CheckResource(%s) allowed = %v, want %v (err=%v)", documentID, allowed, wantAllowed, err)
				}
			}

			for _, documentCase := range []struct {
				datasetID  string
				wantIDs    []string
				parentRead bool
			}{
				{datasetID: "private-dataset", wantIDs: []string{"private-owned-document"}, parentRead: tc.userID == "dataset-owner"},
				{datasetID: "team-dataset", wantIDs: []string{"team-document"}, parentRead: tc.userID == "dataset-owner" || tc.userID == "team-reader" || (tc.userID == "tenant-owner" && tenantOwnerCanReadTeamDataset)},
			} {
				documentScope, err := checker.QueryScope(ctx, ScopeQuery{
					Kind: ResourceKindDocument, Parent: ResourceRef{Kind: ResourceKindDataset, ID: documentCase.datasetID}, Operation: OperationRead,
				})
				if !documentCase.parentRead {
					if !errors.Is(err, ErrPermissionDenied) {
						t.Errorf("QueryScope(documents for %s) error = %v, want permission denied", documentCase.datasetID, err)
					}
					continue
				}
				if err != nil {
					t.Fatalf("QueryScope(documents for %s) error: %v", documentCase.datasetID, err)
				}
				var documentIDs []string
				if err := documentScope.Apply(db.Model(&entity.Document{})).Order("document.id").Pluck("document.id", &documentIDs).Error; err != nil {
					t.Fatalf("query documents for %s: %v", documentCase.datasetID, err)
				}
				if len(documentIDs) != len(documentCase.wantIDs) {
					t.Errorf("document QueryScope IDs for %s = %v, want %v", documentCase.datasetID, documentIDs, documentCase.wantIDs)
					continue
				}
				for i := range documentIDs {
					if documentIDs[i] != documentCase.wantIDs[i] {
						t.Errorf("document QueryScope IDs for %s = %v, want %v", documentCase.datasetID, documentIDs, documentCase.wantIDs)
					}
				}
			}
		})
	}
}

func seedResourceOwnerScope(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.Document{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}

	valid := string(entity.StatusValid)
	datasets := []entity.Knowledgebase{
		{ID: "private-dataset", UserID: "dataset-owner", TenantID: "tenant-1", CreatedBy: "tenant-owner", Permission: string(entity.TenantPermissionMe), Status: &valid},
		{ID: "team-dataset", UserID: "dataset-owner", TenantID: "tenant-1", CreatedBy: "tenant-owner", Permission: string(entity.TenantPermissionTeam), Status: &valid},
	}
	for i := range datasets {
		if err := db.Create(&datasets[i]).Error; err != nil {
			t.Fatalf("create dataset %q: %v", datasets[i].ID, err)
		}
	}
	documents := []entity.Document{
		{ID: "private-owned-document", KbID: "private-dataset", UserID: "dataset-owner", CreatedBy: "tenant-owner", Status: &valid, ParserConfig: entity.JSONMap{}},
		{ID: "private-other-document", KbID: "private-dataset", UserID: "document-owner", CreatedBy: "dataset-owner", Status: &valid, ParserConfig: entity.JSONMap{}},
		{ID: "team-document", KbID: "team-dataset", UserID: "document-owner", CreatedBy: "document-owner", Status: &valid, ParserConfig: entity.JSONMap{}},
	}
	for i := range documents {
		if err := db.Create(&documents[i]).Error; err != nil {
			t.Fatalf("create document %q: %v", documents[i].ID, err)
		}
	}
	memberships := []entity.UserTenant{
		{ID: "tenant-owner-membership", UserID: "tenant-owner", TenantID: "tenant-1", Role: string(RoleOwner), Status: &valid},
		{ID: "dataset-owner-membership", UserID: "dataset-owner", TenantID: "tenant-1", Role: string(RoleNormal), Status: &valid},
		{ID: "team-reader-membership", UserID: "team-reader", TenantID: "tenant-1", Role: string(RoleNormal), Status: &valid},
	}
	for i := range memberships {
		if err := db.Create(&memberships[i]).Error; err != nil {
			t.Fatalf("create membership %q: %v", memberships[i].ID, err)
		}
	}
	if err := prepareEnterpriseDatabaseSourceFixture(db, "tenant-1"); err != nil {
		t.Fatalf("prepare Enterprise permission fixture: %v", err)
	}
}

func TestListReadableDocumentIDsLargeSelection(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	seedResourceOwnerScope(t, db)
	ctx := WithIdentity(context.Background(), "dataset-owner", "tenant-1")
	// The first and last batches overlap. The private document of
	// another owner must stay out even when selected in the last batch.
	candidates := make([]string, 70000)
	for i := range candidates {
		candidates[i] = "missing-" + strconv.Itoa(i)
	}
	candidates[0] = "private-owned-document"
	copy(candidates[len(candidates)-3:], []string{"private-other-document", "team-document", "private-owned-document"})
	datasets := []string{"team-dataset", "private-dataset"}
	ids, err := ListReadableDocumentIDs(ctx, db, datasets, candidates)
	if err != nil || strings.Join(ids, ",") != "team-document,private-owned-document" {
		t.Fatalf("large selection = %v, %v", ids, err)
	}

	// A later failure must discard results from the first statement.
	failure := errors.New("second document read failed")
	reads := 0
	const hook = "test:fail_second_document_read"
	if err := db.Callback().Row().Before("gorm:row").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "document" {
			reads++
			if reads == 2 {
				tx.AddError(failure)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Callback().Row().Remove(hook) })
	ids, err = ListReadableDocumentIDs(ctx, db, datasets, candidates)
	if !errors.Is(err, failure) || ids != nil {
		t.Fatalf("got %v, %v, want no ids and the batch error", ids, err)
	}
}

func TestDatabaseCheckerScopesDatasetsToMembershipAndVisibility(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}

	valid := string(entity.StatusValid)
	datasets := []entity.Knowledgebase{
		{ID: "team-visible", TenantID: "member-tenant", CreatedBy: "tenant-owner", Permission: string(entity.TenantPermissionTeam), Status: &valid},
		{ID: "private-hidden", TenantID: "member-tenant", CreatedBy: "tenant-owner", Permission: string(entity.TenantPermissionMe), Status: &valid},
		{ID: "outside-tenant", TenantID: "other-tenant", CreatedBy: "other-owner", Permission: string(entity.TenantPermissionTeam), Status: &valid},
	}
	for i := range datasets {
		if err := db.Create(&datasets[i]).Error; err != nil {
			t.Fatalf("create dataset %q: %v", datasets[i].ID, err)
		}
	}
	memberships := []entity.UserTenant{
		{ID: "member", UserID: "member-user", TenantID: "member-tenant", Role: string(RoleNormal), Status: &valid},
		{ID: "admin", UserID: "admin-user", TenantID: "member-tenant", Role: string(RoleAdmin), Status: &valid},
		{ID: "owner", UserID: "tenant-owner", TenantID: "member-tenant", Role: string(RoleOwner), Status: &valid},
		{ID: "other-owner", UserID: "other-owner", TenantID: "other-tenant", Role: string(RoleOwner), Status: &valid},
	}
	for i := range memberships {
		if err := db.Create(&memberships[i]).Error; err != nil {
			t.Fatalf("create membership %q: %v", memberships[i].ID, err)
		}
	}

	checker := newCommunityDatabaseChecker(db)
	scope, err := checker.Scope(WithIdentity(context.Background(), "member-user", ""), ScopeQuery{
		Kind: ResourceKindDataset, Operation: OperationRead,
	})
	if err != nil {
		t.Fatalf("Scope(datasets) error = %v", err)
	}
	if scope.Mode != ScopeIDs || len(scope.ResourceIDs) != 1 || scope.ResourceIDs[0] != "team-visible" {
		t.Fatalf("Scope(datasets) = %+v, want only the team-visible dataset", scope)
	}

	adminScope, err := checker.Scope(WithIdentity(context.Background(), "admin-user", ""), ScopeQuery{
		Kind: ResourceKindDataset, Operation: OperationRead,
	})
	if err != nil {
		t.Fatalf("Scope(datasets, admin) error = %v", err)
	}
	if adminScope.Mode != ScopeIDs || len(adminScope.ResourceIDs) != 1 || adminScope.ResourceIDs[0] != "team-visible" {
		t.Fatalf("Scope(datasets, admin) = %+v, want team-visible dataset", adminScope)
	}

	queryScope, err := checker.QueryScope(WithIdentity(context.Background(), "member-user", ""), ScopeQuery{
		Kind: ResourceKindDataset, Operation: OperationRead,
	})
	if err != nil {
		t.Fatalf("QueryScope(datasets) error = %v", err)
	}
	var queryIDs []string
	if err := queryScope.Apply(db.Model(&entity.Knowledgebase{})).Order("knowledgebase.id").Pluck("knowledgebase.id", &queryIDs).Error; err != nil {
		t.Fatalf("query authorized datasets: %v", err)
	}
	if len(queryIDs) != 1 || queryIDs[0] != "team-visible" {
		t.Fatalf("QueryScope(datasets) returned %v, want only team-visible", queryIDs)
	}
	adminQueryScope, err := checker.QueryScope(WithIdentity(context.Background(), "admin-user", ""), ScopeQuery{
		Kind: ResourceKindDataset, Operation: OperationRead,
	})
	if err != nil {
		t.Fatalf("QueryScope(datasets, admin) error = %v", err)
	}
	var adminQueryIDs []string
	if err := adminQueryScope.Apply(db.Model(&entity.Knowledgebase{})).Order("knowledgebase.id").Pluck("knowledgebase.id", &adminQueryIDs).Error; err != nil {
		t.Fatalf("query authorized datasets for admin: %v", err)
	}
	if len(adminQueryIDs) != 1 || adminQueryIDs[0] != "team-visible" {
		t.Fatalf("QueryScope(datasets, admin) returned %v, want team-visible", adminQueryIDs)
	}
	dryRun := db.Session(&gorm.Session{DryRun: true})
	statement := queryScope.Apply(dryRun.Model(&entity.Knowledgebase{})).Find(&[]entity.Knowledgebase{}).Statement
	if !strings.Contains(strings.ToUpper(statement.SQL.String()), "EXISTS") {
		t.Fatalf("QueryScope should compile authorization into SQL, got: %s", statement.SQL.String())
	}
}

func TestCheckerQueryScopeFallsBackToAuthorizedIDs(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec("CREATE TABLE dialog (id TEXT PRIMARY KEY)").Error; err != nil {
		t.Fatalf("create dialog table: %v", err)
	}
	if err := db.Exec("INSERT INTO dialog (id) VALUES (?), (?)", "visible-chat", "hidden-chat").Error; err != nil {
		t.Fatalf("insert chats: %v", err)
	}

	chatRef := ResourceRef{Kind: ResourceKindChat, ID: "visible-chat"}
	source := &permissionTestSource{
		memberships: map[string]*Membership{
			"member\x00tenant": {UserID: "member", TenantID: "tenant", Role: RoleNormal, Active: true},
		},
		resources: map[ResourceRef]Resource{
			chatRef: {
				Ref: chatRef, TenantID: "tenant", OwnerUserID: "tenant", Visibility: VisibilityTenant,
				TenantRequirement: TenantMember, OwnerOperations: []Operation{OperationRead}, Active: true,
			},
		},
		candidates: []ResourceRef{chatRef},
	}
	queryScope, err := newChecker(source).QueryScope(WithIdentity(context.Background(), "member", ""), ScopeQuery{
		Kind: ResourceKindChat, Operation: OperationRead,
	})
	if err != nil {
		t.Fatalf("QueryScope(chats) error = %v", err)
	}
	var ids []string
	if err := queryScope.Apply(db.Table("dialog")).Order("dialog.id").Pluck("dialog.id", &ids).Error; err != nil {
		t.Fatalf("query chats with fallback scope: %v", err)
	}
	if len(ids) != 1 || ids[0] != "visible-chat" {
		t.Fatalf("QueryScope(chats) returned %v, want only visible-chat", ids)
	}
}

func TestDatabaseCheckerSharedCanvasRestrictsOwnerOperations(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.UserCanvas{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}
	valid := string(entity.StatusValid)
	canvases := []entity.UserCanvas{
		{ID: "team-canvas", UserID: "owner-1", Permission: string(entity.TenantPermissionTeam)},
		{ID: "private-canvas", UserID: "owner-1", Permission: string(entity.TenantPermissionMe)},
		{ID: "other-team-canvas", UserID: "owner-2", Permission: string(entity.TenantPermissionTeam)},
	}
	for i := range canvases {
		if err := db.Create(&canvases[i]).Error; err != nil {
			t.Fatalf("create canvas %q: %v", canvases[i].ID, err)
		}
	}
	membership := entity.UserTenant{
		ID: "member-owner-1", UserID: "member-1", TenantID: "owner-1",
		Role: string(RoleNormal), Status: &valid,
	}
	if err := db.Create(&membership).Error; err != nil {
		t.Fatalf("create membership: %v", err)
	}
	adminMembership := entity.UserTenant{
		ID: "admin-owner-1", UserID: "admin-1", TenantID: "owner-1",
		Role: string(RoleAdmin), Status: &valid,
	}
	if err := db.Create(&adminMembership).Error; err != nil {
		t.Fatalf("create admin membership: %v", err)
	}
	checker := newCommunityDatabaseChecker(db)
	teamCanvas := ResourceRef{Kind: ResourceKindCanvas, ID: "team-canvas"}
	privateCanvas := ResourceRef{Kind: ResourceKindCanvas, ID: "private-canvas"}

	for _, operation := range []Operation{OperationRead, OperationUpdate, OperationRun, OperationUse} {
		if err := checker.CheckResource(WithIdentity(context.Background(), membership.UserID, ""), teamCanvas, operation); err != nil {
			t.Errorf("team member CheckResource(%s) error = %v, want nil", operation, err)
		}
	}
	for _, operation := range []Operation{OperationShare, OperationDelete} {
		if err := checker.CheckResource(WithIdentity(context.Background(), membership.UserID, ""), teamCanvas, operation); !errors.Is(err, ErrPermissionDenied) {
			t.Errorf("team member CheckResource(%s) error = %v, want permission denied", operation, err)
		}
	}
	for _, operation := range []Operation{OperationShare, OperationDelete} {
		if err := checker.CheckResource(WithIdentity(context.Background(), "owner-1", ""), teamCanvas, operation); err != nil {
			t.Errorf("canvas owner CheckResource(%s) error = %v, want nil", operation, err)
		}
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), adminMembership.UserID, ""), teamCanvas, OperationRead); err != nil {
		t.Errorf("tenant admin CheckResource(read) error = %v, want nil", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "owner-1", ""), privateCanvas, OperationDelete); err != nil {
		t.Errorf("owner CheckResource(delete) error = %v, want nil", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "outsider", ""), teamCanvas, OperationRead); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("outsider CheckResource(read) error = %v, want permission denied", err)
	}

	scope, err := checker.Scope(WithIdentity(context.Background(), membership.UserID, ""), ScopeQuery{
		Kind: ResourceKindCanvas, Operation: OperationRead,
	})
	if err != nil {
		t.Fatalf("Scope(canvases) error = %v", err)
	}
	if scope.Mode != ScopeIDs || len(scope.ResourceIDs) != 1 || scope.ResourceIDs[0] != teamCanvas.ID {
		t.Fatalf("Scope(canvases) = %+v, want only team-canvas", scope)
	}
}

func TestDatabaseCheckerListsTenantCanvasCreatedByAnotherMember(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.UserCanvas{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}

	valid := string(entity.StatusValid)
	tenantID := "tenant-1"
	otherTenantID := "tenant-2"
	membership := entity.UserTenant{
		ID: "member-tenant-1", UserID: "member-1", TenantID: tenantID,
		Role: string(RoleNormal), Status: &valid,
	}
	if err := db.Create(&membership).Error; err != nil {
		t.Fatalf("create tenant membership: %v", err)
	}
	canvases := []entity.UserCanvas{
		{ID: "shared-canvas", UserID: "creator-1", TenantID: &tenantID, Permission: string(entity.TenantPermissionTeam)},
		{ID: "private-canvas", UserID: "creator-1", TenantID: &tenantID, Permission: string(entity.TenantPermissionMe)},
		{ID: "other-tenant-canvas", UserID: "creator-2", TenantID: &otherTenantID, Permission: string(entity.TenantPermissionTeam)},
	}
	if err := db.Create(&canvases).Error; err != nil {
		t.Fatalf("create canvases: %v", err)
	}

	scope, err := newCommunityDatabaseChecker(db).Scope(WithIdentity(context.Background(), membership.UserID, ""), ScopeQuery{
		Kind: ResourceKindCanvas, Operation: OperationRead,
	})
	if err != nil {
		t.Fatalf("Scope(canvases) error = %v", err)
	}
	if scope.Mode != ScopeIDs || len(scope.ResourceIDs) != 1 || scope.ResourceIDs[0] != "shared-canvas" {
		t.Fatalf("Scope(canvases) = %+v, want only shared-canvas", scope)
	}
}

func TestDatabaseCheckerRestrictsAgentSessionRunToCreator(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.UserCanvas{}, &entity.API4Conversation{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}
	if err := db.Create(&entity.UserCanvas{ID: "canvas-1", UserID: "canvas-owner"}).Error; err != nil {
		t.Fatalf("create canvas: %v", err)
	}
	if err := db.Create(&entity.API4Conversation{ID: "session-1", DialogID: "canvas-1", UserID: "session-owner"}).Error; err != nil {
		t.Fatalf("create session: %v", err)
	}
	checker := newCommunityDatabaseChecker(db)
	session := ResourceRef{Kind: ResourceKindAgentSession, ID: "session-1"}
	if err := checker.CheckResource(WithIdentity(context.Background(), "session-owner", ""), session, OperationRun); err != nil {
		t.Fatalf("session owner CheckResource(run) error = %v, want nil", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "canvas-owner", ""), session, OperationRun); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("canvas owner CheckResource(run) error = %v, want permission denied for another user's session", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "outsider", ""), session, OperationRun); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("outsider CheckResource(run) error = %v, want permission denied", err)
	}

	scope, err := checker.Scope(WithIdentity(context.Background(), "session-owner", ""), ScopeQuery{
		Kind: ResourceKindAgentSession, Parent: ResourceRef{Kind: ResourceKindCanvas, ID: "canvas-1"}, Operation: OperationRun,
	})
	if err != nil {
		t.Fatalf("Scope(agent sessions) error = %v", err)
	}
	if scope.Mode != ScopeIDs || len(scope.ResourceIDs) != 1 || scope.ResourceIDs[0] != session.ID {
		t.Fatalf("Scope(agent sessions) = %+v, want only session-1", scope)
	}
}

func TestDatabaseCheckerAuthorizesMemoryFromPersistedRows(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.Memory{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}

	valid := string(entity.StatusValid)
	memories := []entity.Memory{
		{ID: "team-memory", Name: "team", UserID: "team-owner", TenantID: "team-1", StorageType: "table", EmbdID: "embedding", LLMID: "chat", Permissions: string(entity.TenantPermissionTeam), MemorySize: 1024, ForgettingPolicy: "FIFO", Temperature: 0.5},
		{ID: "private-memory", Name: "private", UserID: "owner-1", TenantID: "owner-1", StorageType: "table", EmbdID: "embedding", LLMID: "chat", Permissions: string(entity.TenantPermissionMe), MemorySize: 1024, ForgettingPolicy: "FIFO", Temperature: 0.5},
	}
	for i := range memories {
		if err := db.Create(&memories[i]).Error; err != nil {
			t.Fatalf("create memory %q: %v", memories[i].ID, err)
		}
	}
	membership := entity.UserTenant{
		ID: "member-team-1", UserID: "member-1", TenantID: "team-1",
		Role: string(RoleNormal), Status: &valid,
	}
	if err := db.Create(&membership).Error; err != nil {
		t.Fatalf("create membership: %v", err)
	}

	checker := newCommunityDatabaseChecker(db)
	teamRef := ResourceRef{Kind: ResourceKindMemory, ID: "team-memory"}
	privateRef := ResourceRef{Kind: ResourceKindMemory, ID: "private-memory"}
	resources, err := (&databaseSource{db: db}).GetResources(context.Background(), []ResourceRef{teamRef, privateRef})
	if err != nil {
		t.Fatalf("load memory authorization facts: %v", err)
	}
	if len(resources) != 2 {
		t.Fatalf("loaded %d memory resources, want 2", len(resources))
	}
	wantOwners := map[string]string{"team-memory": "team-owner", "private-memory": "owner-1"}
	for _, resource := range resources {
		if want := wantOwners[resource.Ref.ID]; resource.OwnerUserID != want {
			t.Errorf("memory resource %q owner = %q, want %q", resource.Ref.ID, resource.OwnerUserID, want)
		}
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), membership.UserID, ""), teamRef, OperationRead); err != nil {
		t.Errorf("team member CheckResource(read) error = %v, want nil", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), membership.UserID, ""), teamRef, OperationUpdate); err != nil {
		t.Errorf("team member CheckResource(update) error = %v, want nil", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), membership.UserID, ""), teamRef, OperationShare); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("team member CheckResource(share) error = %v, want permission denied", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "outsider", ""), teamRef, OperationRead); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("outsider CheckResource(read) error = %v, want permission denied", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "owner-1", ""), privateRef, OperationRead); err != nil {
		t.Errorf("memory owner CheckResource(read) error = %v, want nil", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), membership.UserID, ""), privateRef, OperationRead); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("team member CheckResource(private read) error = %v, want permission denied", err)
	}
}

func TestDatabaseCheckerScopesMemoriesToOwnerAndTeamMembership(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.Memory{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}

	memories := []entity.Memory{
		{ID: "owner-private", Name: "owner", TenantID: "member-1", StorageType: "table", EmbdID: "embedding", LLMID: "chat", Permissions: string(entity.TenantPermissionMe), MemorySize: 1024, ForgettingPolicy: "FIFO", Temperature: 0.5},
		{ID: "team-visible", Name: "team", TenantID: "team-1", StorageType: "table", EmbdID: "embedding", LLMID: "chat", Permissions: string(entity.TenantPermissionTeam), MemorySize: 1024, ForgettingPolicy: "FIFO", Temperature: 0.5},
		{ID: "team-private", Name: "private", TenantID: "team-1", StorageType: "table", EmbdID: "embedding", LLMID: "chat", Permissions: string(entity.TenantPermissionMe), MemorySize: 1024, ForgettingPolicy: "FIFO", Temperature: 0.5},
		{ID: "other-team", Name: "other", TenantID: "other-tenant", StorageType: "table", EmbdID: "embedding", LLMID: "chat", Permissions: string(entity.TenantPermissionTeam), MemorySize: 1024, ForgettingPolicy: "FIFO", Temperature: 0.5},
	}
	for i := range memories {
		if err := db.Create(&memories[i]).Error; err != nil {
			t.Fatalf("create memory %q: %v", memories[i].ID, err)
		}
	}
	valid := string(entity.StatusValid)
	memberships := []entity.UserTenant{
		{ID: "member-team-1", UserID: "member-1", TenantID: "team-1", Role: string(RoleNormal), Status: &valid},
		{ID: "owner-other", UserID: "other-owner", TenantID: "other-tenant", Role: string(RoleOwner), Status: &valid},
	}
	for i := range memberships {
		if err := db.Create(&memberships[i]).Error; err != nil {
			t.Fatalf("create membership %q: %v", memberships[i].ID, err)
		}
	}

	scope, err := newCommunityDatabaseChecker(db).Scope(WithIdentity(context.Background(), "member-1", ""), ScopeQuery{
		Kind: ResourceKindMemory, Operation: OperationRead,
	})
	if err != nil {
		t.Fatalf("Scope(memories) error = %v", err)
	}
	if scope.Mode != ScopeIDs || len(scope.ResourceIDs) != 2 {
		t.Fatalf("Scope(memories) = %+v, want owner-private and team-visible", scope)
	}
	got := map[string]bool{}
	for _, id := range scope.ResourceIDs {
		got[id] = true
	}
	for _, id := range []string{"owner-private", "team-visible"} {
		if !got[id] {
			t.Errorf("Scope(memories) missing authorized memory %q", id)
		}
	}
	for _, id := range []string{"team-private", "other-team"} {
		if got[id] {
			t.Errorf("Scope(memories) includes unauthorized memory %q", id)
		}
	}
}

func TestDatabaseCheckerAuthorizesFilesThroughLinkedDatasetAccess(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.File{}, &entity.File2Document{}, &entity.Document{}, &entity.Knowledgebase{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}

	valid := string(entity.StatusValid)
	datasets := []entity.Knowledgebase{
		{ID: "team-dataset", TenantID: "team-tenant", Name: "Team", EmbdID: "embedding", Permission: string(entity.TenantPermissionTeam), CreatedBy: "team-owner", Status: &valid},
		{ID: "private-dataset", TenantID: "private-tenant", Name: "Private", EmbdID: "embedding", Permission: string(entity.TenantPermissionMe), CreatedBy: "private-owner", Status: &valid},
	}
	for i := range datasets {
		if err := db.Create(&datasets[i]).Error; err != nil {
			t.Fatalf("create dataset %q: %v", datasets[i].ID, err)
		}
	}
	files := []entity.File{
		{ID: "team-file", ParentID: "team-root", TenantID: "file-owner", CreatedBy: "file-creator", Name: "team.pdf", Type: "pdf"},
		{ID: "private-file", ParentID: "private-root", TenantID: "file-owner", CreatedBy: "file-creator", Name: "private.pdf", Type: "pdf"},
	}
	for i := range files {
		if err := db.Create(&files[i]).Error; err != nil {
			t.Fatalf("create file %q: %v", files[i].ID, err)
		}
	}
	documents := []entity.Document{
		{ID: "team-document", KbID: "team-dataset", ParserID: "general", ParserConfig: entity.JSONMap{}, SourceType: "local", Type: "pdf", CreatedBy: "team-owner", Suffix: "pdf", Status: &valid},
		{ID: "private-document", KbID: "private-dataset", ParserID: "general", ParserConfig: entity.JSONMap{}, SourceType: "local", Type: "pdf", CreatedBy: "private-owner", Suffix: "pdf", Status: &valid},
	}
	for i := range documents {
		if err := db.Create(&documents[i]).Error; err != nil {
			t.Fatalf("create document %q: %v", documents[i].ID, err)
		}
	}
	for i, file := range files {
		fileID, documentID := file.ID, documents[i].ID
		mapping := entity.File2Document{ID: "mapping-" + file.ID, FileID: &fileID, DocumentID: &documentID}
		if err := db.Create(&mapping).Error; err != nil {
			t.Fatalf("create file-document mapping for %q: %v", file.ID, err)
		}
	}
	memberships := []entity.UserTenant{
		{ID: "team-owner-membership", UserID: "team-owner", TenantID: "team-tenant", Role: string(RoleOwner), Status: &valid},
		{ID: "team-member-membership", UserID: "team-member", TenantID: "team-tenant", Role: string(RoleNormal), Status: &valid},
		{ID: "team-admin-membership", UserID: "team-admin", TenantID: "team-tenant", Role: string(RoleAdmin), Status: &valid},
		{ID: "private-owner-membership", UserID: "private-owner", TenantID: "private-tenant", Role: string(RoleOwner), Status: &valid},
	}
	for i := range memberships {
		if err := db.Create(&memberships[i]).Error; err != nil {
			t.Fatalf("create membership %q: %v", memberships[i].ID, err)
		}
	}

	checker := newCommunityDatabaseChecker(db)
	teamFile := ResourceRef{Kind: ResourceKindFile, ID: "team-file"}
	if err := checker.CheckResource(WithIdentity(context.Background(), "team-member", ""), teamFile, OperationRead); err != nil {
		t.Errorf("team member CheckResource(file read) error = %v, want nil", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "team-admin", ""), teamFile, OperationRead); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("team admin CheckResource(file read) error = %v, want permission denied (dataset access requires a normal member)", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "outsider", ""), teamFile, OperationRead); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("outsider CheckResource(file read) error = %v, want permission denied", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "private-owner", ""), ResourceRef{Kind: ResourceKindFile, ID: "private-file"}, OperationRead); err != nil {
		t.Errorf("private dataset owner CheckResource(file read) error = %v, want nil", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "team-member", ""), ResourceRef{Kind: ResourceKindFile, ID: "private-file"}, OperationRead); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("team member CheckResource(private file read) error = %v, want permission denied", err)
	}

	resources, err := (&databaseSource{db: db}).GetResources(context.Background(), []ResourceRef{teamFile})
	if err != nil {
		t.Fatalf("load file authorization facts: %v", err)
	}
	if len(resources) != 1 {
		t.Fatalf("loaded %d file resources, want 1", len(resources))
	}
	resource := resources[0]
	if resource.TenantID != "file-owner" || resource.OwnerUserID != "file-creator" || resource.CreatedBy != "file-creator" {
		t.Errorf("file authorization facts = %+v, want tenant file-owner and creator/owner file-creator", resource)
	}
	if resource.Visibility != VisibilityShared || len(resource.SharedWithTenantIDs) != 1 || resource.SharedWithTenantIDs[0] != "team-tenant" || len(resource.SharedWithUserIDs) != 1 || resource.SharedWithUserIDs[0] != "team-owner" {
		t.Errorf("file sharing facts = %+v, want team tenant and its owner", resource)
	}
}

func TestDatabaseSourceResolvesFileOwnerFromItsTenant(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.File{}, &entity.File2Document{}, &entity.Document{}, &entity.Knowledgebase{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}

	valid := string(entity.StatusValid)
	if err := db.Create(&entity.UserTenant{
		ID: "tenant-owner-membership", UserID: "tenant-owner", TenantID: "tenant-1",
		Role: string(RoleOwner), Status: &valid,
	}).Error; err != nil {
		t.Fatalf("create tenant owner membership: %v", err)
	}
	if err := db.Create(&entity.File{
		ID: "legacy-file", TenantID: "tenant-1", CreatedBy: "", Name: "legacy.pdf", Type: "pdf",
	}).Error; err != nil {
		t.Fatalf("create legacy file: %v", err)
	}

	resources, err := (&databaseSource{db: db}).GetResources(context.Background(), []ResourceRef{{Kind: ResourceKindFile, ID: "legacy-file"}})
	if err != nil {
		t.Fatalf("load file authorization facts: %v", err)
	}
	if len(resources) != 1 || resources[0].TenantID != "tenant-1" || resources[0].OwnerUserID != "tenant-owner" {
		t.Fatalf("file authorization facts = %+v, want tenant tenant-1 and owner tenant-owner", resources)
	}
}

func TestDatabaseCheckerScopesFilesAndFoldersToOwnedFolder(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.File{}, &entity.File2Document{}, &entity.Document{}, &entity.Knowledgebase{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}
	files := []entity.File{
		{ID: "root", ParentID: "root", TenantID: "user-1", CreatedBy: "user-1", Name: "/", Type: "folder"},
		{ID: "child-file", ParentID: "root", TenantID: "user-1", CreatedBy: "user-1", Name: "notes.pdf", Type: "pdf"},
		{ID: "child-folder", ParentID: "root", TenantID: "user-1", CreatedBy: "user-1", Name: "notes", Type: "folder"},
		{ID: "nested-file", ParentID: "child-folder", TenantID: "user-1", CreatedBy: "user-1", Name: "nested.pdf", Type: "pdf"},
		{ID: "other-tenant-file", ParentID: "root", TenantID: "user-2", CreatedBy: "user-2", Name: "private.pdf", Type: "pdf"},
	}
	for i := range files {
		if err := db.Create(&files[i]).Error; err != nil {
			t.Fatalf("create file %q: %v", files[i].ID, err)
		}
	}
	checker := newCommunityDatabaseChecker(db)
	parent := ResourceRef{Kind: ResourceKindFolder, ID: "root"}
	for _, test := range []struct {
		kind ResourceKind
		want string
	}{
		{kind: ResourceKindFile, want: "child-file"},
		{kind: ResourceKindFolder, want: "child-folder"},
	} {
		scope, err := checker.Scope(WithIdentity(context.Background(), "user-1", ""), ScopeQuery{
			Kind: test.kind, Parent: parent, Operation: OperationRead,
		})
		if err != nil {
			t.Fatalf("Scope(%s) error = %v", test.kind, err)
		}
		if scope.Mode != ScopeIDs || len(scope.ResourceIDs) != 1 || scope.ResourceIDs[0] != test.want {
			t.Errorf("Scope(%s) = %+v, want only %q", test.kind, scope, test.want)
		}
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "user-1", ""), ResourceRef{Kind: ResourceKindFolder, ID: "child-file"}, OperationRead); !errors.Is(err, ErrResourceNotFound) {
		t.Errorf("folder ref to a file CheckResource error = %v, want resource not found", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "user-1", ""), ResourceRef{Kind: ResourceKindFile, ID: "child-folder"}, OperationRead); !errors.Is(err, ErrResourceNotFound) {
		t.Errorf("file ref to a folder CheckResource error = %v, want resource not found", err)
	}
	otherParent := ResourceRef{Kind: ResourceKindFolder, ID: "root"}
	if scope, err := checker.Scope(WithIdentity(context.Background(), "user-2", ""), ScopeQuery{
		Kind: ResourceKindFile, Parent: otherParent, Operation: OperationRead,
	}); err != nil || scope.Mode != ScopeNone {
		t.Errorf("Scope(other user's folder) = (%+v, %v), want empty scope", scope, err)
	}
}

func TestFileResourceFallsBackToTenantOwnerWhenCreatorIsMissing(t *testing.T) {
	resource := fileResource(ResourceKindFile, &entity.File{
		ID:       "legacy-file",
		TenantID: "owner-user",
	}, nil, nil, nil)
	if resource.OwnerUserID != "owner-user" {
		t.Fatalf("legacy file owner = %q, want tenant owner %q", resource.OwnerUserID, "owner-user")
	}
}

func TestDatabaseCheckerKeepsChatsPrivateToTheirOwner(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.Chat{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}
	valid := string(entity.StatusValid)
	invalid := string(entity.StatusInvalid)
	invited := entity.TenantMembershipStatusInvited
	chats := []entity.Chat{
		{ID: "team-chat", TenantID: "team-tenant", LLMSetting: entity.JSONMap{}, PromptConfig: entity.JSONMap{}, KBIDs: entity.JSONSlice{}, DoRefer: "1", Status: &valid},
		{ID: "inactive-chat", TenantID: "team-tenant", LLMSetting: entity.JSONMap{}, PromptConfig: entity.JSONMap{}, KBIDs: entity.JSONSlice{}, DoRefer: "1", Status: &invalid},
		{ID: "other-chat", TenantID: "other-tenant", LLMSetting: entity.JSONMap{}, PromptConfig: entity.JSONMap{}, KBIDs: entity.JSONSlice{}, DoRefer: "1", Status: &valid},
	}
	for i := range chats {
		if err := db.Create(&chats[i]).Error; err != nil {
			t.Fatalf("create chat %q: %v", chats[i].ID, err)
		}
	}
	membership := entity.UserTenant{
		ID: "member-team", UserID: "member-1", TenantID: "team-tenant", Role: string(RoleNormal), Status: &valid,
	}
	if err := db.Create(&membership).Error; err != nil {
		t.Fatalf("create membership: %v", err)
	}
	inviteMembership := entity.UserTenant{
		ID: "invite-team", UserID: "invite-1", TenantID: "team-tenant", Status: &invited,
	}
	if err := db.Create(&inviteMembership).Error; err != nil {
		t.Fatalf("create invite membership: %v", err)
	}

	checker := newCommunityDatabaseChecker(db)
	teamChat := ResourceRef{Kind: ResourceKindChat, ID: "team-chat"}
	member := permissionTestIdentity{UserID: membership.UserID}
	for _, operation := range []Operation{OperationRead, OperationCreate, OperationRun, OperationUse} {
		if err := checker.CheckResource(WithIdentity(context.Background(), member.UserID, member.TenantID), teamChat, operation); !errors.Is(err, ErrPermissionDenied) {
			t.Errorf("team member CheckResource(chat, %s) error = %v, want permission denied", operation, err)
		}
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "team-tenant", ""), teamChat, OperationUpdate); err != nil {
		t.Errorf("chat owner CheckResource(update) error = %v, want nil", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "invite-1", ""), teamChat, OperationRead); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("invited user CheckResource(read) error = %v, want permission denied", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), member.UserID, member.TenantID), ResourceRef{Kind: ResourceKindChat, ID: "inactive-chat"}, OperationRead); !errors.Is(err, ErrResourceNotFound) {
		t.Errorf("inactive chat CheckResource(read) error = %v, want resource not found", err)
	}
	scope, err := checker.Scope(WithIdentity(context.Background(), member.UserID, member.TenantID), ScopeQuery{Kind: ResourceKindChat, Operation: OperationRead})
	if err != nil {
		t.Fatalf("Scope(chats) error = %v", err)
	}
	if scope.Mode != ScopeNone || len(scope.ResourceIDs) != 0 {
		t.Fatalf("team member Scope(chats) = %+v, want empty scope", scope)
	}

	ownerScope, err := checker.Scope(WithIdentity(context.Background(), "team-tenant", ""), ScopeQuery{Kind: ResourceKindChat, Operation: OperationRead})
	if err != nil {
		t.Fatalf("owner Scope(chats) error = %v", err)
	}
	if ownerScope.Mode != ScopeIDs || len(ownerScope.ResourceIDs) != 1 || ownerScope.ResourceIDs[0] != "team-chat" {
		t.Fatalf("owner Scope(chats) = %+v, want only team-chat", ownerScope)
	}
}

func TestDatabaseCheckerScopesChatSessionsAndRestrictsMutations(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.Chat{}, &entity.ChatSession{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}
	valid := string(entity.StatusValid)
	chat := entity.Chat{
		ID: "team-chat", TenantID: "team-tenant", LLMSetting: entity.JSONMap{},
		PromptConfig: entity.JSONMap{}, KBIDs: entity.JSONSlice{}, DoRefer: "1", Status: &valid,
	}
	if err := db.Create(&chat).Error; err != nil {
		t.Fatalf("create chat: %v", err)
	}
	creatorID := "session-creator"
	removedCreatorID := "removed-creator"
	sessions := []entity.ChatSession{
		{ID: "creator-session", DialogID: chat.ID, UserID: &creatorID},
		{ID: "removed-creator-session", DialogID: chat.ID, UserID: &removedCreatorID},
	}
	for i := range sessions {
		if err := db.Create(&sessions[i]).Error; err != nil {
			t.Fatalf("create chat session %q: %v", sessions[i].ID, err)
		}
	}
	memberships := []entity.UserTenant{
		{ID: "creator-membership", UserID: creatorID, TenantID: chat.TenantID, Role: string(RoleNormal), Status: &valid},
		{ID: "reader-membership", UserID: "team-reader", TenantID: chat.TenantID, Role: string(RoleNormal), Status: &valid},
	}
	for i := range memberships {
		if err := db.Create(&memberships[i]).Error; err != nil {
			t.Fatalf("create membership %q: %v", memberships[i].ID, err)
		}
	}
	checker := newCommunityDatabaseChecker(db)
	creatorSession := ResourceRef{Kind: ResourceKindChatSession, ID: "creator-session"}
	reader := permissionTestIdentity{UserID: "team-reader"}
	if err := checker.CheckResource(WithIdentity(context.Background(), reader.UserID, reader.TenantID), creatorSession, OperationRead); err != nil {
		t.Errorf("tenant member CheckResource(session read) error = %v, want nil", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), reader.UserID, reader.TenantID), creatorSession, OperationUpdate); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("tenant member CheckResource(session update) error = %v, want permission denied", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), creatorID, ""), creatorSession, OperationUpdate); err != nil {
		t.Errorf("session creator CheckResource(update) error = %v, want nil", err)
	}
	creatorAccess, err := checker.ResolveAccess(WithIdentity(context.Background(), creatorID, ""), creatorSession)
	if err != nil {
		t.Fatalf("session creator ResolveAccess() error = %v", err)
	}
	if creatorAccess.Source != AccessSourceCreator {
		t.Errorf("session creator access source = %q, want %q", creatorAccess.Source, AccessSourceCreator)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), chat.TenantID, ""), creatorSession, OperationDelete); err != nil {
		t.Errorf("chat owner CheckResource(session delete) error = %v, want nil", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), removedCreatorID, ""), ResourceRef{Kind: ResourceKindChatSession, ID: "removed-creator-session"}, OperationUpdate); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("creator without active membership CheckResource(update) error = %v, want permission denied", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "outsider", ""), creatorSession, OperationRead); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("outsider CheckResource(session read) error = %v, want permission denied", err)
	}

	scope, err := checker.Scope(WithIdentity(context.Background(), reader.UserID, reader.TenantID), ScopeQuery{
		Kind: ResourceKindChatSession, Parent: ResourceRef{Kind: ResourceKindChat, ID: chat.ID}, Operation: OperationRead,
	})
	if err != nil {
		t.Fatalf("Scope(chat sessions) error = %v", err)
	}
	if scope.Mode != ScopeIDs || len(scope.ResourceIDs) != 2 {
		t.Fatalf("Scope(chat sessions) = %+v, want both sessions visible read-only", scope)
	}
}

func TestDatabaseCheckerKeepsSearchAppsPrivateToTheirCreator(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.Search{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}
	valid := string(entity.StatusValid)
	invalid := string(entity.StatusInvalid)
	invited := entity.TenantMembershipStatusInvited
	searchApps := []entity.Search{
		{ID: "team-search", TenantID: "team-tenant", CreatedBy: "team-owner", Name: "Team search", SearchConfig: entity.JSONMap{}, Status: &valid},
		{ID: "member-search", TenantID: "member-1", CreatedBy: "member-1", Name: "Personal search", SearchConfig: entity.JSONMap{}, Status: &valid},
		{ID: "other-search", TenantID: "other-tenant", CreatedBy: "other-owner", Name: "Other search", SearchConfig: entity.JSONMap{}, Status: &valid},
		{ID: "inactive-search", TenantID: "team-tenant", CreatedBy: "team-owner", Name: "Inactive search", SearchConfig: entity.JSONMap{}, Status: &invalid},
	}
	for i := range searchApps {
		if err := db.Create(&searchApps[i]).Error; err != nil {
			t.Fatalf("create search app %q: %v", searchApps[i].ID, err)
		}
	}
	memberships := []entity.UserTenant{
		{ID: "member-team", UserID: "member-1", TenantID: "team-tenant", Role: string(RoleNormal), Status: &valid},
		{ID: "owner-team", UserID: "team-owner", TenantID: "team-tenant", Role: string(RoleOwner), Status: &valid},
		{ID: "invite-team", UserID: "invite-1", TenantID: "team-tenant", Status: &invited},
	}
	for i := range memberships {
		if err := db.Create(&memberships[i]).Error; err != nil {
			t.Fatalf("create membership %q: %v", memberships[i].ID, err)
		}
	}

	checker := newCommunityDatabaseChecker(db)
	teamSearch := ResourceRef{Kind: ResourceKindSearchApp, ID: "team-search"}
	member := permissionTestIdentity{UserID: "member-1"}
	if err := checker.CheckResource(WithIdentity(context.Background(), member.UserID, member.TenantID), teamSearch, OperationRead); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("tenant member CheckResource(search read) error = %v, want permission denied", err)
	}
	for _, operation := range []Operation{OperationUpdate, OperationDelete, OperationRun, OperationUse} {
		if err := checker.CheckResource(WithIdentity(context.Background(), member.UserID, member.TenantID), teamSearch, operation); !errors.Is(err, ErrPermissionDenied) {
			t.Errorf("tenant member CheckResource(search %s) error = %v, want permission denied", operation, err)
		}
	}
	for _, operation := range []Operation{OperationRead, OperationUpdate, OperationDelete, OperationRun, OperationUse} {
		if err := checker.CheckResource(WithIdentity(context.Background(), "team-owner", ""), teamSearch, operation); err != nil {
			t.Errorf("creator CheckResource(search %s) error = %v, want nil", operation, err)
		}
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "invite-1", ""), teamSearch, OperationRead); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("invited user CheckResource(search read) error = %v, want permission denied", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "outsider", ""), teamSearch, OperationRead); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("outsider CheckResource(search read) error = %v, want permission denied", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), member.UserID, member.TenantID), ResourceRef{Kind: ResourceKindSearchApp, ID: "inactive-search"}, OperationRead); !errors.Is(err, ErrResourceNotFound) {
		t.Errorf("inactive search CheckResource(read) error = %v, want resource not found", err)
	}

	resources, err := (&databaseSource{db: db}).GetResources(context.Background(), []ResourceRef{teamSearch})
	if err != nil {
		t.Fatalf("load search authorization facts: %v", err)
	}
	if len(resources) != 1 {
		t.Fatalf("loaded %d search resources, want 1", len(resources))
	}
	if got := resources[0]; got.TenantID != "team-tenant" || got.CreatedBy != "team-owner" || got.OwnerUserID != "team-owner" {
		t.Errorf("search authorization facts = %+v, want tenant team-tenant and creator/owner team-owner", got)
	}

	readScope, err := checker.Scope(WithIdentity(context.Background(), member.UserID, member.TenantID), ScopeQuery{Kind: ResourceKindSearchApp, Operation: OperationRead})
	if err != nil {
		t.Fatalf("Scope(search read) error = %v", err)
	}
	if readScope.Mode != ScopeIDs || len(readScope.ResourceIDs) != 1 || readScope.ResourceIDs[0] != "member-search" {
		t.Fatalf("Scope(search read) = %+v, want only member-search", readScope)
	}
	runScope, err := checker.Scope(WithIdentity(context.Background(), member.UserID, member.TenantID), ScopeQuery{Kind: ResourceKindSearchApp, Operation: OperationRun})
	if err != nil {
		t.Fatalf("Scope(search run) error = %v", err)
	}
	if runScope.Mode != ScopeIDs || len(runScope.ResourceIDs) != 1 || runScope.ResourceIDs[0] != "member-search" {
		t.Fatalf("Scope(search run) = %+v, want only member-search", runScope)
	}
}

func TestDatabaseCheckerAuthorizesConnectorsAndSyncTasks(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.Connector{}, &entity.Connector2Kb{}, &entity.SyncLogs{}, &entity.Knowledgebase{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}

	valid := string(entity.StatusValid)
	invited := entity.TenantMembershipStatusInvited
	connectors := []entity.Connector{
		{ID: "personal-connector", UserID: "team-member", TenantID: "team-tenant", Name: "Personal", Source: "rest", InputType: "poll", Config: entity.ConnectorConfig{}, Status: "5"},
		{ID: "team-connector", UserID: "team-owner", TenantID: "team-tenant", Name: "Team", Source: "rest", InputType: "poll", Config: entity.ConnectorConfig{}, Status: "5"},
		{ID: "other-connector", UserID: "other-user", TenantID: "other-tenant", Name: "Other", Source: "rest", InputType: "poll", Config: entity.ConnectorConfig{}, Status: "5"},
	}
	for i := range connectors {
		if err := db.Create(&connectors[i]).Error; err != nil {
			t.Fatalf("create connector %q: %v", connectors[i].ID, err)
		}
	}
	links := []entity.Connector2Kb{
		{ID: "link-1", ConnectorID: "team-connector", KbID: "dataset-1", AutoParse: "1"},
	}
	for i := range links {
		if err := db.Create(&links[i]).Error; err != nil {
			t.Fatalf("create connector-dataset link: %v", err)
		}
	}
	dataset := entity.Knowledgebase{
		ID: "dataset-1", TenantID: "team-tenant", CreatedBy: "team-owner", Name: "Team dataset",
		EmbdID: "embedding", Permission: string(entity.TenantPermissionTeam), Status: &valid,
	}
	if err := db.Create(&dataset).Error; err != nil {
		t.Fatalf("create dataset: %v", err)
	}
	tasks := []entity.SyncLogs{
		{ID: "linked-task", ConnectorID: "team-connector", TaskType: "sync", Status: string(entity.TaskStatusFail), ErrorMsg: "failed", KbID: "dataset-1"},
		{ID: "completed-task", ConnectorID: "team-connector", TaskType: "sync", Status: string(entity.TaskStatusDone), ErrorMsg: "", KbID: "dataset-1"},
		{ID: "prune-task", ConnectorID: "team-connector", TaskType: "prune", Status: "3", ErrorMsg: "", KbID: "dataset-1"},
		{ID: "unlinked-task", ConnectorID: "team-connector", TaskType: "sync", Status: "3", ErrorMsg: "", KbID: "dataset-unlinked"},
	}
	for i := range tasks {
		if err := db.Create(&tasks[i]).Error; err != nil {
			t.Fatalf("create sync task %q: %v", tasks[i].ID, err)
		}
	}
	memberships := []entity.UserTenant{
		{ID: "member-link", UserID: "team-member", TenantID: "team-tenant", Role: string(RoleNormal), Status: &valid},
		{ID: "owner-link", UserID: "team-owner", TenantID: "team-tenant", Role: string(RoleOwner), Status: &valid},
		{ID: "invite-link", UserID: "invited-user", TenantID: "team-tenant", Status: &invited},
	}
	for i := range memberships {
		if err := db.Create(&memberships[i]).Error; err != nil {
			t.Fatalf("create membership %q: %v", memberships[i].ID, err)
		}
	}

	checker := newCommunityDatabaseChecker(db)
	member := permissionTestIdentity{UserID: "team-member"}
	teamConnector := ResourceRef{Kind: ResourceKindConnector, ID: "team-connector"}
	for _, operation := range []Operation{OperationRun, OperationUse} {
		if err := checker.CheckResource(WithIdentity(context.Background(), member.UserID, member.TenantID), teamConnector, operation); err != nil {
			t.Errorf("team member CheckResource(connector %s) error = %v, want nil", operation, err)
		}
	}
	for _, operation := range []Operation{OperationRead, OperationUpdate, OperationDelete} {
		if err := checker.CheckResource(WithIdentity(context.Background(), member.UserID, member.TenantID), teamConnector, operation); !errors.Is(err, ErrPermissionDenied) {
			t.Errorf("team member CheckResource(connector %s) error = %v, want permission denied", operation, err)
		}
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "invited-user", ""), teamConnector, OperationRead); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("invited user CheckResource(connector read) error = %v, want permission denied", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), "outsider", ""), teamConnector, OperationRead); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("outsider CheckResource(connector read) error = %v, want permission denied", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), member.UserID, member.TenantID), ResourceRef{Kind: ResourceKindConnector, ID: "personal-connector"}, OperationRead); err != nil {
		t.Errorf("connector owner CheckResource(read) error = %v, want nil", err)
	}

	linkedTask := ResourceRef{Kind: ResourceKindSyncTask, ID: "linked-task"}
	for _, operation := range []Operation{OperationRead, OperationRun} {
		if err := checker.CheckResource(WithIdentity(context.Background(), member.UserID, member.TenantID), linkedTask, operation); err != nil {
			t.Errorf("team member CheckResource(sync task %s) error = %v, want nil", operation, err)
		}
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), member.UserID, member.TenantID), linkedTask, OperationDelete); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("team member CheckResource(sync task delete) error = %v, want permission denied", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), member.UserID, member.TenantID), ResourceRef{Kind: ResourceKindSyncTask, ID: "unlinked-task"}, OperationRead); !errors.Is(err, ErrResourceNotFound) {
		t.Errorf("unlinked sync task CheckResource(read) error = %v, want resource not found", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), member.UserID, member.TenantID), ResourceRef{Kind: ResourceKindSyncTask, ID: "prune-task"}, OperationRun); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("team member CheckResource(prune task run) error = %v, want permission denied", err)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), member.UserID, member.TenantID), ResourceRef{Kind: ResourceKindSyncTask, ID: "completed-task"}, OperationRun); !errors.Is(err, ErrPermissionDenied) {
		t.Errorf("team member CheckResource(completed task run) error = %v, want permission denied", err)
	}

	connectorScope, err := checker.Scope(WithIdentity(context.Background(), member.UserID, member.TenantID), ScopeQuery{Kind: ResourceKindConnector, Operation: OperationRead})
	if err != nil {
		t.Fatalf("Scope(connectors) error = %v", err)
	}
	if connectorScope.Mode != ScopeIDs || len(connectorScope.ResourceIDs) != 1 || connectorScope.ResourceIDs[0] != "personal-connector" {
		t.Fatalf("Scope(connectors) = %+v, want personal connector only", connectorScope)
	}
	taskScope, err := checker.Scope(WithIdentity(context.Background(), member.UserID, member.TenantID), ScopeQuery{
		Kind: ResourceKindSyncTask, Parent: teamConnector, Operation: OperationRead,
	})
	if err != nil {
		t.Fatalf("Scope(sync tasks) error = %v", err)
	}
	if taskScope.Mode != ScopeIDs || len(taskScope.ResourceIDs) != 3 {
		t.Fatalf("Scope(sync tasks) = %+v, want linked sync and prune task logs", taskScope)
	}
	if _, err := checker.Scope(WithIdentity(context.Background(), member.UserID, member.TenantID), ScopeQuery{Kind: ResourceKindSyncTask, Operation: OperationRead}); !errors.Is(err, ErrInvalidPermission) {
		t.Errorf("Scope(sync tasks without connector) error = %v, want invalid permission", err)
	}
}

func TestDatabaseCheckerAuthorizesMCPServersAndSkillSpaces(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&entity.MCPServer{},
		&entity.SkillSpace{},
		&entity.File{},
		&entity.UserTenant{},
	); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}

	valid := string(entity.StatusValid)
	invited := entity.TenantMembershipStatusInvited
	memberships := []entity.UserTenant{
		{ID: "team-owner-membership", UserID: "team-owner", TenantID: "team-tenant", Role: string(RoleOwner), Status: &valid},
		{ID: "team-member-membership", UserID: "team-member", TenantID: "team-tenant", Role: string(RoleNormal), Status: &valid},
		{ID: "team-invite-membership", UserID: "team-invite", TenantID: "team-tenant", Status: &invited},
		{ID: "other-owner-membership", UserID: "other-owner", TenantID: "other-tenant", Role: string(RoleOwner), Status: &valid},
	}
	for i := range memberships {
		if err := db.Create(&memberships[i]).Error; err != nil {
			t.Fatalf("create membership %q: %v", memberships[i].ID, err)
		}
	}

	servers := []entity.MCPServer{
		{ID: "team-mcp", TenantID: "team-tenant", Name: "Team MCP", URL: "https://mcp.example", ServerType: "streamable-http", Headers: entity.JSONMap{"Authorization": "secret"}},
		{ID: "other-mcp", TenantID: "other-tenant", Name: "Other MCP", URL: "https://other.example", ServerType: "streamable-http"},
	}
	for i := range servers {
		if err := db.Create(&servers[i]).Error; err != nil {
			t.Fatalf("create MCP server %q: %v", servers[i].ID, err)
		}
	}

	folders := []entity.File{
		{ID: "active-folder", ParentID: "root", TenantID: "team-tenant", CreatedBy: "team-owner", Name: "active", Type: "folder", SourceType: "skill_space"},
		{ID: "deleting-folder", ParentID: "root", TenantID: "team-tenant", CreatedBy: "team-owner", Name: "deleting", Type: "folder", SourceType: "skill_space"},
		{ID: "deleted-folder", ParentID: "root", TenantID: "team-tenant", CreatedBy: "team-owner", Name: "deleted", Type: "folder", SourceType: "skill_space"},
		{ID: "wrong-type-file", ParentID: "root", TenantID: "team-tenant", CreatedBy: "team-owner", Name: "not-a-folder", Type: "file", SourceType: "skill_space"},
		{ID: "other-tenant-folder", ParentID: "root", TenantID: "other-tenant", CreatedBy: "other-owner", Name: "other", Type: "folder", SourceType: "skill_space"},
	}
	for i := range folders {
		if err := db.Create(&folders[i]).Error; err != nil {
			t.Fatalf("create folder %q: %v", folders[i].ID, err)
		}
	}
	spaces := []entity.SkillSpace{
		{ID: "active-space", TenantID: "team-tenant", Name: "Active", FolderID: "active-folder", Status: entity.SpaceStatusActive},
		{ID: "deleting-space", TenantID: "team-tenant", Name: "Deleting", FolderID: "deleting-folder", Status: entity.SpaceStatusDeleting},
		{ID: "deleted-space", TenantID: "team-tenant", Name: "Deleted", FolderID: "deleted-folder", Status: entity.SpaceStatusDeleted},
		{ID: "wrong-folder-type-space", TenantID: "team-tenant", Name: "Wrong type", FolderID: "wrong-type-file", Status: entity.SpaceStatusActive},
		{ID: "cross-tenant-folder-space", TenantID: "team-tenant", Name: "Cross tenant", FolderID: "other-tenant-folder", Status: entity.SpaceStatusActive},
		{ID: "missing-folder-space", TenantID: "team-tenant", Name: "Missing folder", FolderID: "missing-folder", Status: entity.SpaceStatusActive},
	}
	for i := range spaces {
		if err := db.Create(&spaces[i]).Error; err != nil {
			t.Fatalf("create skill space %q: %v", spaces[i].ID, err)
		}
	}

	checker := newCommunityDatabaseChecker(db)
	member := permissionTestIdentity{UserID: "team-member"}
	owner := permissionTestIdentity{UserID: "team-owner"}
	outsider := permissionTestIdentity{UserID: "outsider"}
	invite := permissionTestIdentity{UserID: "team-invite"}
	mcpRef := ResourceRef{Kind: ResourceKindMCPServer, ID: "team-mcp"}
	spaceRef := ResourceRef{Kind: ResourceKindSkillSpace, ID: "active-space"}
	for _, test := range []struct {
		name      string
		subject   permissionTestIdentity
		ref       ResourceRef
		operation Operation
		wantErr   error
	}{
		{name: "member cannot directly read MCP config", subject: member, ref: mcpRef, operation: OperationRead, wantErr: ErrPermissionDenied},
		{name: "member uses MCP server", subject: member, ref: mcpRef, operation: OperationUse},
		{name: "member cannot manage MCP server", subject: member, ref: mcpRef, operation: OperationUpdate, wantErr: ErrPermissionDenied},
		{name: "owner manages MCP server", subject: owner, ref: mcpRef, operation: OperationUpdate},
		{name: "outsider cannot use MCP server", subject: outsider, ref: mcpRef, operation: OperationUse, wantErr: ErrPermissionDenied},
		{name: "invite cannot use MCP server", subject: invite, ref: mcpRef, operation: OperationUse, wantErr: ErrPermissionDenied},
		{name: "member reads skill space", subject: member, ref: spaceRef, operation: OperationRead},
		{name: "member uses skill space", subject: member, ref: spaceRef, operation: OperationUse},
		{name: "member cannot manage skill space", subject: member, ref: spaceRef, operation: OperationUpdate, wantErr: ErrPermissionDenied},
		{name: "owner manages skill space", subject: owner, ref: spaceRef, operation: OperationDelete},
		{name: "outsider cannot use skill space", subject: outsider, ref: spaceRef, operation: OperationUse, wantErr: ErrPermissionDenied},
		{name: "invite cannot use skill space", subject: invite, ref: spaceRef, operation: OperationUse, wantErr: ErrPermissionDenied},
		{name: "deleting skill space remains addressable", subject: member, ref: ResourceRef{Kind: ResourceKindSkillSpace, ID: "deleting-space"}, operation: OperationRead},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := checker.CheckResource(WithIdentity(context.Background(), test.subject.UserID, test.subject.TenantID), test.ref, test.operation)
			if test.wantErr == nil && err != nil {
				t.Fatalf("CheckResource error = %v, want nil", err)
			}
			if test.wantErr != nil && !errors.Is(err, test.wantErr) {
				t.Fatalf("CheckResource error = %v, want %v", err, test.wantErr)
			}
		})
	}

	for _, id := range []string{"deleted-space", "wrong-folder-type-space", "cross-tenant-folder-space", "missing-folder-space"} {
		ref := ResourceRef{Kind: ResourceKindSkillSpace, ID: id}
		if err := checker.CheckResource(WithIdentity(context.Background(), member.UserID, member.TenantID), ref, OperationRead); !errors.Is(err, ErrResourceNotFound) {
			t.Errorf("CheckResource(%q) error = %v, want resource not found", id, err)
		}
	}

	resources, err := (&databaseSource{db: db}).GetResources(context.Background(), []ResourceRef{mcpRef, spaceRef})
	if err != nil {
		t.Fatalf("load integration authorization facts: %v", err)
	}
	if len(resources) != 2 {
		t.Fatalf("loaded %d integration resources, want 2", len(resources))
	}
	for _, resource := range resources {
		if resource.TenantID != "team-tenant" || resource.OwnerUserID != "team-owner" {
			t.Errorf("resource %v facts = tenant %q, owner %q; want team tenant/owner", resource.Ref, resource.TenantID, resource.OwnerUserID)
		}
	}

	for _, kind := range []ResourceKind{ResourceKindMCPServer, ResourceKindSkillSpace} {
		t.Run("scope "+string(kind), func(t *testing.T) {
			scope, err := checker.Scope(WithIdentity(context.Background(), member.UserID, member.TenantID), ScopeQuery{Kind: kind, Operation: OperationRead})
			if err != nil {
				t.Fatalf("Scope(%s) error = %v", kind, err)
			}
			want := []string{}
			if kind == ResourceKindSkillSpace {
				want = []string{"active-space"}
			}
			if len(want) == 0 {
				if scope.Mode != ScopeNone || len(scope.ResourceIDs) != 0 {
					t.Fatalf("Scope(%s) = %+v, want no visible resources", kind, scope)
				}
				return
			}
			if scope.Mode != ScopeIDs || len(scope.ResourceIDs) != len(want) || scope.ResourceIDs[0] != want[0] {
				t.Fatalf("Scope(%s) = %+v, want IDs %v", kind, scope, want)
			}
		})
		if _, err := checker.Scope(WithIdentity(context.Background(), member.UserID, member.TenantID), ScopeQuery{
			Kind: kind, Parent: ResourceRef{Kind: ResourceKindCanvas, ID: "unexpected-parent"}, Operation: OperationRead,
		}); !errors.Is(err, ErrInvalidPermission) {
			t.Errorf("Scope(%s with parent) error = %v, want invalid permission", kind, err)
		}
	}
}

func TestModelInstanceUseScopeMatchesTenantMemberAccess(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&entity.TenantModelProvider{},
		&entity.TenantModelInstance{},
		&entity.TenantModel{},
		&entity.UserTenant{},
	); err != nil {
		t.Fatalf("migrate model permission tables: %v", err)
	}

	valid := string(entity.StatusValid)
	memberships := []entity.UserTenant{
		{ID: "owner-membership", UserID: "owner", TenantID: "tenant-1", Role: string(RoleOwner), Status: &valid},
		{ID: "member-membership", UserID: "member", TenantID: "tenant-1", Role: string(RoleNormal), Status: &valid},
	}
	for i := range memberships {
		if err := db.Create(&memberships[i]).Error; err != nil {
			t.Fatalf("create membership %q: %v", memberships[i].ID, err)
		}
	}
	provider := entity.TenantModelProvider{ID: "provider-1", UserID: "owner", TenantID: "tenant-1", ProviderName: "test"}
	instance := entity.TenantModelInstance{ID: "instance-1", ProviderID: provider.ID, InstanceName: "default", APIKey: "{}"}
	model := entity.TenantModel{ID: "model-1", ProviderID: provider.ID, InstanceID: instance.ID, ModelName: "test-model", Status: "active"}
	for _, row := range []any{&provider, &instance, &model} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("create model permission fixture: %v", err)
		}
	}

	ctx := WithIdentity(context.Background(), "member", "tenant-1")
	checker := newCommunityDatabaseChecker(db)
	for _, test := range []struct {
		name      string
		kind      ResourceKind
		id        string
		operation Operation
		wantErr   error
	}{
		{name: "provider read", kind: ResourceKindModelProvider, id: provider.ID, operation: OperationRead},
		{name: "instance use", kind: ResourceKindModelInstance, id: instance.ID, operation: OperationUse},
		{name: "model use", kind: ResourceKindModel, id: model.ID, operation: OperationUse},
		{name: "instance config remains private", kind: ResourceKindModelInstance, id: instance.ID, operation: OperationRead, wantErr: ErrPermissionDenied},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := checker.CheckResource(ctx, ResourceRef{Kind: test.kind, ID: test.id}, test.operation)
			if test.wantErr == nil && err != nil {
				t.Fatalf("CheckResource() error = %v, want nil", err)
			}
			if test.wantErr != nil && !errors.Is(err, test.wantErr) {
				t.Fatalf("CheckResource() error = %v, want %v", err, test.wantErr)
			}
		})
	}

	instanceScope, err := checker.QueryScope(ctx, ScopeQuery{Kind: ResourceKindModelInstance, Operation: OperationUse})
	if err != nil {
		t.Fatalf("model instance use query scope: %v", err)
	}
	var instanceIDs []string
	if err := instanceScope.Apply(db.Model(&entity.TenantModelInstance{})).Pluck("id", &instanceIDs).Error; err != nil {
		t.Fatalf("list usable instances: %v", err)
	}
	if len(instanceIDs) != 1 || instanceIDs[0] != instance.ID {
		t.Fatalf("usable instances = %v, want [%s]", instanceIDs, instance.ID)
	}
}
