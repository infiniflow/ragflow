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

package service

import (
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/testutil"
	"ragflow/internal/server"
)

func TestPublicConfigAPITokenLimit(t *testing.T) {
	if server.GetConfig() == nil {
		if err := server.Init(""); err != nil {
			t.Fatal(err)
		}
	}
	db := testutil.SetupTestDB(t, &entity.SystemSettings{})
	t.Cleanup(testutil.ReplaceDBForTest(t, db))
	for _, tc := range []struct {
		value string
		want  int
	}{
		{"", 16},
		{"24", 24},
		{"invalid", 16},
	} {
		if tc.value != "" {
			if err := dao.NewSystemSettingsDAO().SaveOrCreate(t.Context(), db, "api_key.max_count", tc.value, "admin", "integer"); err != nil {
				t.Fatal(err)
			}
		}
		config, err := (&SystemService{}).GetConfig(t.Context())
		if err != nil || config.APIKeyMaxCount != tc.want {
			t.Fatalf("public API key limit for %q: config=%+v error=%v", tc.value, config, err)
		}
	}
	if err := db.Migrator().DropTable(&entity.SystemSettings{}); err != nil {
		t.Fatal(err)
	}
	config, err := (&SystemService{}).GetConfig(t.Context())
	if err != nil || config.APIKeyMaxCount != 16 {
		t.Fatalf("database error did not use public default: config=%+v error=%v", config, err)
	}
}
