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

package component

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

func authorizeResolvedAgentModelUse(_ context.Context, _ *gorm.DB, tenantID string, ref permission.ResourceRef, provider *entity.TenantModelProvider, _ *entity.TenantModelInstance, _ *entity.TenantModel) error {
	if provider.TenantID == tenantID {
		return nil
	}
	if ref.Kind == permission.ResourceKindModelInstance {
		return fmt.Errorf("tenant %s has no access to model instance id %s", tenantID, ref.ID)
	}
	return fmt.Errorf("tenant %s has no access to model id %s", tenantID, ref.ID)
}

func authorizeAgentModelGroupUse(context.Context, *gorm.DB, string, string, entity.ModelType) error {
	return nil
}
