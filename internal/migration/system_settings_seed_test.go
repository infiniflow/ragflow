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
	"os"
	"path/filepath"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/testutil"
	"ragflow/internal/utility"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestAPITokenLimitCheckedInSeed(t *testing.T) {
	seeds, err := loadSystemSettingsSeedFile(filepath.Join("..", "..", "conf", "system_settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, seed := range seeds {
		if seed.Name == "api_key.max_count" {
			if seed.Value != "16" || seed.DataType != "integer" || seed.Source != "variable" {
				t.Fatalf("unexpected API key limit seed: %+v", seed)
			}
			return
		}
	}
	t.Fatal("API key limit missing from checked-in system settings")
}

func TestLoadSystemSettingsSeedFileDropsEmptyNames(t *testing.T) {
	body := `{"system_settings":[
		{"name":"enable_whitelist","source":"variable","data_type":"bool","value":"true"},
		{"name":"mail.timeout","source":"variable","data_type":"integer","value":"10"},
		{"name":"sandbox.provider_type","source":"variable","data_type":"string","value":"self_managed"},
		{"name":"","source":"variable","data_type":"string","value":""}
	]}`
	path := filepath.Join(t.TempDir(), "system_settings.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write seed file: %v", err)
	}
	seeds, err := loadSystemSettingsSeedFile(path)
	if err != nil {
		t.Fatalf("load seed file: %v", err)
	}
	if len(seeds) != 3 {
		t.Fatalf("got %d seeds after dropping empty-name entries, want 3", len(seeds))
	}
}

func TestLoadSystemSettingsSeedFileInfersMissingDataType(t *testing.T) {
	body := `{"system_settings":[{"name":"mail.port","value":""}]}`
	path := filepath.Join(t.TempDir(), "system_settings.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write seed file: %v", err)
	}
	seeds, err := loadSystemSettingsSeedFile(path)
	if err != nil {
		t.Fatalf("load seed file: %v", err)
	}
	if len(seeds) != 1 {
		t.Fatalf("got %d seeds, want 1", len(seeds))
	}
	if seeds[0].DataType != entity.InferSystemSettingDataType("mail.port") {
		t.Fatalf("data_type not inferred: got %q", seeds[0].DataType)
	}
}

func TestSeedSystemSettingsEndToEnd(t *testing.T) {
	confDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(confDir, "models"), 0o700); err != nil {
		t.Fatalf("create models dir: %v", err)
	}
	t.Setenv(common.EnvRAGFlowConfDir, confDir)
	if got := utility.ConfDir(); got != confDir {
		t.Fatalf("ConfDir() = %q, want %q", got, confDir)
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.SystemSettings{}); err != nil {
		t.Fatalf("migrate system settings: %v", err)
	}
	body := `{"system_settings":[
		{"name":"enable_whitelist","source":"variable","value":"true"},
		{"name":"mail.port","source":"variable","value":"25"}
	]}`
	if err := os.WriteFile(filepath.Join(confDir, "system_settings.json"), []byte(body), 0o600); err != nil {
		t.Fatalf("write seed file: %v", err)
	}
	if err := seedSystemSettings(t.Context(), db); err != nil {
		t.Fatalf("seed system settings: %v", err)
	}
	var count int64
	if err := db.Model(&entity.SystemSettings{}).Count(&count).Error; err != nil {
		t.Fatalf("count system settings: %v", err)
	}
	if count != 2 {
		t.Fatalf("got %d rows, want 2", count)
	}
	var setting entity.SystemSettings
	if err := db.Where("name = ?", "mail.port").Take(&setting).Error; err != nil {
		t.Fatalf("read seeded row: %v", err)
	}
	if setting.DataType != entity.InferSystemSettingDataType("mail.port") {
		t.Fatalf("data_type not inferred: got %q", setting.DataType)
	}
}
