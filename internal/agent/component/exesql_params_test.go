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

package component

import (
	"strings"
	"testing"
)

func TestValidateDynamicEntriesExeSQL(t *testing.T) {
	valid := dslWithComponents(
		componentDSL("ExeSQL", map[string]any{
			"db_type":          "mysql",
			"database":         "orders",
			"username":         "report",
			"host":             "10.0.0.5",
			"port":             3306,
			"password":         "secret",
			"max_records":      100,
			"max_result_bytes": 2048,
		}),
	)
	if err := ValidateDynamicEntries(valid); err != nil {
		t.Fatalf("valid ExeSQL DSL rejected: %v", err)
	}

	// db_type is optional: ExeSQLParam defaults it to "mysql".
	noDBType := dslWithComponents(componentDSL("ExeSQL", map[string]any{
		"database": "orders",
		"username": "report",
		"host":     "10.0.0.5",
		"password": "secret",
	}))
	if err := ValidateDynamicEntries(noDBType); err != nil {
		t.Fatalf("ExeSQL DSL without db_type rejected: %v", err)
	}

	// Trino connects without credentials.
	trino := dslWithComponents(componentDSL("ExeSQL", map[string]any{
		"db_type":  "trino",
		"database": "catalog",
		"username": "report",
		"host":     "10.0.0.5",
		"password": "",
	}))
	if err := ValidateDynamicEntries(trino); err != nil {
		t.Fatalf("valid trino ExeSQL DSL rejected: %v", err)
	}

	// Templates ship an ExeSQL scaffold with every connection field blank
	// (agent/templates/text2sql_data_expert.json); it must stay creatable
	// and savable until the user configures the connection.
	templateScaffold := dslWithComponents(componentDSL("ExeSQL", map[string]any{
		"db_type":     "mysql",
		"database":    "",
		"username":    "",
		"host":        "",
		"password":    "",
		"port":        3306,
		"max_records": 1024,
	}))
	if err := ValidateDraftDynamicEntries(templateScaffold); err != nil {
		t.Fatalf("unconfigured ExeSQL scaffold rejected: %v", err)
	}

	tests := []struct {
		name      string
		component map[string]any
		want      string
	}{
		{
			"scaffold with only host filled",
			componentDSL("ExeSQL", map[string]any{"db_type": "mysql", "database": "", "username": "", "host": "10.0.0.5", "password": ""}),
			"Database name does not support empty value",
		},
		{
			"unsupported db_type",
			componentDSL("ExeSQL", map[string]any{"db_type": "oracle", "database": "d", "username": "u", "host": "h", "password": "p"}),
			"Choose DB type oracle is not supported, it should be in",
		},
		{
			"non-string db_type",
			componentDSL("ExeSQL", map[string]any{"db_type": 1, "database": "d", "username": "u", "host": "h", "password": "p"}),
			"Choose DB type 1 is not supported, it should be in",
		},
		{
			"empty database",
			componentDSL("ExeSQL", map[string]any{"db_type": "mysql", "database": "", "username": "u", "host": "h", "password": "p"}),
			"Database name does not support empty value",
		},
		{
			"missing database",
			componentDSL("ExeSQL", map[string]any{"db_type": "mysql", "username": "u", "host": "h", "password": "p"}),
			"Database name does not support empty value",
		},
		{
			"empty username",
			componentDSL("ExeSQL", map[string]any{"db_type": "mysql", "database": "d", "username": "", "host": "h", "password": "p"}),
			"database username does not support empty value",
		},
		{
			"empty host",
			componentDSL("ExeSQL", map[string]any{"db_type": "mysql", "database": "d", "username": "u", "host": " ", "password": "p"}),
			"IP Address does not support empty value",
		},
		{
			"missing password",
			componentDSL("ExeSQL", map[string]any{"db_type": "mysql", "database": "d", "username": "u", "host": "h"}),
			"Database password does not support empty value",
		},
		{
			"zero port",
			componentDSL("ExeSQL", map[string]any{"db_type": "mysql", "database": "d", "username": "u", "host": "h", "password": "p", "port": 0}),
			"[ExeSQL] IP Port 0 not supported, should be positive integer",
		},
		{
			"fractional port",
			componentDSL("ExeSQL", map[string]any{"db_type": "mysql", "database": "d", "username": "u", "host": "h", "password": "p", "port": 3306.5}),
			"[ExeSQL] IP Port 3306.5 not supported, should be positive integer",
		},
		{
			"fractional max_result_bytes",
			componentDSL("ExeSQL", map[string]any{"db_type": "mysql", "database": "d", "username": "u", "host": "h", "password": "p", "max_result_bytes": 1.5}),
			"[ExeSQL] Maximum result size 1.5 not supported, should be positive integer",
		},
		{
			"negative max_records",
			componentDSL("ExeSQL", map[string]any{"db_type": "mysql", "database": "d", "username": "u", "host": "h", "password": "p", "max_records": -1}),
			"[ExeSQL] Maximum number of records -1 not supported, should be positive integer",
		},
		{
			"rag_flow database with default mysql host",
			componentDSL("ExeSQL", map[string]any{"db_type": "mysql", "database": "rag_flow", "username": "u", "host": "ragflow-mysql", "password": "secret"}),
			"[ExeSQL] For the security reason, it does not support database named rag_flow.",
		},
		{
			"rag_flow database with default mysql password",
			componentDSL("ExeSQL", map[string]any{"db_type": "mysql", "database": "rag_flow", "username": "u", "host": "10.0.0.5", "password": "infini_rag_flow"}),
			"[ExeSQL] For the security reason, it does not support database named rag_flow.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateDynamicEntries(dslWithComponents(tt.component))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.want)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tt.want)
			}
		})
	}
}
