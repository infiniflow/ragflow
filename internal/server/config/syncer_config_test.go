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

package config

import (
	"testing"

	"github.com/spf13/viper"

	"ragflow/internal/common"
)

// Without service_conf.yaml (e.g. the desktop sidecar started from the data
// directory) the syncer must still get the endpoint shipped in
// conf/service_conf.yaml instead of a disabled port 0.
func TestParseSyncerConfigDefaultsWithoutFileSyncerSection(t *testing.T) {
	t.Setenv(common.EnvFileSyncerHost, "")
	t.Setenv(common.EnvFileSyncerPort, "")

	config := &Config{}
	if err := config.ParseSyncerConfig(viper.New()); err != nil {
		t.Fatalf("ParseSyncerConfig: %v", err)
	}

	host, port, err := config.GetIngestorHost()
	if err != nil {
		t.Fatalf("GetIngestorHost: %v", err)
	}
	if host != "0.0.0.0" || port != 9384 {
		t.Fatalf("syncer endpoint = %s:%d, want 0.0.0.0:9384", host, port)
	}
	if got := config.GetSyncerConfig().MaxConcurrentSyncs; got != 5 {
		t.Fatalf("MaxConcurrentSyncs = %d, want 5", got)
	}
}

func TestParseSyncerConfigKeepsExplicitDisabledPort(t *testing.T) {
	t.Setenv(common.EnvFileSyncerHost, "")
	t.Setenv(common.EnvFileSyncerPort, "")

	v := viper.New()
	v.Set("file_syncer", map[string]any{"host": "127.0.0.1", "port": 0})

	config := &Config{}
	if err := config.ParseSyncerConfig(v); err != nil {
		t.Fatalf("ParseSyncerConfig: %v", err)
	}
	if got := config.GetSyncerConfig(); got.Host != "127.0.0.1" || got.Port != 0 {
		t.Fatalf("syncer config = %s:%d, want 127.0.0.1:0", got.Host, got.Port)
	}
}
