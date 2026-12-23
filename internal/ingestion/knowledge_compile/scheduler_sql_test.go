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

package knowledge_compile

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"ragflow/internal/entity"
	"ragflow/internal/testutil"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func newSQLTestScheduler(t *testing.T) *mysqlScheduler {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	scheduler := newScheduler(db, nil, "worker", time.Minute)
	if err := db.AutoMigrate(&entity.KnowledgeCompileDataset{}, &entity.KnowledgeCompileBacklog{}, &entity.KnowledgeCompileInflight{}); err != nil {
		t.Fatal(err)
	}
	return scheduler
}

func assertSQLQueueCounts(t *testing.T, s *mysqlScheduler, datasetID string, backlog, inflight int64) {
	t.Helper()
	for _, queue := range []struct {
		model interface{}
		want  int64
	}{
		{&entity.KnowledgeCompileBacklog{}, backlog},
		{&entity.KnowledgeCompileInflight{}, inflight},
	} {
		var count int64
		if err := s.db.Model(queue.model).Where("dataset_id = ?", datasetID).Count(&count).Error; err != nil || count != queue.want {
			t.Fatalf("%T count=%d want=%d err=%v", queue.model, count, queue.want, err)
		}
	}
}

func TestSQLSchedulerSupersededRunSurvivesFailedStatusReads(t *testing.T) {
	s := newSQLTestScheduler(t)
	if err := s.db.AutoMigrate(&entity.Document{}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	for _, id := range []string{"active", "disabled", "deleted", "deleting"} {
		status := "1"
		if err := s.db.Create(&entity.Document{ID: id, KbID: "kb", Status: &status, ParserConfig: entity.JSONMap{}}).Error; err != nil {
			t.Fatal(err)
		}
	}
	// A deletion can reach the queue while the document row is still visible.
	if err := s.Publish(ctx, "tenant", "kb", "deleting", string(EventTypeDeleted), []string{"wiki"}, nil); err != nil {
		t.Fatal(err)
	}
	unavailable := true
	reads := 0
	if err := s.db.Callback().Query().Before("gorm:query").Register("fail_status_read", func(tx *gorm.DB) {
		if tx.Statement.Table == (entity.Document{}).TableName() {
			reads++
			if unavailable {
				tx.AddError(errors.New("status unavailable"))
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"active", "disabled", "deleted", "deleting"} {
		if err := s.Publish(ctx, "tenant", "kb", id, string(eventTypeReconcile), []string{"tree", "wiki"}, []string{"wiki"}); err != nil {
			t.Fatal(err)
		}
	}
	assertSQLQueueCounts(t, s, "kb", 5, 0)
	if reads != 0 {
		t.Fatal("the publisher checked availability before the durable handoff")
	}

	claim, ok, err := s.Claim(ctx, "kb")
	if err != nil || !ok || len(claim.Entries) != 5 {
		t.Fatalf("claim=%+v ok=%v err=%v", claim, ok, err)
	}
	consumer := &Consumer{db: s.db}
	if err := consumer.processBatch(ctx, "tenant", "kb", claim.Token, claim.Entries, nil); err == nil || !strings.Contains(err.Error(), "status unavailable") {
		t.Fatalf("availability failure should leave work for retry, got %v", err)
	}
	assertSQLQueueCounts(t, s, "kb", 0, 5)
	if err := s.CancelInflight(ctx, "kb", claim.Token); err != nil {
		t.Fatal(err)
	}
	assertSQLQueueCounts(t, s, "kb", 5, 0)
	unavailable = false
	if err := s.db.Model(&entity.Document{}).Where("id = ?", "disabled").Update("status", "0").Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Delete(&entity.Document{}, "id = ?", "deleted").Error; err != nil {
		t.Fatal(err)
	}

	claim, ok, err = s.Claim(ctx, "kb")
	if err != nil || !ok || len(claim.Entries) != 5 {
		t.Fatalf("reclaim=%+v ok=%v err=%v", claim, ok, err)
	}
	resolved, err := consumer.resolveReconciliations(ctx, "kb", claim.Entries)
	if err != nil {
		t.Fatal(err)
	}
	if reads != 2 {
		t.Fatalf("got %d document reads, want one per attempt", reads)
	}
	for i, want := range []EventType{EventTypeCompleted, EventTypeDisabled, EventTypeDeleted, EventTypeDeleted} {
		entry := resolved[i+1]
		wantVariants := []string{"tree", "wiki"}
		if want == EventTypeCompleted {
			wantVariants = nil // no stale filter on current products
		}
		if EventType(entry.EventType) != want || !reflect.DeepEqual(entry.Variants, wantVariants) || !reflect.DeepEqual(entry.TaskTypes, []string{"wiki"}) {
			t.Errorf("resolved entry=%+v, want %s with routing intact", entry, want)
		}
	}
	// Ack matches the original (doc_id, event_type) pair in the inflight queue.
	if _, err := s.Ack(ctx, "kb", claim.Token, claim.Entries); err != nil {
		t.Fatal(err)
	}
	assertSQLQueueCounts(t, s, "kb", 0, 0)
}

func TestSQLReconciliationCannotReviveDeletedDocument(t *testing.T) {
	s := newSQLTestScheduler(t)
	if err := s.db.AutoMigrate(&entity.Document{}); err != nil {
		t.Fatal(err)
	}
	status := "1"
	if err := s.db.Create(&entity.Document{ID: "doc", KbID: "kb", Status: &status, ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatal(err)
	}
	c := &Consumer{db: s.db, tombs: map[string]map[string]uint64{"kb": {"doc": 1}}}
	late := BacklogEntry{DocID: "doc", EventType: string(eventTypeReconcile)}
	for _, tc := range []struct {
		name     string
		previous EventType
		want     EventType
	}{
		{"previously deleted", "", EventTypeDeleted},
		{"disable pending", EventTypeDisabled, EventTypeDisabled},
		{"explicitly reingested", EventTypeCompleted, EventTypeCompleted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries := []BacklogEntry{late}
			if tc.previous != "" {
				entries = []BacklogEntry{{DocID: "doc", EventType: string(tc.previous)}, late}
			}
			got, err := c.resolveReconciliations(t.Context(), "kb", entries)
			if err != nil {
				t.Fatal(err)
			}
			if got[len(got)-1].EventType != string(tc.want) {
				t.Fatalf("got %+v, want %s", got, tc.want)
			}
		})
	}
}

func TestReconciliationDoesNotFilterReplacementProducts(t *testing.T) {
	s := newSQLTestScheduler(t)
	if err := s.db.AutoMigrate(&entity.Document{}); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&entity.Document{ID: "doc", KbID: "kb", ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatal(err)
	}
	c := &Consumer{db: s.db}
	late := BacklogEntry{DocID: "doc", EventType: string(eventTypeReconcile), Variants: []string{"wiki"}}
	current := BacklogEntry{DocID: "doc", EventType: string(EventTypeCompleted), Variants: []string{"tree"}}
	for _, tc := range []struct {
		name    string
		entries []BacklogEntry
		want    []string
	}{
		{"same batch", []BacklogEntry{current, late}, current.Variants},
		{"later batch", []BacklogEntry{late}, nil},
		{"newer completion last", []BacklogEntry{late, current}, current.Variants},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := c.resolveReconciliations(t.Context(), "kb", tc.entries)
			if err != nil {
				t.Fatal(err)
			}
			last := got[len(got)-1]
			if last.EventType != string(EventTypeCompleted) || !reflect.DeepEqual(last.Variants, tc.want) {
				t.Fatalf("winning routing = %+v, want %v", last, tc.want)
			}
			if late.Variants[0] != "wiki" {
				t.Fatal("mutated the claim")
			}
		})
	}
}

func TestHandoffCommitsOnceWithTheBacklog(t *testing.T) {
	s := newSQLTestScheduler(t)
	if err := s.db.AutoMigrate(&entity.IngestionTaskLog{}, &entity.IngestionTask{}); err != nil {
		t.Fatal(err)
	}
	oldPublisher, oldClaimer := defaultPublisher, defaultClaimer
	t.Cleanup(func() { defaultPublisher, defaultClaimer = oldPublisher, oldClaimer })
	SetScheduler(s)
	ctx := t.Context()
	const taskID = "task"
	replacement := "replacement"
	if err := s.db.Create(&entity.IngestionTask{ID: taskID, DocumentID: "doc", DatasetID: "kb", PipelineLogID: &replacement, Schema: entity.JSONMap{}}).Error; err != nil {
		t.Fatal(err)
	}
	h := CompileHandoff{RunID: "first", DatasetID: "kb", TenantID: "tenant", DocID: "doc", Variants: []string{"wiki"}, TaskTypes: []string{"Wiki"}}
	for range 2 {
		if err := SaveHandoff(ctx, s.db, taskID, h); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.db.Create(&entity.IngestionTaskLog{TaskID: taskID, PipelineLogID: &replacement, Checkpoint: entity.JSONMap{}, Message: "running"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := ResumeHandoff(ctx, s.db, taskID, "replacement"); err != nil {
		t.Fatal(err)
	}
	assertSQLQueueCounts(t, s, "kb", 0, 0)
	// Fail between appending the entry and consuming the intent. They
	// must roll back together, including the new dataset scheduler row.
	failDelete := true
	if err := s.db.Callback().Delete().Before("gorm:delete").Register("fail_handoff_delete", func(tx *gorm.DB) {
		if failDelete && tx.Statement.Table == (entity.IngestionTaskLog{}).TableName() {
			tx.AddError(errors.New("handoff delete failed"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := ResumeHandoff(ctx, s.db, taskID, h.RunID); err == nil || !strings.Contains(err.Error(), "handoff delete failed") {
		t.Fatalf("handoff error=%v", err)
	}
	assertSQLQueueCounts(t, s, "kb", 0, 0)
	failDelete = false
	for range 2 {
		if err := ResumeHandoff(ctx, s.db, taskID, h.RunID); err != nil {
			t.Fatal(err)
		}
	}
	assertSQLQueueCounts(t, s, "kb", 1, 0)
	var pending int64
	if err := s.db.Model(&entity.IngestionTaskLog{}).Where("pipeline_log_id IS NULL").Count(&pending).Error; err != nil || pending != 0 {
		t.Fatalf("pending=%d err=%v", pending, err)
	}
	var kept entity.IngestionTaskLog
	if err := s.db.Where("pipeline_log_id = ?", replacement).First(&kept).Error; err != nil || kept.Message != "running" {
		t.Fatalf("replacement history: %+v err=%v", kept, err)
	}
	claim, ok, err := s.Claim(ctx, "kb")
	if err != nil || !ok || len(claim.Entries) != 1 {
		t.Fatalf("claim=%+v ok=%v err=%v", claim, ok, err)
	}
	entry := claim.Entries[0]
	if entry.DocID != h.DocID || entry.EventType != string(eventTypeReconcile) || !reflect.DeepEqual(entry.Variants, h.Variants) || !reflect.DeepEqual(entry.TaskTypes, h.TaskTypes) {
		t.Fatalf("handoff routing changed: %+v", entry)
	}
}

func TestSQLSchedulerPreservesDuplicatesAndClosedBatches(t *testing.T) {
	s := newSQLTestScheduler(t)
	s.claimBatchSize = 2
	entries := []BacklogEntry{
		{DocID: "same", EventType: "doc_completed", Variants: []string{"wiki"}, TaskTypes: []string{"Wiki"}},
		{DocID: "same", EventType: "doc_completed", Variants: []string{"wiki"}, TaskTypes: []string{"Wiki"}},
		{DocID: "same", EventType: "doc_deleted", Variants: []string{"wiki"}, TaskTypes: []string{"Wiki"}},
	}
	for _, entry := range entries {
		if err := s.Publish(t.Context(), "tenant", "kb", entry.DocID, entry.EventType, entry.Variants, entry.TaskTypes); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Publish(t.Context(), "other-tenant", "other-kb", "same", "doc_completed", nil, nil); err != nil {
		t.Fatal(err)
	}
	first, ok, err := s.Claim(t.Context(), "kb")
	if err != nil || !ok || !reflect.DeepEqual(first.Entries, entries[:2]) {
		t.Fatalf("claim=%+v ok=%v err=%v", first, ok, err)
	}
	assertSQLQueueCounts(t, s, "kb", 1, 2)
	if _, acquired, err := s.Claim(t.Context(), "kb"); err != nil || acquired {
		t.Fatalf("live dataset was claimed twice: acquired=%v err=%v", acquired, err)
	}
	if _, err := s.Ack(t.Context(), "kb", "stale-token", first.Entries); !errors.Is(err, ErrClaimTokenMismatch) {
		t.Fatalf("stale ack error=%v", err)
	}
	assertSQLQueueCounts(t, s, "kb", 1, 2)
	// A new completion for the same document must survive acknowledgment of
	// the earlier completions, even when all event fields are identical.
	if err := s.Publish(t.Context(), "tenant", "kb", "same", "doc_completed", []string{"wiki"}, []string{"Wiki"}); err != nil {
		t.Fatal(err)
	}
	if remaining, err := s.Ack(t.Context(), "kb", first.Token, first.Entries); err != nil || remaining != 2 {
		t.Fatalf("ack remaining=%d err=%v", remaining, err)
	}
	assertSQLQueueCounts(t, s, "kb", 2, 0)
	second, ok, err := s.Claim(t.Context(), "kb")
	want := []BacklogEntry{entries[2], entries[0]}
	if err != nil || !ok || !reflect.DeepEqual(second.Entries, want) {
		t.Fatalf("second claim=%+v want=%+v ok=%v err=%v", second, want, ok, err)
	}
	if _, err := s.Ack(t.Context(), "kb", second.Token, second.Entries); err != nil {
		t.Fatal(err)
	}
	assertSQLQueueCounts(t, s, "kb", 0, 0)
	assertSQLQueueCounts(t, s, "other-kb", 1, 0)
	row, err := s.loadRow(t.Context(), "kb")
	if err != nil || row.State != DatasetStateCompleted || row.LastCompletedAt == nil || row.ClaimToken != "" {
		t.Fatalf("completed row=%+v err=%v", row, err)
	}
}

func TestSQLSchedulerCancellationAndExpiredLeaseRecovery(t *testing.T) {
	s := newSQLTestScheduler(t)
	if err := s.Publish(t.Context(), "tenant", "kb", "first", "doc_completed", []string{"structure"}, []string{"Graph"}); err != nil {
		t.Fatal(err)
	}
	first, ok, err := s.TryClaim(t.Context())
	if err != nil || !ok {
		t.Fatalf("claim ok=%v err=%v", ok, err)
	}
	if err := s.Publish(t.Context(), "tenant", "kb", "new", "doc_deleted", []string{"wiki"}, []string{"Wiki"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelInflight(t.Context(), "kb", first.Token); err != nil {
		t.Fatal(err)
	}
	assertSQLQueueCounts(t, s, "kb", 2, 0)
	second, ok, err := s.TryClaim(t.Context())
	if err != nil || !ok || len(second.Entries) != 2 || second.Entries[0].DocID != "new" || second.Entries[1].DocID != "first" {
		t.Fatalf("cancel must append inflight after backlog: claim=%+v ok=%v err=%v", second, ok, err)
	}
	if err := s.db.Model(&entity.KnowledgeCompileDataset{}).Where("dataset_id = ?", "kb").
		Update("claim_expires_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	third, ok, err := s.TryClaim(t.Context())
	if err != nil || !ok || third.Token == second.Token || !reflect.DeepEqual(third.Entries, second.Entries) {
		t.Fatalf("reclaim=%+v previous=%+v ok=%v err=%v", third, second, ok, err)
	}
	if _, err := s.Ack(t.Context(), "kb", second.Token, second.Entries); !errors.Is(err, ErrClaimTokenMismatch) {
		t.Fatalf("expired worker ack error=%v", err)
	}
	if _, err := s.Ack(t.Context(), "kb", third.Token, third.Entries); err != nil {
		t.Fatal(err)
	}
	assertSQLQueueCounts(t, s, "kb", 0, 0)
}

func TestSQLSchedulerClaimRollsBackQueueMoveOnFailure(t *testing.T) {
	s := newSQLTestScheduler(t)
	if err := s.Publish(t.Context(), "tenant", "kb", "doc", "doc_completed", nil, nil); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("queue delete failed")
	if err := s.db.Callback().Delete().Before("gorm:delete").Register("fail_backlog_delete", func(tx *gorm.DB) {
		if tx.Statement.Table == (entity.KnowledgeCompileBacklog{}).TableName() {
			tx.AddError(failure)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Claim(t.Context(), "kb"); !errors.Is(err, failure) {
		t.Fatalf("claim error=%v want=%v", err, failure)
	}
	assertSQLQueueCounts(t, s, "kb", 1, 0)
	row, err := s.loadRow(t.Context(), "kb")
	if err != nil || row.ClaimToken != "" || row.State != DatasetStatePending {
		t.Fatalf("failed claim changed lease: row=%+v err=%v", row, err)
	}
}

// A worker whose lease expired may still be running. CancelInflight must clear
// the token even then, otherwise that worker passes the write-lock token check
// and repopulates the store after the rebuild clears it.
func TestSQLSchedulerCancelInflightClearsExpiredClaim(t *testing.T) {
	s := newSQLTestScheduler(t)
	if err := s.Publish(t.Context(), "tenant", "kb", "doc", "doc_completed", []string{"structure"}, []string{"Graph"}); err != nil {
		t.Fatal(err)
	}
	claim, ok, err := s.TryClaim(t.Context())
	if err != nil || !ok {
		t.Fatalf("claim ok=%v err=%v", ok, err)
	}
	if err := s.db.Model(&entity.KnowledgeCompileDataset{}).Where("dataset_id = ?", "kb").
		Update("claim_expires_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}

	if err := s.CancelInflight(t.Context(), "kb", claim.Token); err != nil {
		t.Fatalf("CancelInflight: %v", err)
	}

	row, err := s.loadRow(t.Context(), "kb")
	if err != nil {
		t.Fatalf("load row: %v", err)
	}
	if row.ClaimToken != "" || row.ClaimOwner != "" || row.ClaimExpiresAt != nil {
		t.Fatalf("expired claim not revoked: token=%q owner=%q expires=%v", row.ClaimToken, row.ClaimOwner, row.ClaimExpiresAt)
	}
	if row.State != DatasetStatePending {
		t.Fatalf("state = %s, want pending", row.State)
	}
	assertSQLQueueCounts(t, s, "kb", 1, 0)
}
