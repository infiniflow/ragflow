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

package migration

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/utility"
)

// systemSettingSeed mirrors one entry of conf/system_settings.json.
type systemSettingSeed struct {
	Name     string `json:"name"`
	Source   string `json:"source"`
	DataType string `json:"data_type"`
	Value    string `json:"value"`
}

type systemSettingsSeedFile struct {
	SystemSettings []systemSettingSeed `json:"system_settings"`
}

// seedSystemSettings seeds the system_settings table from
// conf/system_settings.json. Rows whose name already exists are left
// untouched so operator edits and enterprise settings survive restarts;
// only missing entries are inserted.
func seedSystemSettings(ctx context.Context, db *gorm.DB) error {
	path := findSystemSettingsSeedFile()
	if path == "" {
		common.Warn("conf/system_settings.json not found, skipping system settings seeding")
		return nil
	}
	seeds, err := loadSystemSettingsSeedFile(path)
	if err != nil {
		common.Warn("Failed to load system settings seed file", zap.String("file", path), zap.Error(err))
		return nil
	}
	rows, err := dao.InsertMissingSystemSettings(ctx, db, seeds)
	if err != nil {
		return err
	}
	common.Info("Seeded system settings", zap.Int64("rows_affected", rows))
	return nil
}

func findSystemSettingsSeedFile() string {
	path := filepath.Join(utility.ConfDir(), "system_settings.json")
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		return path
	}
	return ""
}

func loadSystemSettingsSeedFile(path string) ([]entity.SystemSettings, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var file systemSettingsSeedFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	settings := make([]entity.SystemSettings, 0, len(file.SystemSettings))
	for _, seed := range file.SystemSettings {
		if seed.Name == "" {
			continue
		}
		if seed.DataType == "" {
			seed.DataType = entity.InferSystemSettingDataType(seed.Name)
		}
		settings = append(settings, entity.SystemSettings{
			Name:     seed.Name,
			Source:   seed.Source,
			DataType: seed.DataType,
			Value:    seed.Value,
		})
	}
	return settings, nil
}
