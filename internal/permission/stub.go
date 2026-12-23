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

//go:build !ee

package permission

import (
	"context"

	"ragflow/internal/entity"

	"gorm.io/gorm"
)

// newPolicyEE reports that the OSS build has no enterprise policy: the caller
// falls back to communityPolicy.
func newPolicyEE(Source) (policy, bool) { return nil, false }

// tenantRoleMembershipEnabled reports whether tenant roles are stored as
// numeric IDs. The OSS build only stores the built-in roles.
func tenantRoleMembershipEnabled(db *gorm.DB) bool { return false }

// isTenantRoleID reports whether roleValue names an enterprise tenant role.
// The OSS build has none.
func isTenantRoleID(ctx context.Context, db *gorm.DB, tenantID, roleValue string) (bool, error) {
	return false, nil
}

// WithRequestCache keeps the shared search call site edition-independent.
func WithRequestCache(ctx context.Context) context.Context { return ctx }

// WithoutRequestCache keeps mutation authorization independent of earlier reads.
func WithoutRequestCache(ctx context.Context) context.Context { return ctx }

// ResourcePermissionFilterEnabled reports whether resource permission-bit filtering is available.
func ResourcePermissionFilterEnabled() bool { return false }

func CheckDatasetFileAccess(context.Context, *gorm.DB, *entity.File) error { return nil }

func ApplyDatasetAvailability(_ context.Context, _, query *gorm.DB, _ string) *gorm.DB {
	return query
}

func ApplyDatasetFileAvailability(_ context.Context, _, query *gorm.DB) *gorm.DB {
	return query
}

// CheckModelGroupUse keeps the model-group call site edition-independent.
// Model groups are unsupported in OSS, so the group resolver returns its
// usual unsupported-reference error after this no-op.
func CheckModelGroupUse(context.Context, *gorm.DB, string, entity.ModelType) error { return nil }

// NewBotExecutionContext keeps independent execution boundaries edition-neutral.
func NewBotExecutionContext(ctx context.Context) context.Context { return ctx }

// AdmitBotExecution leaves ordinary community authorization unchanged.
func AdmitBotExecution(ctx context.Context, _ *gorm.DB, _ ResourceRef) (context.Context, error) {
	return ctx, nil
}

// DeleteBotExecutionAccess has no persisted community state to remove.
func DeleteBotExecutionAccess(context.Context, *gorm.DB, ResourceRef) error { return nil }
