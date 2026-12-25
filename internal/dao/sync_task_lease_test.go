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

package dao

import (
	"context"
	"testing"
	"time"

	"ragflow/internal/entity"
)

func TestClaimTaskStampsLease(t *testing.T) {
	db := setupSyncSettleTestDB(t)
	seedSyncSettleFixture(t, db, "task-1", TaskTypeSync, SyncStatusSchedule, false)
	dao := NewSyncTaskDAO(db)

	token, claimed, err := dao.ClaimTask(context.Background(), "task-1", time.Now())
	if err != nil || !claimed {
		t.Fatalf("claim = (%q, %v, %v), want a granted claim", token, claimed, err)
	}
	if token == "" {
		t.Fatal("claim did not return a lease token")
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != SyncStatusRunning || task.ClaimToken != token {
		t.Fatalf("claim not stamped: status=%s token=%q", task.Status, task.ClaimToken)
	}
	if task.ClaimExpiresAt == nil || !task.ClaimExpiresAt.After(time.Now()) {
		t.Fatalf("lease expiry = %v, want a future deadline", task.ClaimExpiresAt)
	}
}

func TestTouchClaimGuardsTokenAndStatus(t *testing.T) {
	db := setupSyncSettleTestDB(t)
	seedSyncSettleFixture(t, db, "task-1", TaskTypeSync, SyncStatusSchedule, false)
	dao := NewSyncTaskDAO(db)
	token, claimed, err := dao.ClaimTask(context.Background(), "task-1", time.Now())
	if err != nil || !claimed {
		t.Fatalf("claim = (%v, %v)", claimed, err)
	}

	alive, err := dao.TouchClaim(context.Background(), "task-1", token, time.Hour)
	if err != nil || !alive {
		t.Fatalf("touch with owning token = (%v, %v), want alive", alive, err)
	}
	alive, err = dao.TouchClaim(context.Background(), "task-1", "wrong-token", time.Hour)
	if err != nil || alive {
		t.Fatalf("touch with stale token = (%v, %v), want rejected", alive, err)
	}
	restored, err := dao.RescheduleClaimed(context.Background(), "task-1", token)
	if err != nil || !restored {
		t.Fatalf("reschedule = (%v, %v)", restored, err)
	}
	alive, err = dao.TouchClaim(context.Background(), "task-1", token, time.Hour)
	if err != nil || alive {
		t.Fatalf("touch on rescheduled row = (%v, %v), want rejected", alive, err)
	}
}

func TestRecoverRunningSkipsLiveLease(t *testing.T) {
	db := setupSyncSettleTestDB(t)
	seedSyncSettleFixture(t, db, "task-live", TaskTypeSync, SyncStatusRunning, false)
	future := time.Now().Add(time.Hour)
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-live").Updates(map[string]any{
		"claim_token":      "live-owner",
		"claim_expires_at": future,
	}).Error; err != nil {
		t.Fatalf("stamp live lease: %v", err)
	}
	past := time.Now().Add(-time.Hour)
	if err := db.Create(&entity.SyncLogs{
		ID: "task-expired", ConnectorID: "conn-1", KbID: "kb-2", TaskType: TaskTypeSync,
		Status: SyncStatusRunning, ClaimToken: "dead-owner", ClaimExpiresAt: &past,
	}).Error; err != nil {
		t.Fatalf("seed expired task: %v", err)
	}
	dao := NewSyncTaskDAO(db)

	recovered, err := dao.RecoverRunning(context.Background())
	if err != nil {
		t.Fatalf("RecoverRunning: %v", err)
	}
	if recovered != 1 {
		t.Fatalf("recovered = %d, want only the expired lease", recovered)
	}
	var live entity.SyncLogs
	if err := db.First(&live, "id = ?", "task-live").Error; err != nil {
		t.Fatalf("load live task: %v", err)
	}
	if live.Status != SyncStatusRunning || live.ClaimToken != "live-owner" || live.ClaimExpiresAt == nil {
		t.Fatalf("live lease disturbed: status=%s token=%q expires=%v", live.Status, live.ClaimToken, live.ClaimExpiresAt)
	}
	var expired entity.SyncLogs
	if err := db.First(&expired, "id = ?", "task-expired").Error; err != nil {
		t.Fatalf("load expired task: %v", err)
	}
	if expired.Status != SyncStatusSchedule || expired.ClaimToken != "" || expired.ClaimExpiresAt != nil {
		t.Fatalf("expired lease not reclaimed: status=%s token=%q expires=%v", expired.Status, expired.ClaimToken, expired.ClaimExpiresAt)
	}
}

func TestRecoverRunningReclaimsLegacyLease(t *testing.T) {
	db := setupSyncSettleTestDB(t)
	seedSyncSettleFixture(t, db, "task-1", TaskTypeSync, SyncStatusRunning, false)
	dao := NewSyncTaskDAO(db)

	recovered, err := dao.RecoverRunning(context.Background())
	if err != nil {
		t.Fatalf("RecoverRunning: %v", err)
	}
	if recovered != 1 {
		t.Fatalf("recovered = %d, want the legacy RUNNING row", recovered)
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != SyncStatusSchedule {
		t.Fatalf("status = %s, want schedule", task.Status)
	}
}

func TestReclaimExpiredLeaseGate(t *testing.T) {
	db := setupSyncSettleTestDB(t)
	seedSyncSettleFixture(t, db, "task-1", TaskTypeSync, SyncStatusRunning, false)
	future := time.Now().Add(time.Hour)
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Updates(map[string]any{
		"claim_token":      "live-owner",
		"claim_expires_at": future,
	}).Error; err != nil {
		t.Fatalf("stamp live lease: %v", err)
	}
	dao := NewSyncTaskDAO(db)

	reclaimed, err := dao.ReclaimExpired(context.Background(), "task-1", time.Now())
	if err != nil || reclaimed {
		t.Fatalf("reclaim under live lease = (%v, %v), want refused", reclaimed, err)
	}
	past := time.Now().Add(-time.Hour)
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Update("claim_expires_at", past).Error; err != nil {
		t.Fatalf("expire lease: %v", err)
	}
	reclaimed, err = dao.ReclaimExpired(context.Background(), "task-1", time.Now())
	if err != nil || !reclaimed {
		t.Fatalf("reclaim under expired lease = (%v, %v), want granted", reclaimed, err)
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != SyncStatusSchedule || task.ClaimToken != "" || task.ClaimExpiresAt != nil {
		t.Fatalf("reclaim left stale lease: status=%s token=%q expires=%v", task.Status, task.ClaimToken, task.ClaimExpiresAt)
	}
	var connector entity.Connector
	if err := db.First(&connector, "id = ?", "conn-1").Error; err != nil {
		t.Fatalf("load connector: %v", err)
	}
	if connector.Status != SyncStatusSchedule {
		t.Fatalf("connector status = %s, want schedule", connector.Status)
	}
}

func TestSettlementRequiresClaimToken(t *testing.T) {
	db := setupSyncSettleTestDB(t)
	taskContext := seedSyncSettleFixture(t, db, "task-1", TaskTypeSync, SyncStatusRunning, false)
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Update("claim_token", "current-owner").Error; err != nil {
		t.Fatalf("stamp claim token: %v", err)
	}
	dao := NewSyncTaskDAO(db)

	staleContext := taskContext
	staleContext.Task.ClaimToken = "stale-owner"
	nextID, err := dao.CompleteSyncTask(context.Background(), staleContext, time.Now(), "", nil, 1, 1, 0, "")
	if err == nil {
		t.Fatal("stale CompleteSyncTask reported success")
	}
	if nextID != "" {
		t.Fatalf("stale completion created next task %q", nextID)
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != SyncStatusRunning {
		t.Fatalf("stale completion settled the row: status=%s", task.Status)
	}
	if err := dao.FailTask(context.Background(), "task-1", "stale-owner", "late failure", 1); err != nil {
		t.Fatalf("stale FailTask: %v", err)
	}
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("reload task: %v", err)
	}
	if task.Status != SyncStatusRunning {
		t.Fatalf("stale failure settled the row: status=%s", task.Status)
	}

	emptyContext := taskContext
	emptyContext.Task.ClaimToken = ""
	if _, err := dao.CompleteSyncTask(context.Background(), emptyContext, time.Now(), "", nil, 1, 1, 0, ""); err == nil {
		t.Fatal("completion without a claim token reported success")
	}

	currentContext := taskContext
	currentContext.Task.ClaimToken = "current-owner"
	if _, err := dao.CompleteSyncTask(context.Background(), currentContext, time.Now(), "", nil, 1, 1, 0, ""); err != nil {
		t.Fatalf("current CompleteSyncTask: %v", err)
	}
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("reload task: %v", err)
	}
	if task.Status != SyncStatusDone || task.ClaimToken != "" || task.ClaimExpiresAt != nil {
		t.Fatalf("current completion not settled cleanly: status=%s token=%q expires=%v", task.Status, task.ClaimToken, task.ClaimExpiresAt)
	}
}

func TestClaimLeaseRemaining(t *testing.T) {
	db := setupSyncSettleTestDB(t)
	seedSyncSettleFixture(t, db, "task-1", TaskTypeSync, SyncStatusRunning, false)
	dao := NewSyncTaskDAO(db)
	now := time.Now()

	remaining, err := dao.ClaimLeaseRemaining(context.Background(), "task-1", now)
	if err != nil {
		t.Fatalf("ClaimLeaseRemaining without lease: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("remaining without lease = %v, want 0", remaining)
	}

	future := now.Add(30 * time.Second)
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Update("claim_expires_at", future).Error; err != nil {
		t.Fatalf("stamp lease: %v", err)
	}
	remaining, err = dao.ClaimLeaseRemaining(context.Background(), "task-1", now)
	if err != nil {
		t.Fatalf("ClaimLeaseRemaining with live lease: %v", err)
	}
	if remaining <= 0 || remaining > 30*time.Second {
		t.Fatalf("remaining = %v, want (0, 30s]", remaining)
	}

	past := now.Add(-time.Second)
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Update("claim_expires_at", past).Error; err != nil {
		t.Fatalf("expire lease: %v", err)
	}
	remaining, err = dao.ClaimLeaseRemaining(context.Background(), "task-1", now)
	if err != nil {
		t.Fatalf("ClaimLeaseRemaining with expired lease: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("remaining with expired lease = %v, want 0", remaining)
	}
}
