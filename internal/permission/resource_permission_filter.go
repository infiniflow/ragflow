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

	"gorm.io/gorm"
)

// ResourcePermissionFilterCount is the count for one effective permission
// level in a resource filter catalog.
type ResourcePermissionFilterCount struct {
	ID    string
	Count int64
}

// CountResourcePermissionFilters evaluates read, write, manage, and owner
// scopes in display order, retaining zero-count options for stable catalogs.
func CountResourcePermissionFilters(
	ctx context.Context,
	query ScopeQuery,
	resolveScope func(context.Context, ScopeQuery) (QueryScope, error),
	baseQuery *gorm.DB,
) ([]ResourcePermissionFilterCount, error) {
	if baseQuery == nil {
		return nil, ErrInvalidPermission
	}
	return countResourcePermissionFilters(ctx, query, resolveScope, func(scope QueryScope) (int64, error) {
		var count int64
		err := scope.Apply(baseQuery.WithContext(ctx).Session(&gorm.Session{})).Count(&count).Error
		return count, err
	})
}

// CountResourcePermissionFiltersWithCounter is for resources whose count needs
// service-specific filters or DAO query behavior that cannot be represented by
// a GORM base query.
func CountResourcePermissionFiltersWithCounter(
	ctx context.Context,
	query ScopeQuery,
	resolveScope func(context.Context, ScopeQuery) (QueryScope, error),
	count func(QueryScope) (int64, error),
) ([]ResourcePermissionFilterCount, error) {
	return countResourcePermissionFilters(ctx, query, resolveScope, count)
}

func countResourcePermissionFilters(
	ctx context.Context,
	query ScopeQuery,
	resolveScope func(context.Context, ScopeQuery) (QueryScope, error),
	count func(QueryScope) (int64, error),
) ([]ResourcePermissionFilterCount, error) {
	if resolveScope == nil || count == nil {
		return nil, ErrInvalidPermission
	}
	options := []struct {
		id         string
		permission int32
	}{
		{"read", ResourcePermissionRead},
		{"write", ResourcePermissionWrite},
		{"manage", ResourcePermissionManage},
		{"owner", ResourcePermissionOwner},
	}

	filters := make([]ResourcePermissionFilterCount, 0, len(options))
	for _, option := range options {
		filterQuery := query
		filterQuery.PermissionFilter = option.permission
		scope, err := resolveScope(ctx, filterQuery)
		if err != nil {
			return nil, err
		}
		value, err := count(scope)
		if err != nil {
			return nil, err
		}
		filters = append(filters, ResourcePermissionFilterCount{ID: option.id, Count: value})
	}
	return filters, nil
}
