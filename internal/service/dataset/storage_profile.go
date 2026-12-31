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

package dataset

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/server"
	"ragflow/internal/service"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func requestedResourceGroup(resourceGroup, storageProfile *string) (*string, error) {
	if resourceGroup == nil && storageProfile == nil {
		return nil, nil
	}
	group := ""
	if resourceGroup != nil {
		group = strings.TrimSpace(*resourceGroup)
	}
	profile := ""
	if storageProfile != nil {
		profile = strings.TrimSpace(*storageProfile)
	}
	if resourceGroup != nil && storageProfile != nil && !strings.EqualFold(group, profile) {
		return nil, fmt.Errorf("resource_group and storage_profile must match")
	}
	value := group
	if resourceGroup == nil {
		value = profile
	}
	normalized, err := normalizeStorageProfile(value)
	if err != nil {
		return nil, err
	}
	return &normalized, nil
}

func lockDatasetForCleanup(tx *gorm.DB, datasetID string) (entity.Knowledgebase, error) {
	var lockedKB entity.Knowledgebase
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("id", "tenant_id", "name", "storage_profile").
		Where("id = ?", datasetID).
		First(&lockedKB).Error; err != nil {
		return lockedKB, fmt.Errorf("lock dataset %s: %w", datasetID, err)
	}
	return lockedKB, nil
}

func lockDatasetCleanupSnapshot(ctx context.Context, tx *gorm.DB, datasetID string) (entity.Knowledgebase, []entity.Document, error) {
	var lockedKB entity.Knowledgebase
	if err := prepareDatasetDeletionTx(ctx, tx, datasetID); err != nil {
		return lockedKB, nil, err
	}
	lockedKB, err := lockDatasetForCleanup(tx, datasetID)
	if err != nil {
		return lockedKB, nil, err
	}
	// Match the run-identity paths: lock documents before ingestion tasks.
	// Project only the columns the external cleanup needs.
	var documents []entity.Document
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("id", "name", "location").Where("kb_id = ?", datasetID).Order("id").Find(&documents).Error; err != nil {
		return lockedKB, nil, fmt.Errorf("lock documents for dataset %s: %w", datasetID, err)
	}
	return lockedKB, documents, nil
}

func (d *DatasetService) prepareCreatedDatasetIdentity(ctx context.Context, name, tenantID string, req *service.CreateDatasetRequest) (string, string, common.ErrorCode, error) {
	dedupedName, err := d.dedupeDatasetName(ctx, name, tenantID)
	if err != nil {
		return "", "", common.CodeServerError, err
	}
	storageProfile, err := datasetStorageProfile(req.ResourceGroup, req.StorageProfile)
	if err != nil {
		return "", "", common.CodeDataError, err
	}
	return dedupedName, storageProfile, common.CodeSuccess, nil
}

func datasetStorageProfile(resourceGroup, storageProfile *string) (string, error) {
	requested, err := requestedResourceGroup(resourceGroup, storageProfile)
	if err != nil || requested == nil {
		return "", err
	}
	return *requested, nil
}

func applyLanguageAndResourceGroup(req service.UpdateDatasetRequest, kb *entity.Knowledgebase, updates map[string]interface{}) error {
	if req.Language != nil {
		language, err := normalizeDatasetLanguage(*req.Language)
		if err != nil {
			return err
		}
		updates["language"] = language
	}
	return applyRequestedResourceGroup(req, kb, updates)
}

func lockedDatasetUpdates(tx *gorm.DB, datasetID string, lockedKB entity.Knowledgebase, simpleUpdates map[string]interface{}) (map[string]interface{}, error) {
	updates := make(map[string]interface{}, len(simpleUpdates)+6)
	for key, value := range simpleUpdates {
		updates[key] = value
	}
	if err := rejectResourceGroupChange(tx, datasetID, lockedKB, updates); err != nil {
		return nil, err
	}
	return updates, nil
}

func applyRequestedResourceGroup(req service.UpdateDatasetRequest, kb *entity.Knowledgebase, updates map[string]interface{}) error {
	requested, err := requestedResourceGroup(req.ResourceGroup, req.StorageProfile)
	if err != nil || requested == nil {
		return err
	}
	if *requested != kb.StorageProfile && kb.DocNum > 0 {
		return errResourceGroupLocked
	}
	updates["storage_profile"] = *requested
	return nil
}

var errResourceGroupLocked = errors.New("resource_group cannot change after documents exist")

func resourceGroupChangeCode(err error) common.ErrorCode {
	if errors.Is(err, errResourceGroupLocked) {
		return common.CodeDataError
	}
	return common.CodeServerError
}

func rejectResourceGroupChange(tx *gorm.DB, datasetID string, lockedKB entity.Knowledgebase, updates map[string]interface{}) error {
	profileValue, ok := updates["storage_profile"].(string)
	if !ok || profileValue == lockedKB.StorageProfile {
		return nil
	}
	var documentCount int64
	if err := tx.Model(&entity.Document{}).Where("kb_id = ?", datasetID).Count(&documentCount).Error; err != nil {
		return fmt.Errorf("database operation failed: %w", err)
	}
	if lockedKB.DocNum > 0 || documentCount > 0 {
		return errResourceGroupLocked
	}
	return nil
}

func normalizeStorageProfile(value string) (string, error) {
	profile := strings.ToLower(strings.TrimSpace(value))
	if profile == "" {
		return "", nil
	}
	if len(profile) > 64 {
		return "", fmt.Errorf("resource_group exceeds 64 characters")
	}
	cfg := server.GetConfig()
	if cfg == nil || !cfg.HasResourceGroup(profile) {
		return "", fmt.Errorf("unknown resource_group %q", profile)
	}
	return profile, nil
}
