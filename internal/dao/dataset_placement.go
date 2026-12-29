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
	"errors"
	"fmt"
	"strings"

	"ragflow/internal/entity"
	"ragflow/internal/server"

	"gorm.io/gorm"
)

// LookupDatasetPlacement returns the configured resource group stored for
// datasetID. An empty result means the default placement. A missing database,
// an empty id, or a missing row also returns empty. An unknown group is an error.
func LookupDatasetPlacement(ctx context.Context, datasetID string) (string, error) {
	if DB == nil || strings.TrimSpace(datasetID) == "" {
		return "", nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var profile string
	err := DB.WithContext(ctx).
		Model(&entity.Knowledgebase{}).
		Select("storage_profile").
		Where("id = ?", datasetID).
		Limit(1).
		Scan(&profile).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	return configuredDatasetPlacement(profile)
}

// LookupDatasetPlacements returns the configured resource group of each dataset
// that exists. Datasets with no stored group are omitted.
func LookupDatasetPlacements(ctx context.Context, datasetIDs []string) (map[string]string, error) {
	out := make(map[string]string, len(datasetIDs))
	if DB == nil || len(datasetIDs) == 0 {
		return out, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var rows []entity.Knowledgebase
	if err := DB.WithContext(ctx).
		Model(&entity.Knowledgebase{}).
		Select("id", "storage_profile").
		Where("id IN ?", datasetIDs).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		name, err := configuredDatasetPlacement(row.StorageProfile)
		if err != nil {
			return nil, err
		}
		out[row.ID] = name
	}
	return out, nil
}

func configuredDatasetPlacement(profile string) (string, error) {
	name := strings.TrimSpace(profile)
	if name == "" {
		return "", nil
	}
	cfg := server.GetConfig()
	if cfg == nil || !cfg.HasResourceGroup(name) {
		return "", fmt.Errorf("unknown resource_group %q", name)
	}
	return name, nil
}
