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
	"errors"
	"sync"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/testutil"
)

// statsQueue answers ShowMessageQueue from a fixed map; every other method is
// the embedded interface's nil implementation.
type statsQueue struct {
	engine.MessageQueue
	stats map[string]string
	err   error
}

func (q *statsQueue) ShowMessageQueue() (map[string]string, error) {
	return q.stats, q.err
}

// recordingReconcilePublisher captures republished task messages.
type recordingReconcilePublisher struct {
	mu       sync.Mutex
	subjects []string
	err      error
}

func (p *recordingReconcilePublisher) PublishTaskMessage(subject string, _ common.TaskMessage) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return p.err
	}
	p.subjects = append(p.subjects, subject)
	return nil
}

func (p *recordingReconcilePublisher) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.subjects)
}

func idleBrokerStats() map[string]string {
	return map[string]string{
		"consumer_count":    "1",
		"pending_count":     "0",
		"ack_pending_count": "0",
		// An idle dispatcher keeps a pull outstanding, so this stays positive in
		// production even when the queue is empty.
		"waiting_count": "1",
	}
}

func installStatsQueue(t *testing.T, stats map[string]string, err error) {
	t.Helper()
	previous := engine.GetMessageQueueEngine()
	engine.SetMessageQueueEngine(&statsQueue{stats: stats, err: err})
	t.Cleanup(func() { engine.SetMessageQueueEngine(previous) })
}

// seedStaleScheduledTask moves the seeded task to SCHEDULED and backdates its
// update_time, producing exactly the row a lost broker message leaves behind.
func seedStaleScheduledTask(t *testing.T, age time.Duration) (docID, taskID string) {
	t.Helper()
	db := dao.DB
	_, _, docID, taskID = testutil.SeedTestData(t, db)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).Update("status", common.SCHEDULED).Error; err != nil {
		t.Fatalf("mark task scheduled: %v", err)
	}
	stale := time.Now().Add(-age).UnixMilli()
	// UpdateColumn skips the BaseModel hook so the backdated value sticks.
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).UpdateColumn("update_time", stale).Error; err != nil {
		t.Fatalf("backdate task: %v", err)
	}
	return docID, taskID
}

func taskUpdateTime(t *testing.T, taskID string) int64 {
	t.Helper()
	var updateTime int64
	if err := dao.DB.Model(&entity.IngestionTask{}).Where("id = ?", taskID).Select("update_time").Scan(&updateTime).Error; err != nil {
		t.Fatalf("read task update_time: %v", err)
	}
	return updateTime
}

// TestReconcileStaleTasksRepublishesScheduledWhenBrokerIdle covers the defect:
// a SCHEDULED row whose message JetStream has exhausted must be republished once
// the broker is empty, and the claim must push update_time forward so the next
// sweep leaves it alone.
func TestReconcileStaleTasksRepublishesScheduledWhenBrokerIdle(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	installStatsQueue(t, idleBrokerStats(), nil)
	_, taskID := seedStaleScheduledTask(t, time.Hour)
	before := taskUpdateTime(t, taskID)

	ingestor := newUnitIngestor("test-reconcile", 1)
	publisher := &recordingReconcilePublisher{}
	ingestor.ingestionTaskSvc.SetTaskPublisher(publisher)

	if err := ingestor.reconcileStaleTasks(t.Context()); err != nil {
		t.Fatalf("reconcileStaleTasks: %v", err)
	}
	if got := publisher.count(); got != 1 {
		t.Fatalf("republished %d tasks, want 1", got)
	}
	if after := taskUpdateTime(t, taskID); after <= before {
		t.Fatalf("update_time = %d, want it advanced past %d", after, before)
	}

	// A second sweep must not republish the same row again.
	if err := ingestor.reconcileStaleTasks(t.Context()); err != nil {
		t.Fatalf("second reconcileStaleTasks: %v", err)
	}
	if got := publisher.count(); got != 1 {
		t.Fatalf("republished %d tasks after the second sweep, want 1", got)
	}
}

// TestReconcileStaleTasksSkipsWhenBrokerBusy is the safety half: a queued task
// that is merely waiting must never be republished, or a second ingestor would
// execute the same document.
func TestReconcileStaleTasksSkipsWhenBrokerBusy(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	stats := idleBrokerStats()
	stats["pending_count"] = "1"
	installStatsQueue(t, stats, nil)
	_, taskID := seedStaleScheduledTask(t, time.Hour)
	before := taskUpdateTime(t, taskID)

	ingestor := newUnitIngestor("test-busy", 1)
	publisher := &recordingReconcilePublisher{}
	ingestor.ingestionTaskSvc.SetTaskPublisher(publisher)

	if err := ingestor.reconcileStaleTasks(t.Context()); err != nil {
		t.Fatalf("reconcileStaleTasks: %v", err)
	}
	if got := publisher.count(); got != 0 {
		t.Fatalf("republished %d tasks while the broker was busy, want 0", got)
	}
	if after := taskUpdateTime(t, taskID); after != before {
		t.Fatalf("update_time changed to %d while the broker was busy", after)
	}
}

// TestReconcileStaleTasksSkipsFreshScheduled keeps the age threshold honest: a
// task scheduled moments ago may still be in flight.
func TestReconcileStaleTasksSkipsFreshScheduled(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	installStatsQueue(t, idleBrokerStats(), nil)
	seedStaleScheduledTask(t, 0)

	ingestor := newUnitIngestor("test-fresh", 1)
	publisher := &recordingReconcilePublisher{}
	ingestor.ingestionTaskSvc.SetTaskPublisher(publisher)

	if err := ingestor.reconcileStaleTasks(t.Context()); err != nil {
		t.Fatalf("reconcileStaleTasks: %v", err)
	}
	if got := publisher.count(); got != 0 {
		t.Fatalf("republished %d fresh tasks, want 0", got)
	}
}

// TestReconcileStaleTasksClaimsOnceAcrossIngestors proves the DB claim, not the
// process-local guard, keeps two ingestors from publishing the same task.
func TestReconcileStaleTasksClaimsOnceAcrossIngestors(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	installStatsQueue(t, idleBrokerStats(), nil)
	seedStaleScheduledTask(t, time.Hour)

	publisher := &recordingReconcilePublisher{}
	first := newUnitIngestor("test-ingestor-a", 1)
	first.ingestionTaskSvc.SetTaskPublisher(publisher)
	second := newUnitIngestor("test-ingestor-b", 1)
	second.ingestionTaskSvc.SetTaskPublisher(publisher)

	if err := first.reconcileStaleTasks(t.Context()); err != nil {
		t.Fatalf("first reconcileStaleTasks: %v", err)
	}
	if err := second.reconcileStaleTasks(t.Context()); err != nil {
		t.Fatalf("second reconcileStaleTasks: %v", err)
	}
	if got := publisher.count(); got != 1 {
		t.Fatalf("republished %d tasks across two ingestors, want 1", got)
	}
}

// TestBrokerIdleIgnoresWaitingPulls pins the trap that would otherwise make the
// recovery never fire: an idle dispatcher holds a pull, so waiting_count stays
// above zero with an empty queue.
func TestBrokerIdleIgnoresWaitingPulls(t *testing.T) {
	stats := idleBrokerStats()
	stats["waiting_count"] = "7"
	installStatsQueue(t, stats, nil)

	ingestor := newUnitIngestor("test-idle", 1)
	idle, err := ingestor.brokerIdle()
	if err != nil {
		t.Fatalf("brokerIdle: %v", err)
	}
	if !idle {
		t.Fatal("an empty queue must count as idle regardless of outstanding pulls")
	}
}

// TestBrokerIdleRejectsUnknownStats fails closed: a broker that reports no
// consumer, or cannot answer, must never trigger a republish.
func TestBrokerIdleRejectsUnknownStats(t *testing.T) {
	installStatsQueue(t, map[string]string{"consumer_count": "0", "pending_count": "0", "ack_pending_count": "0"}, nil)
	noConsumer := newUnitIngestor("test-no-consumer", 1)
	if idle, err := noConsumer.brokerIdle(); err != nil || idle {
		t.Fatalf("brokerIdle with no consumer = %v, %v; want false, nil", idle, err)
	}

	installStatsQueue(t, nil, errors.New("broker unavailable"))
	unavailable := newUnitIngestor("test-broker-error", 1)
	if idle, err := unavailable.brokerIdle(); err == nil || idle {
		t.Fatalf("brokerIdle on broker error = %v, %v; want false, error", idle, err)
	}
}
