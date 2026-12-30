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
)

func TestCountResourcePermissionFiltersUsesStableOrderAndKeepsZeroCounts(t *testing.T) {
	query := ScopeQuery{Kind: ResourceKindDocument, Operation: OperationRead, PermissionFilter: ResourcePermissionOwner}
	var resolved []int32
	nextCount := int64(0)
	filters, err := CountResourcePermissionFilters(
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
