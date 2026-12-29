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

package handler

import (
	"context"
	"errors"
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

// TestCheckDatasetsReadableBatchFailureKeepsFirstError is the RED test for #3:
// when the shared batch load fails, the helper must fall back to ordered
// single-resource checks so the first request-order error wins, rather than
// letting a later dataset's invalid-permission error reach the response.
func TestCheckDatasetsReadableBatchFailureKeepsFirstError(t *testing.T) {
	db := setupHandlerAccessDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	// tenant-2 has no active owner, so a batch load containing its dataset
	// fails with ErrInvalidPermission.
	db.Create(&entity.Tenant{ID: "tenant-2"})
	db.Create(&entity.Knowledgebase{
		ID: "ds-bad-tenant", TenantID: "tenant-2", Name: "bad", EmbdID: "embd-1",
		CreatedBy: "owner-2", Permission: string(entity.TenantPermissionTeam),
		Status: sptr(string(entity.StatusValid)),
	})
	ctx := permission.WithIdentity(context.Background(), "user-1", "tenant-1")
	// ds-missing is first in request order and does not exist.
	err := checkDatasetsReadable(ctx, db, []string{"ds-missing", "ds-bad-tenant"})
	if !errors.Is(err, permission.ErrResourceNotFound) {
		t.Fatalf("err = %v, want ErrResourceNotFound from the first (missing) dataset", err)
	}
}

// TestPermissionCheckResourcesChecksAllOmitted is adversarial at the shared
// helper used by the production path: the batch omits two datasets, and the
// first omitted one becomes readable at single-check time. The helper must
// still examine the second omitted dataset and return its denial.
func TestPermissionCheckResourcesChecksAllOmitted(t *testing.T) {
	refs := []permission.ResourceRef{
		{Kind: permission.ResourceKindDataset, ID: "ds-a"},
		{Kind: permission.ResourceKindDataset, ID: "ds-b"},
		{Kind: permission.ResourceKindDataset, ID: "ds-c"},
	}
	checker := &fullFlowFakeChecker{
		// Batch answers only ds-c; ds-a and ds-b are omitted.
		accessible: []permission.ResourceRef{refs[2]},
		errByID: map[string]error{
			"ds-a": nil, // became readable at single-check time
			"ds-b": permission.ErrPermissionDenied,
		},
	}
	err := permission.CheckResources(context.Background(), checker, refs, permission.OperationRead)
	if !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("err = %v, want ErrPermissionDenied from the later omitted dataset", err)
	}
}

type fullFlowFakeChecker struct {
	accessible []permission.ResourceRef
	errByID    map[string]error
	calls      []string
}

func (f *fullFlowFakeChecker) FilterResources(ctx context.Context, resources []permission.ResourceRef, op permission.Operation) ([]permission.ResourceRef, error) {
	return f.accessible, nil
}
func (f *fullFlowFakeChecker) CheckResource(ctx context.Context, ref permission.ResourceRef, op permission.Operation) error {
	f.calls = append(f.calls, ref.ID)
	return f.errByID[ref.ID]
}
