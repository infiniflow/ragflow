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
	"fmt"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

func CreateUser(ctx context.Context, db *gorm.DB, user *entity.User, tenant *entity.Tenant, userTenant *entity.UserTenant, rootFile *entity.File, tenantDAO *dao.TenantDAO, afterCreate func(*gorm.DB) error) (*entity.User, error) {
	user.Email = common.NormalizeEmail(user.Email)
	txErr := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(user).Error; err != nil {
			return fmt.Errorf("failed to create user: %w", err)
		}
		if err := tenantDAO.CreateInTx(ctx, tx, tenant); err != nil {
			return fmt.Errorf("failed to create tenant: %w", err)
		}
		if err := tx.Create(userTenant).Error; err != nil {
			return fmt.Errorf("failed to create user tenant relation: %w", err)
		}
		if rootFile.UserID == "" {
			rootFile.UserID = user.ID
		}
		if err := tx.Create(rootFile).Error; err != nil {
			return fmt.Errorf("failed to create root folder: %w", err)
		}
		if afterCreate != nil {
			return afterCreate(tx)
		}
		return nil
	})

	if txErr != nil {
		return nil, fmt.Errorf("failed to create transaction: %w", txErr)
	}

	return user, nil
}
