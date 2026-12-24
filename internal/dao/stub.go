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

package dao

import (
	"context"

	"ragflow/internal/entity"

	"gorm.io/gorm"
)

// restoredParseMarkerExists answers false: the community edition keeps no chunk
// history, so a restored document with no chunks has no parse marker to read.
const restoredParseMarkerExists = "1 = 0"

func mysqlColumnPolicyEE(table, column string) (kind, defaultValue string) { return "", "" }

// legacyColumnDefaultsEE is empty in the community edition: the billing tables
// it repairs do not exist here.
func legacyColumnDefaultsEE() []legacyColumnDefault { return nil }

// mysqlFollowStoredNullabilityEE is empty in the community edition; the
// enterprise-only group tables it covers do not exist here.
var mysqlFollowStoredNullabilityEE = map[string]bool{}

// tenantDAOTestExtraModels adds no tables beyond the community schema.
func tenantDAOTestExtraModels() []interface{} { return nil }

// permissionDataModelsEE returns no additional entities in the community
// edition.
func permissionDataModelsEE() []interface{} { return nil }

// billingDataModelsEE returns no billing tables in the community edition.
func billingDataModelsEE() []interface{} { return nil }

// chunkVersionDataModelsEE returns no chunk history table in the community
// edition.
func chunkVersionDataModelsEE() []interface{} { return nil }

// chunkVersionRuntimeModelsEE returns no chunk history table in the community
// edition: it keeps no per-chunk edit history.
func chunkVersionRuntimeModelsEE() []interface{} { return nil }

// datasetVersionDataModelsEE returns no dataset history table in the community
// edition.
func datasetVersionDataModelsEE() []interface{} { return nil }

// datasetVersionRuntimeModelsEE returns no dataset history table in the
// community edition: it keeps no dataset versions.
func datasetVersionRuntimeModelsEE() []interface{} { return nil }

// intentDataModelsEE returns no write-intent tables in the community edition:
// this build opens no intent, so there is nothing for a sweep to repair and no
// table to keep.
func intentDataModelsEE() []interface{} { return nil }

// permissionRuntimeModelsEE adds no runtime authorization tables in OSS.
func permissionRuntimeModelsEE() []interface{} { return nil }

// migrateBillingSchemaEE is a no-op in the community edition.
func migrateBillingSchemaEE(ctx context.Context, db *gorm.DB) error { return nil }

// migratePermissionDataEE is a no-op in the community edition.
func migratePermissionDataEE(ctx context.Context, db *gorm.DB) error { return nil }

// migrateSuperuserModelProviderScope is a no-op in the community edition:
// providers there are always user-scoped, so there is nothing to clear.
func migrateSuperuserModelProviderScope(ctx context.Context, db *gorm.DB) error { return nil }

// initializeTenantDefaultRoleEE is a no-op in the community edition.
func initializeTenantDefaultRoleEE(ctx context.Context, db *gorm.DB, tenant *entity.Tenant) error {
	return nil
}

// TenantModelGroupDAO owns the enterprise model groups. The community edition
// has none.
type TenantModelGroupDAO struct{}

// NewTenantModelGroupDAO creates the model group DAO.
func NewTenantModelGroupDAO() *TenantModelGroupDAO { return &TenantModelGroupDAO{} }

// TenantModelGroupMapDAO owns the model-to-group mappings.
type TenantModelGroupMapDAO struct{}

// NewTenantModelGroupMapDAO creates the model group mapping DAO.
func NewTenantModelGroupMapDAO() *TenantModelGroupMapDAO { return &TenantModelGroupMapDAO{} }

// BillingProductDAO owns the billing product catalogue, which the community
// edition does not have.
type BillingProductDAO struct{}

// NewBillingProductDAO creates the billing product DAO.
func NewBillingProductDAO() *BillingProductDAO { return &BillingProductDAO{} }

// BillingSubscriptionDAO owns tenant subscriptions, which the community
// edition does not have.
type BillingSubscriptionDAO struct{}

// NewBillingSubscriptionDAO creates the billing subscription DAO.
func NewBillingSubscriptionDAO() *BillingSubscriptionDAO { return &BillingSubscriptionDAO{} }

// fileCommitDataModelsEE returns no models in the community edition: the
// workspace commit tables back wiki page history, which is enterprise-only.
func fileCommitDataModelsEE() []interface{} {
	return nil
}

func migrateConnectorIdentityBindings(context.Context, *gorm.DB) error      { return nil }
func connectorIdentityBindingsNeedMigration(context.Context, *gorm.DB) bool { return false }

// MarkGroupMemberInactive is unsupported in the community edition: model
// groups are enterprise-only, so a gp- reference never resolves and shared
// callers never reach the failover flip. It reports false — nothing was
// retired.
func MarkGroupMemberInactive(_ context.Context, _ *gorm.DB, _, _, _ string, _ entity.ModelType) (bool, error) {
	return false, nil
}
