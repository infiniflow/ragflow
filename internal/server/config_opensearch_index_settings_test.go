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

package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ragflow/internal/common"
)

// TestInitValidatesIndexSettingsOnlyForOpenSearch pins that a bad
// os.index_settings value stops only a server whose effective document engine
// is OpenSearch, whether the file or DOC_ENGINE selects it.
func TestInitValidatesIndexSettingsOnlyForOpenSearch(t *testing.T) {
	previousConfig, previousViper := globalConfig, globalViper
	t.Cleanup(func() { globalConfig, globalViper = previousConfig, previousViper })

	for _, tc := range []struct {
		name, fileEngine, envEngine string
		wantErr                     bool
	}{
		{"file selects opensearch", "opensearch", "", true},
		{"environment selects opensearch", "elasticsearch", "opensearch", true},
		{"file selects elasticsearch", "elasticsearch", "", false},
		{"environment selects elasticsearch", "opensearch", "elasticsearch", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(common.EnvDocEngine, tc.envEngine)
			path := filepath.Join(t.TempDir(), "service_conf.yaml")
			content := "general:\n  doc_engine: " + tc.fileEngine + "\n" +
				"os:\n  index_settings:\n    chunk:\n      number_of_replicas: -1\n"
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			err := Init(path)
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("Init: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "os.index_settings.chunk.number_of_replicas must be at least 0") {
				t.Fatalf("Init error = %v, want the index settings error", err)
			}
		})
	}
}
