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

	"github.com/spf13/viper"

	"ragflow/internal/common"
)

func TestParseIngestorConfigRejectsInvalidPort(t *testing.T) {
	v := viper.New()
	v.Set("ingestor", map[string]any{"port": "not-a-number"})

	config := &Config{}
	if err := config.ParseIngestorConfig(v); err == nil {
		t.Fatal("ParseIngestorConfig accepted a non-numeric port")
	} else if !strings.Contains(err.Error(), "port") {
		t.Fatalf("error %q does not mention port", err)
	}
}

func TestGetIngestorHostConfigResolvesOverrides(t *testing.T) {
	t.Setenv(common.EnvIngestorHost, "127.0.0.1")
	t.Setenv(common.EnvIngestorPort, "9399")

	v := viper.New()
	v.Set("ingestor", map[string]any{"host": "0.0.0.0", "port": 9383})
	config := &Config{}
	if err := config.ParseIngestorConfig(v); err != nil {
		t.Fatalf("ParseIngestorConfig: %v", err)
	}

	host, port, err := config.GetIngestorHostConfig()
	if err != nil {
		t.Fatalf("GetIngestorHostConfig: %v", err)
	}
	if host != "127.0.0.1" || port != 9399 {
		t.Fatalf("resolved %q:%d, want 127.0.0.1:9399", host, port)
	}
}

func TestGetIngestorHostConfigRejectsZeroPort(t *testing.T) {
	t.Setenv(common.EnvIngestorPort, "0")

	config := &Config{}
	if err := config.ParseIngestorConfig(viper.New()); err != nil {
		t.Fatalf("ParseIngestorConfig: %v", err)
	}
	if _, _, err := config.GetIngestorHostConfig(); err == nil {
		t.Fatal("GetIngestorHostConfig accepted disabled port 0")
	}
}

func TestGetIngestorHostConfigRejectsInvalidEnvPort(t *testing.T) {
	t.Setenv(common.EnvIngestorPort, "abc")

	config := &Config{}
	if err := config.ParseIngestorConfig(viper.New()); err != nil {
		t.Fatalf("ParseIngestorConfig: %v", err)
	}
	if _, _, err := config.GetIngestorHostConfig(); err == nil {
		t.Fatal("GetIngestorHostConfig accepted a non-numeric env port")
	}
}
