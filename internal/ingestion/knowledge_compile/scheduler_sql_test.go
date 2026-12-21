package knowledge_compile

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"ragflow/internal/entity"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func newSQLTestScheduler(t *testing.T) *mysqlScheduler {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	scheduler := newScheduler(db, nil, "worker", time.Minute)
	if err := scheduler.Provision(t.Context()); err != nil {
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
	late := WithSupersededRun(ctx)
	for _, id := range []string{"active", "disabled", "deleted", "deleting"} {
		if err := s.Publish(late, "tenant", "kb", id, string(EventTypeCompleted), []string{"tree", "wiki"}, []string{"wiki"}); err != nil {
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
		if EventType(entry.EventType) != want || !reflect.DeepEqual(entry.Variants, []string{"tree", "wiki"}) || !reflect.DeepEqual(entry.TaskTypes, []string{"wiki"}) {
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
