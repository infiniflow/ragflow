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
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestDocumentedDBTypesAreSupported(t *testing.T) {
	data, err := os.ReadFile("../../../docker/.env")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^# Available options:\s*([^.\n]+)\.`)
	match := re.FindSubmatch(data)
	if match == nil {
		t.Fatal("DB_TYPE available options comment not found in docker/.env")
	}
	for _, field := range strings.Split(string(match[1]), ",") {
		parts := strings.Fields(strings.TrimSpace(field))
		if len(parts) == 0 {
			continue
		}
		option := strings.Trim(parts[0], "`")
		t.Setenv("DB_TYPE", option)
		c := &Config{}
		c.general.Database = "mysql"
		if err := c.ParseDatabaseConfig(viper.New()); err != nil {
			t.Errorf("docker/.env documents DB_TYPE=%q but ParseDatabaseConfig rejects it: %v", option, err)
		}
	}
	if strings.Contains(string(data), "GAUSSDB_METADATA_") {
		t.Error("docker/.env still declares unused GAUSSDB_METADATA_* variables")
	}
}
