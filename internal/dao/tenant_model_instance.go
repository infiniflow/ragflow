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

package dao

import (
	"context"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/entity"
)

// TenantModelInstanceDAO tenant model instance data access object
type TenantModelInstanceDAO struct{}

// TenantModelInstanceSummary contains the fields needed by model list views.
type TenantModelInstanceSummary struct {
	ID           string
	InstanceName string
	ProviderID   string
	Status       string
}

// NewTenantModelInstanceDAO create tenant model instance DAO
func NewTenantModelInstanceDAO() *TenantModelInstanceDAO {
	return &TenantModelInstanceDAO{}
}

func (dao *TenantModelInstanceDAO) Create(ctx context.Context, db *gorm.DB, instance *entity.TenantModelInstance) error {
	return db.WithContext(ctx).Create(instance).Error
}

func (dao *TenantModelInstanceDAO) GetAllInstancesByProviderID(ctx context.Context, db *gorm.DB, providerID string) ([]*entity.TenantModelInstance, error) {
	var instances []*entity.TenantModelInstance
	// Sort newest instance first by create_time desc so the list follows
	// creation order instead of the random-token primary key order.
	err := db.WithContext(ctx).Where("provider_id = ?", providerID).Order("create_time DESC").Find(&instances).Error
	if err != nil {
		return nil, err
	}
	return instances, nil
}

// ListInstancesByProviderID loads instances without the api_key column, so
// listing works even when a stored key cannot be decrypted with the
// currently configured connector key.
func (dao *TenantModelInstanceDAO) ListInstancesByProviderID(ctx context.Context, db *gorm.DB, providerID string) ([]*entity.TenantModelInstance, error) {
	var instances []*entity.TenantModelInstance
	err := db.WithContext(ctx).Select("id", "instance_name", "provider_id", "status", "extra").Where("provider_id = ?", providerID).Order("create_time DESC").Find(&instances).Error
	if err != nil {
		return nil, err
	}
	return instances, nil
}

// ListInstanceIDsByProviderID returns only instance IDs for a provider.
func (dao *TenantModelInstanceDAO) ListInstanceIDsByProviderID(ctx context.Context, db *gorm.DB, providerID string) ([]string, error) {
	var ids []string
	err := db.WithContext(ctx).Model(&entity.TenantModelInstance{}).Where("provider_id = ?", providerID).Pluck("id", &ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// GetByIDWithoutSecret loads one instance by primary key without api_key.
func (dao *TenantModelInstanceDAO) GetByIDWithoutSecret(ctx context.Context, db *gorm.DB, id string) (*entity.TenantModelInstance, error) {
	var instance entity.TenantModelInstance
	err := db.WithContext(ctx).Select("id", "instance_name", "provider_id", "status", "extra").Take(&instance, "id = ?", id).Error
	if err != nil {
		return nil, err
	}
	return &instance, nil
}

// GetByProviderIDAndInstanceNameWithoutSecret loads one instance without api_key.
func (dao *TenantModelInstanceDAO) GetByProviderIDAndInstanceNameWithoutSecret(ctx context.Context, db *gorm.DB, providerID, instanceName string) (*entity.TenantModelInstance, error) {
	var instance entity.TenantModelInstance
	err := db.WithContext(ctx).Select("id", "instance_name", "provider_id", "status", "extra").Where("provider_id = ? AND instance_name = ?", providerID, instanceName).First(&instance).Error
	if err != nil {
		return nil, err
	}
	return &instance, nil
}

// ListSummariesByProviderIDs loads only non-secret instance fields used by model lists.
func (dao *TenantModelInstanceDAO) ListSummariesByProviderIDs(ctx context.Context, db *gorm.DB, providerIDs []string) ([]*TenantModelInstanceSummary, error) {
	instances := make([]*TenantModelInstanceSummary, 0)
	if len(providerIDs) == 0 {
		return instances, nil
	}
	err := db.WithContext(ctx).Model(&entity.TenantModelInstance{}).
		Select("id", "instance_name", "provider_id", "status").
		Where("provider_id IN ?", providerIDs).
		Find(&instances).Error
	return instances, err
}

// ListProviderIDsWithInstances returns provider IDs that have at least one instance.
func (dao *TenantModelInstanceDAO) ListProviderIDsWithInstances(ctx context.Context, db *gorm.DB, providerIDs []string) ([]string, error) {
	instances := make([]string, 0)
	if len(providerIDs) == 0 {
		return instances, nil
	}
	err := db.WithContext(ctx).Model(&entity.TenantModelInstance{}).
		Distinct("provider_id").
		Where("provider_id IN ?", providerIDs).
		Pluck("provider_id", &instances).Error
	return instances, err
}

func (dao *TenantModelInstanceDAO) GetInstanceByApiKey(ctx context.Context, db *gorm.DB, apiKey, providerID string) (*entity.TenantModelInstance, error) {
	var instances []entity.TenantModelInstance
	if err := db.WithContext(ctx).Where("provider_id = ?", providerID).Find(&instances).Error; err != nil {
		return nil, err
	}
	for i := range instances {
		if string(instances[i].APIKey) == apiKey {
			return &instances[i], nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (dao *TenantModelInstanceDAO) GetByProviderIDAndInstanceName(ctx context.Context, db *gorm.DB, providerID, instanceName string) (*entity.TenantModelInstance, error) {
	var instance entity.TenantModelInstance
	err := db.WithContext(ctx).Where("provider_id = ? AND instance_name = ?", providerID, instanceName).First(&instance).Error
	if err != nil {
		return nil, err
	}
	return &instance, nil
}

// GetByID get tenant model instance by primary key (id)
func (dao *TenantModelInstanceDAO) GetByID(ctx context.Context, db *gorm.DB, id string) (*entity.TenantModelInstance, error) {
	var instance entity.TenantModelInstance
	err := db.WithContext(ctx).Take(&instance, "id = ?", id).Error
	if err != nil {
		return nil, err
	}
	return &instance, nil
}

// UpdateByID updates a tenant model instance by primary key.
func (dao *TenantModelInstanceDAO) UpdateByID(ctx context.Context, db *gorm.DB, id string, updates map[string]interface{}) error {
	if v, ok := updates["api_key"].(string); ok {
		updates["api_key"] = common.EncryptedString(v)
	}
	return db.WithContext(ctx).Model(&entity.TenantModelInstance{}).Where("id = ?", id).Updates(updates).Error
}

// DeleteByIDs deletes all instances whose id is in the given list.
func (dao *TenantModelInstanceDAO) DeleteByIDs(ctx context.Context, db *gorm.DB, ids []string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	result := db.WithContext(ctx).Unscoped().Where("id IN ?", ids).Delete(&entity.TenantModelInstance{})
	return result.RowsAffected, result.Error
}

// DeleteByProviderID deletes all instances for the given provider.
func (dao *TenantModelInstanceDAO) DeleteByProviderID(ctx context.Context, db *gorm.DB, providerID string) (int64, error) {
	result := db.WithContext(ctx).Unscoped().Where("provider_id = ?", providerID).Delete(&entity.TenantModelInstance{})
	return result.RowsAffected, result.Error
}
