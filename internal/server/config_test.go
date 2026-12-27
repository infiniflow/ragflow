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
	"testing"
)

func TestInitLoadsServiceConfigFromEnvConfDir(t *testing.T) {
	oldConfig, oldViper := globalConfig, globalViper
	t.Cleanup(func() {
		globalConfig, globalViper = oldConfig, oldViper
	})

	confDir := t.TempDir()
	cfg := "file_syncer:\n  host: 127.0.0.1\n  port: 19484\n"
	if err := os.WriteFile(filepath.Join(confDir, "service_conf.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RAGFLOW_CONF_DIR", confDir)
	t.Setenv("RAGFLOW_SYNCER_HOST", "")
	t.Setenv("RAGFLOW_SYNCER_PORT", "")

	if err := Init(""); err != nil {
		t.Fatalf("Init: %v", err)
	}
	syncer := GetConfig().GetSyncerConfig()
	if syncer.Port != 19484 || syncer.Host != "127.0.0.1" {
		t.Fatalf("loaded file_syncer = %s:%d, want 127.0.0.1:19484", syncer.Host, syncer.Port)
	}
}
