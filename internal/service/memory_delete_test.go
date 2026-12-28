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

package service

import (
	"context"
	"errors"
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/testutil"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
)

type memoryDeleteTestEngine struct {
	engine.DocEngine
	engineType string
	dropCalls  []struct{ index, datasetID string }
	delCalls   []struct {
		index, datasetID string
		condition        map[string]interface{}
	}
	dropErr error
}

func (e *memoryDeleteTestEngine) GetType() string { return e.engineType }

func (e *memoryDeleteTestEngine) DropChunkStore(_ context.Context, indexName, datasetID string) error {
	e.dropCalls = append(e.dropCalls, struct{ index, datasetID string }{index: indexName, datasetID: datasetID})
	return e.dropErr
}

func (e *memoryDeleteTestEngine) DeleteChunks(_ context.Context, condition map[string]interface{}, indexName, datasetID string) (int64, error) {
	e.delCalls = append(e.delCalls, struct {
		index, datasetID string
		condition        map[string]interface{}
	}{index: indexName, datasetID: datasetID, condition: condition})
	return 1, nil
}

func TestDeleteMemoryDropsPerMemoryStoreOnInfinity(t *testing.T) {
	setup := func(t *testing.T, eng *memoryDeleteTestEngine) (*MemoryService, context.Context, string) {
		t.Helper()
		db := testutil.SetupTestDB(
			t,
			&entity.Memory{},
			&entity.MemoryTask{},
			&entity.MemoryConsolidation{},
			&entity.Task{},
			&entity.User{},
			&entity.UserTenant{},
		)
		tenantID := "tenant-del-1"
		userID := "user-del-1"
		memoryID := "mem-del-1"

		statusValid := string(entity.StatusValid)
		if err := db.Create(&entity.UserTenant{
			ID:       "ut-del-1",
			UserID:   userID,
			TenantID: tenantID,
			Role:     string(permission.RoleOwner),
			Status:   &statusValid,
		}).Error; err != nil {
			t.Fatalf("seed user_tenant: %v", err)
		}
		if err := db.Create(&entity.Memory{
			ID:          memoryID,
			Name:        "test-memory",
			TenantID:    tenantID,
			UserID:      userID,
			Permissions: string(entity.TenantPermissionMe),
			StorageType: "table",
		}).Error; err != nil {
			t.Fatalf("seed memory: %v", err)
		}
		if err := testsupport.PrepareEnterprisePermissionFixture(db, tenantID, userID); err != nil {
			t.Fatalf("prepare enterprise permission fixture: %v", err)
		}
		svc := &MemoryService{
			memoryDAO: dao.NewMemoryDAO(),
			db:        db,
			docEngine: eng,
		}
		ctx := permission.WithIdentity(t.Context(), userID, tenantID)
		return svc, ctx, memoryID
	}

	t.Run("infinity drops per-memory chunk table", func(t *testing.T) {
		eng := &memoryDeleteTestEngine{engineType: string(engine.EngineInfinity)}
		svc, ctx, memoryID := setup(t, eng)

		if err := svc.DeleteMemory(ctx, memoryID); err != nil {
			t.Fatalf("DeleteMemory(infinity): %v", err)
		}
		if len(eng.dropCalls) != 1 || eng.dropCalls[0].index != MemoryIndexName("tenant-del-1") || eng.dropCalls[0].datasetID != memoryID {
			t.Fatalf("dropCalls = %+v, want single DropChunkStore(%q, %q)", eng.dropCalls, MemoryIndexName("tenant-del-1"), memoryID)
		}
		if len(eng.delCalls) != 0 {
			t.Fatalf("expected 0 DeleteChunks calls for Infinity, got %+v", eng.delCalls)
		}
		if _, err := svc.memoryDAO.GetByIDWithContext(ctx, svc.db, memoryID); err == nil {
			t.Fatalf("expected memory record to be deleted")
		}
	})

	t.Run("elasticsearch deletes scoped chunks without dropping shared index", func(t *testing.T) {
		eng := &memoryDeleteTestEngine{engineType: string(engine.EngineElasticsearch)}
		svc, ctx, memoryID := setup(t, eng)

		if err := svc.DeleteMemory(ctx, memoryID); err != nil {
			t.Fatalf("DeleteMemory(es): %v", err)
		}
		if len(eng.dropCalls) != 0 {
			t.Fatalf("expected 0 DropChunkStore calls for Elasticsearch, got %+v", eng.dropCalls)
		}
		if len(eng.delCalls) != 1 || eng.delCalls[0].condition["memory_id"] != memoryID {
			t.Fatalf("delCalls = %+v, want single scoped DeleteChunks for memory_id=%s", eng.delCalls, memoryID)
		}
	})

	t.Run("infinity drop failure preserves memory record", func(t *testing.T) {
		dropErr := errors.New("infinity drop failed")
		eng := &memoryDeleteTestEngine{engineType: string(engine.EngineInfinity), dropErr: dropErr}
		svc, ctx, memoryID := setup(t, eng)

		err := svc.DeleteMemory(ctx, memoryID)
		if !errors.Is(err, dropErr) {
			t.Fatalf("DeleteMemory error = %v, want wrapped %v", err, dropErr)
		}
		if _, lookupErr := svc.memoryDAO.GetByIDWithContext(ctx, svc.db, memoryID); lookupErr != nil {
			t.Fatalf("memory record must stay intact when DropChunkStore fails, lookup err = %v", lookupErr)
		}
	})
}
