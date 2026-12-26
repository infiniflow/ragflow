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

package transaction

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

// CreateTenantModelInstance inserts a provider instance after checking that its
// name is unused for the provider. Callers pass their active transaction so the
// check and insert are atomic together with the rest of the caller's writes.
func CreateTenantModelInstance(ctx context.Context, tx *gorm.DB, instances *dao.TenantModelInstanceDAO, instance *entity.TenantModelInstance) error {
	if _, err := instances.GetByProviderIDAndInstanceName(ctx, tx, instance.ProviderID, instance.InstanceName); err == nil {
		return fmt.Errorf("instance %s already exists", instance.InstanceName)
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return instances.Create(ctx, tx, instance)
}
