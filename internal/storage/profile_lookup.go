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

package storage

import (
	"context"
	"strings"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

func lookupDatasetStorageProfile(bucket string) string {
	if dao.DB == nil || strings.TrimSpace(bucket) == "" {
		return ""
	}
	var profile string
	err := dao.DB.WithContext(context.Background()).
		Model(&entity.Knowledgebase{}).
		Select("storage_profile").
		Where("id = ?", bucket).
		Limit(1).
		Scan(&profile).Error
	if err != nil {
		return ""
	}
	return strings.TrimSpace(profile)
}
