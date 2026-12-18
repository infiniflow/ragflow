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

package service

import (
	"context"
	"testing"

	"ragflow/internal/entity"
)

func TestDeepDocLocalModelIsSynthesizedWithoutRemoteBackend(t *testing.T) {
	var models []map[string]interface{}
	if err := (&ModelProviderService{}).appendRoleDefaultModelsEE(
		context.Background(), "tenant", "tenant-name", nil, "", "", nil, &models,
		map[string]*entity.TenantModelProvider{},
	); err != nil {
		t.Fatalf("appendRoleDefaultModelsEE: %v", err)
	}

	var local map[string]interface{}
	var builtin int
	for _, row := range models {
		if row["provider_name"] != "DeepDoc" {
			continue
		}
		if row["instance_name"] == "Local in-process" {
			local = row
		}
		if row["instance_name"] == "Built In Instance" {
			builtin++
		}
	}
	if local == nil {
		t.Fatal("Local in-process row is missing; the default DeepDoc option would have no node")
	}
	if local["model_id"] != "deepdoc" {
		t.Errorf("Local model_id = %v, want deepdoc so stored parse_method matches", local["model_id"])
	}
	if builtin != 0 {
		t.Fatalf("Built In Instance must not be synthesized without a startup URL backend, got %d", builtin)
	}
}

func TestDeepDocLocalModelDoesNotDuplicateAnExistingRow(t *testing.T) {
	models := []map[string]interface{}{
		{"model_id": "deepdoc", "provider_name": "SomeProvider", "instance_name": "real"},
	}
	if err := (&ModelProviderService{}).appendRoleDefaultModelsEE(
		context.Background(), "tenant", "tenant-name", nil, "", "", nil, &models,
		map[string]*entity.TenantModelProvider{},
	); err != nil {
		t.Fatalf("appendRoleDefaultModelsEE: %v", err)
	}

	count := 0
	for _, row := range models {
		if row["model_id"] == "deepdoc" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("model_id deepdoc appears %d times, want 1", count)
	}
}
