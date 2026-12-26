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
	"strings"
	"testing"

	"ragflow/internal/common"

	"github.com/spf13/viper"
)

func TestFeaturesConfigDefaultsAndZeroValue(t *testing.T) {
	var nilCfg *Config
	if !nilCfg.EnableChatChannels() || !nilCfg.EnableDataSourceSync() {
		t.Fatalf("nil config should default both feature flags to true")
	}

	emptyCfg := &Config{}
	if !emptyCfg.EnableChatChannels() || !emptyCfg.EnableDataSourceSync() {
		t.Fatalf("zero-value config should default both feature flags to true")
	}

	v := viper.New()
	if err := emptyCfg.ParseFeaturesConfig(v); err != nil {
		t.Fatalf("ParseFeaturesConfig: %v", err)
	}
	if !emptyCfg.EnableChatChannels() || !emptyCfg.EnableDataSourceSync() {
		t.Fatalf("parsed empty config should default both feature flags to true")
	}
}

func TestFeaturesConfigYAMLAndEnvOverrides(t *testing.T) {
	cases := []struct {
		name         string
		yaml         string
		envChat      string
		envSync      string
		wantChat     bool
		wantSync     bool
	}{
		{
			name:     "yaml disables chat channels only",
			yaml:     "features:\n  chat_channels: false\n",
			wantChat: false,
			wantSync: true,
		},
		{
			name:     "yaml disables data source sync only",
			yaml:     "features:\n  data_source_sync: false\n",
			wantChat: true,
			wantSync: false,
		},
		{
			name:     "env disables chat channels independently",
			envChat:  "0",
			wantChat: false,
			wantSync: true,
		},
		{
			name:     "env disables data source sync independently",
			envSync:  "0",
			wantChat: true,
			wantSync: false,
		},
		{
			name:     "env disables both",
			envChat:  "false",
			envSync:  "0",
			wantChat: false,
			wantSync: false,
		},
		{
			name:     "env overrides yaml false back to true",
			yaml:     "features:\n  chat_channels: false\n  data_source_sync: false\n",
			envChat:  "1",
			envSync:  "true",
			wantChat: true,
			wantSync: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(common.EnvEnableChatChannels, tc.envChat)
			t.Setenv(common.EnvEnableDataSourceSync, tc.envSync)

			v := viper.New()
			v.SetConfigType("yaml")
			if tc.yaml != "" {
				if err := v.ReadConfig(strings.NewReader(tc.yaml)); err != nil {
					t.Fatalf("ReadConfig: %v", err)
				}
			}

			cfg := &Config{}
			if err := cfg.ParseFeaturesConfig(v); err != nil {
				t.Fatalf("ParseFeaturesConfig: %v", err)
			}
			if err := cfg.GetEnvironments(); err != nil {
				t.Fatalf("GetEnvironments: %v", err)
			}

			if got := cfg.EnableChatChannels(); got != tc.wantChat {
				t.Fatalf("EnableChatChannels() = %v, want %v", got, tc.wantChat)
			}
			if got := cfg.EnableDataSourceSync(); got != tc.wantSync {
				t.Fatalf("EnableDataSourceSync() = %v, want %v", got, tc.wantSync)
			}
		})
	}
}
