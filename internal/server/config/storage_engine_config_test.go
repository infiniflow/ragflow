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

	"ragflow/internal/common"

	"github.com/spf13/viper"
)

// parseMinioForTest builds a Config with the minio section parsed from v.
func parseMinioForTest(t *testing.T, v *viper.Viper) *Config {
	t.Helper()
	c := &Config{general: GeneralConfig{StorageEngine: "minio"}}
	if err := c.ParseStorageEngineConfig(v); err != nil {
		t.Fatalf("ParseStorageEngineConfig: %v", err)
	}
	return c
}

// TestParseMinioConfigDefaultsHealthPath pins the MinIO default when neither
// the environment nor a YAML health_path entry is present.
func TestParseMinioConfigDefaultsHealthPath(t *testing.T) {
	t.Setenv("MINIO_HEALTH_PATH", "")
	c := parseMinioForTest(t, viper.New())
	if got := c.storageEngine.Minio.HealthPath; got != common.DefaultMinioHealthPath {
		t.Fatalf("default health path = %q, want %q", got, common.DefaultMinioHealthPath)
	}
}

// TestParseMinioConfigEnvOverridesHealthPath pins that a nonempty
// MINIO_HEALTH_PATH applies even when the optional minio section is absent,
// so native (non-Docker) deployments can override the probe path.
func TestParseMinioConfigEnvOverridesHealthPath(t *testing.T) {
	t.Setenv("MINIO_HEALTH_PATH", "/healthz")
	c := parseMinioForTest(t, viper.New())
	if got := c.storageEngine.Minio.HealthPath; got != "/healthz" {
		t.Fatalf("env health path = %q, want /healthz", got)
	}
}

// TestParseMinioConfigYAMLHealthPathWins pins that an explicit YAML
// health_path entry takes precedence over the environment value, matching
// the Docker template where the environment is rendered into the YAML.
func TestParseMinioConfigYAMLHealthPathWins(t *testing.T) {
	t.Setenv("MINIO_HEALTH_PATH", "/healthz")
	v := viper.New()
	v.Set("minio", map[string]any{"health_path": "/status"})
	c := parseMinioForTest(t, v)
	if got := c.storageEngine.Minio.HealthPath; got != "/status" {
		t.Fatalf("yaml health path = %q, want /status", got)
	}
}
