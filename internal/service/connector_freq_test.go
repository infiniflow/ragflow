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

//go:build !desktop

package service

import (
	"errors"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/entity"
)

func setupFreqValidationConnector(t *testing.T) {
	t.Helper()
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.Connector{}); err != nil {
		t.Fatalf("migrate connector tables: %v", err)
	}
	if err := db.Create(&entity.Connector{
		ID:          "conn-freq",
		TenantID:    "user-1",
		Name:        "conn-freq",
		Source:      "rss",
		InputType:   "poll",
		Config:      entity.ConnectorConfig{},
		Status:      string(entity.TaskStatusCancel),
		RefreshFreq: 5,
		PruneFreq:   5,
		TimeoutSecs: 60,
	}).Error; err != nil {
		t.Fatalf("insert connector: %v", err)
	}
}

func TestCreateConnectorRejectsNonPositiveFreq(t *testing.T) {
	setupFreqValidationConnector(t)
	svc := NewConnectorService()

	for name, req := range map[string]*CreateConnectorRequest{
		"refresh zero":     {Name: "c", Source: "rss", Config: entity.JSONMap{}, RefreshFreq: int64Ptr(0)},
		"refresh negative": {Name: "c", Source: "rss", Config: entity.JSONMap{}, RefreshFreq: int64Ptr(-3)},
		"prune zero":       {Name: "c", Source: "rss", Config: entity.JSONMap{}, PruneFreq: int64Ptr(0)},
		"prune negative":   {Name: "c", Source: "rss", Config: entity.JSONMap{}, PruneFreq: int64Ptr(-1)},
	} {
		if _, err := svc.CreateConnector(serviceTestContext(t, "user-1", "user-1"), req); err == nil {
			t.Fatalf("%s: CreateConnector succeeded, want frequency error", name)
		} else if !errors.Is(err, ErrConnectorInvalidFreq) {
			t.Fatalf("%s: error = %v, want ErrConnectorInvalidFreq", name, err)
		}
	}
}

func TestCreateConnectorRejectsOverlongName(t *testing.T) {
	setupFreqValidationConnector(t)
	svc := NewConnectorService()

	_, err := svc.CreateConnector(serviceTestContext(t, "user-1", "user-1"), &CreateConnectorRequest{
		Name:   strings.Repeat("a", common.NameLimit128+1),
		Source: "rss",
		Config: entity.JSONMap{},
	})
	if err == nil || !errors.Is(err, ErrConnectorInvalidName) {
		t.Fatalf("CreateConnector overlong name error = %v, want ErrConnectorInvalidName", err)
	}
}

func TestUpdateConnectorRejectsNonPositiveFreq(t *testing.T) {
	setupFreqValidationConnector(t)
	svc := NewConnectorService()

	for name, req := range map[string]*UpdateConnectorRequest{
		"refresh zero":     {RefreshFreq: int64Ptr(0)},
		"refresh negative": {RefreshFreq: int64Ptr(-3)},
		"prune zero":       {PruneFreq: int64Ptr(0)},
		"prune negative":   {PruneFreq: int64Ptr(-1)},
	} {
		_, code, err := svc.UpdateConnector(serviceTestContext(t, "user-1", "user-1"), "conn-freq", req)
		if err == nil {
			t.Fatalf("%s: UpdateConnector succeeded, want frequency error", name)
		}
		if code != common.CodeDataError {
			t.Fatalf("%s: code = %v, want CodeDataError", name, code)
		}
	}
}

func int64Ptr(v int64) *int64 { return &v }
