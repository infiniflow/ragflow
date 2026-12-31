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

package syncer

import (
	"context"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/entity"
	"ragflow/internal/server/config"
	"ragflow/internal/service"
	syncerconnector "ragflow/internal/syncer/connector"
	connectormock "ragflow/internal/syncer/connector/mock"

	"github.com/alicebob/miniredis/v2"
)

// newRedisConnectorLock returns a lock with its own holder, as one process has.
func newRedisConnectorLock(t *testing.T, server *miniredis.Miniredis) *ConnectorLock {
	t.Helper()
	client, err := kvrocks.Dial(t.Context(), config.KvrocksConfig{Host: server.Host(), Port: server.Server().Addr().Port})
	if err != nil {
		t.Fatalf("dial miniredis: %v", err)
	}
	t.Cleanup(func() { _ = client.GetClient().Close() })
	lock := NewConnectorLock()
	lock.client = func() *kvrocks.Client { return client }
	return lock
}

func mustLock(t *testing.T, lock *ConnectorLock) ConnectorLockLease {
	t.Helper()
	lease, locked, err := lock.TryLock("conn-1", "kb-1")
	if err != nil || !locked {
		t.Fatalf("TryLock = %v, %v, want the lock", locked, err)
	}
	return lease
}

func assertLockedOut(t *testing.T, lock *ConnectorLock) {
	t.Helper()
	if _, locked, err := lock.TryLock("conn-1", "kb-1"); err != nil || locked {
		t.Fatalf("TryLock = %v, %v, want the lock held elsewhere", locked, err)
	}
}

func waitLost(t *testing.T, lease ConnectorLockLease) {
	t.Helper()
	select {
	case <-lease.Lost:
	case <-time.After(5 * time.Second):
		t.Fatal("the holder was not told that it lost the lock")
	}
}

// TestConnectorLockOfCrashedProcessExpires: a process that dies never unlocks,
// so its lock must run out soon instead of blocking the connector for a day.
func TestConnectorLockOfCrashedProcessExpires(t *testing.T) {
	server := miniredis.RunT(t)
	crashed, next := newRedisConnectorLock(t, server), newRedisConnectorLock(t, server)
	mustLock(t, crashed)
	// The renewal dies with the process; the key stays.
	crashed.forget(connectorLockKey("conn-1", "kb-1"))
	assertLockedOut(t, next)

	server.FastForward(time.Minute)

	mustLock(t, next)
	next.Unlock("conn-1", "kb-1")
}

// TestConnectorLockRenewsWhileHeld: a sync that runs longer than the TTL must
// keep its lock.
func TestConnectorLockRenewsWhileHeld(t *testing.T) {
	server := miniredis.RunT(t)
	holder, other := newRedisConnectorLock(t, server), newRedisConnectorLock(t, server)
	holder.renewInterval = 5 * time.Millisecond
	lease := mustLock(t, holder)
	key := connectorLockKey("conn-1", "kb-1")

	for range 3 {
		server.FastForward(40 * time.Second)
		deadline := time.Now().Add(5 * time.Second)
		for server.TTL(key) != connectorLockTTL {
			if time.Now().After(deadline) {
				t.Fatalf("lock TTL = %s, want it renewed to %s", server.TTL(key), connectorLockTTL)
			}
			time.Sleep(time.Millisecond)
		}
	}
	assertLockedOut(t, other)
	if lease.isLost() {
		t.Fatal("a renewed lock must not be reported as lost")
	}

	holder.Unlock("conn-1", "kb-1")
	mustLock(t, other)
	other.Unlock("conn-1", "kb-1")
}

// TestConnectorLockReportsTakenLock: a holder whose lock was taken over must
// stop, and must not release the new owner's lock.
func TestConnectorLockReportsTakenLock(t *testing.T) {
	server := miniredis.RunT(t)
	holder := newRedisConnectorLock(t, server)
	holder.renewInterval = 5 * time.Millisecond
	lease := mustLock(t, holder)
	key := connectorLockKey("conn-1", "kb-1")
	if err := server.Set(key, "other"); err != nil {
		t.Fatalf("take the lock over: %v", err)
	}

	waitLost(t, lease)

	holder.Unlock("conn-1", "kb-1")
	if owner, err := server.Get(key); err != nil || owner != "other" {
		t.Fatalf("owner = %q, %v, want the new owner's lock untouched", owner, err)
	}
}

// TestConnectorLockReportsLossBeforeExpiry: when Redis is unreachable, the
// holder must be told before the lock could go to someone else, not after.
func TestConnectorLockReportsLossBeforeExpiry(t *testing.T) {
	server := miniredis.RunT(t)
	holder := newRedisConnectorLock(t, server)
	holder.ttl = 2 * time.Second
	holder.renewInterval = time.Second
	start := time.Now()
	lease := mustLock(t, holder)
	server.SetError("unavailable")

	waitLost(t, lease)

	if elapsed := time.Since(start); elapsed >= holder.ttl {
		t.Fatalf("loss reported after %s, want before the %s TTL", elapsed, holder.ttl)
	}
	server.SetError("")
	holder.Unlock("conn-1", "kb-1")
}

type losableLocker struct{ lost chan struct{} }

func (l losableLocker) TryLock(string, string) (ConnectorLockLease, bool, error) {
	return ConnectorLockLease{Lost: l.lost}, true, nil
}

func (l losableLocker) Unlock(string, string) {}

// TestLostConnectorLockCancelsAndReschedulesTask: the task must stop when its
// lock is lost, and run again later without using up its retries.
func TestLostConnectorLockCancelsAndReschedulesTask(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	locker := losableLocker{lost: make(chan struct{})}
	registry := syncerconnector.NewRegistry()
	registry.Register("mock", func(ctx context.Context, _ dao.SyncTaskContext) (syncerconnector.Connector, error) {
		close(locker.lost)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(5 * time.Second):
			t.Error("losing the lock did not cancel the task")
			return &connectormock.Connector{}, nil
		}
	})
	scheduler := NewNATSScheduler(make(chan TaskEnvelope, 1), taskDAO, &fakeSyncTaskBroker{})
	t.Cleanup(scheduler.stopTimers)
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinator(taskDAO, taskService, registry, &fakeSink{}, nil, fakeStore{}), locker).WithScheduler(scheduler)
	handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: "task-1", TaskType: common.TaskTypeSyncer}}

	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1", Handle: handle})

	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != dao.SyncStatusSchedule || task.RetryCount != 0 {
		t.Fatalf("status = %q, retries = %d, want %q and 0", task.Status, task.RetryCount, dao.SyncStatusSchedule)
	}
	if acks, nacks := handle.counts(); acks != 1 || nacks != 0 {
		t.Fatalf("acks=%d nacks=%d, want 1/0", acks, nacks)
	}
	scheduler.timerMu.Lock()
	defer scheduler.timerMu.Unlock()
	if scheduler.timers["task-1"] == nil {
		t.Fatal("the task was not scheduled to run again")
	}
}
