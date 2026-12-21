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

//go:build !ee

package config

import (
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// TestIngestionLogConfigStubIsInertNoSection: in the OSS (non-ee) build the
// ingestion-log parse is a no-op stub. With no [ingestion_log] section it must
// leave Type empty and return nil - it must never default to "clickhouse" or
// otherwise activate the EE ClickHouse sink.
func TestIngestionLogConfigStubIsInertNoSection(t *testing.T) {
	c := &Config{}
	if err := c.ParseIngestLogConfig(viper.New()); err != nil {
		t.Fatalf("non-ee ParseIngestLogConfig must be a no-op: %v", err)
	}
	if c.ingestLog.Type != "" {
		t.Fatalf("non-ee stub must not set Type, got %q", c.ingestLog.Type)
	}
}

// TestIngestionLogConfigStubIgnoresClickHouse: even an explicit
// [ingestion_log].type: clickhouse must be ignored by the OSS stub, so the EE
// feature can never be switched on from OSS-only code.
func TestIngestionLogConfigStubIgnoresClickHouse(t *testing.T) {
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader("ingestion_log:\n  type: clickhouse\n")); err != nil {
		t.Fatalf("read config: %v", err)
	}
	c := &Config{}
	if err := c.ParseIngestLogConfig(v); err != nil {
		t.Fatalf("non-ee ParseIngestLogConfig must be a no-op: %v", err)
	}
	if c.ingestLog.Type != "" {
		t.Fatalf("non-ee stub must ignore [ingestion_log].type, got %q", c.ingestLog.Type)
	}
}
