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

//go:build integration

package knowledge_compile

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/testutil"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func openCompileMySQL(t *testing.T, models ...any) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("RAGFLOW_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("RAGFLOW_TEST_MYSQL_DSN unset: requires an empty MySQL test database")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	for _, model := range models {
		if db.Migrator().HasTable(model) {
			t.Fatalf("%T already exists; this test requires an empty database", model)
		}
	}
	t.Cleanup(func() {
		for _, model := range models {
			if err := db.Migrator().DropTable(model); err != nil {
				t.Errorf("drop %T: %v", model, err)
			}
		}
	})
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestMySQLConcurrentFirstWikiMarks_Integration(t *testing.T) {
	db := openCompileMySQL(t, &entity.WikiDocumentDirty{})
	previous := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previous })

	// Let both transactions reach the first insert before either can write.
	// Locking lookups on the missing document used to deadlock on InnoDB.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var writers atomic.Int32
	ready := make(chan struct{})
	if err := db.Callback().Create().Before("gorm:create").Register("wait_for_both_marks", func(tx *gorm.DB) {
		if writers.Add(1) == 2 {
			close(ready)
		}
		select {
		case <-ready:
		case <-ctx.Done():
			tx.AddError(ctx.Err())
		}
	}); err != nil {
		t.Fatal(err)
	}

	errs := make(chan error, 2)
	go func() {
		user := permission.WithIdentity(ctx, "user", "tenant")
		errs <- MarkWikiDocumentDirty(user, "tenant", "kb", "doc", []string{"chunk-a"}, 7)
	}()
	go func() {
		errs <- MarkWikiDocumentDirty(ctx, "tenant", "kb", "doc", []string{"chunk-b"}, 3)
	}()
	for range 2 {
		if err := <-errs; err != nil {
			t.Errorf("mark dirty: %v", err)
		}
	}
	var row entity.WikiDocumentDirty
	if err := db.First(&row, "document_id = ?", "doc").Error; err != nil {
		t.Fatal(err)
	}
	if row.Revision != 2 || row.SourceVersion != 7 || row.Actor != "user" {
		t.Errorf("unexpected dirty row: %+v", row)
	}
	if got, want := parseDirtyChunkIDs(row.AffectedChunkIDs), []string{"chunk-a", "chunk-b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("affected chunks = %v, want %v", got, want)
	}
}

func TestMySQLSchedulerQueues_Integration(t *testing.T) {
	db := openCompileMySQL(t, &entity.KnowledgeCompileDataset{}, &entity.KnowledgeCompileBacklog{}, &entity.KnowledgeCompileInflight{})
	s := newScheduler(db, nil, "worker1", time.Minute)
	if err := s.Publish(t.Context(), "tenant", "kb", "first", "doc_completed", []string{"wiki"}, []string{"Wiki"}); err != nil {
		t.Fatal(err)
	}
	dryRun := db.Session(&gorm.Session{DryRun: true})
	if _, _, err := s.findClaimableID(t.Context(), dryRun, time.Now()); err != nil {
		t.Fatal(err)
	}

	const publishers = 4
	const eventsPerPublisher = 16
	errorsCh := make(chan error, publishers)
	var writers sync.WaitGroup
	for worker := 0; worker < publishers; worker++ {
		writers.Add(1)
		go func() {
			defer writers.Done()
			for event := 0; event < eventsPerPublisher; event++ {
				if err := s.Publish(t.Context(), "tenant", "kb", fmt.Sprintf("doc-%d-%d", worker, event), "doc_completed", []string{"wiki"}, []string{"Wiki"}); err != nil {
					errorsCh <- err
					return
				}
			}
		}()
	}
	writers.Wait()
	close(errorsCh)
	for err := range errorsCh {
		t.Fatal(err)
	}
	assertSQLQueueCounts(t, s, "kb", 65, 0)
	var entries []entity.KnowledgeCompileEntry
	if err := db.Table((entity.KnowledgeCompileBacklog{}).TableName()).Order("queue_position").Find(&entries).Error; err != nil {
		t.Fatal(err)
	}
	for i, entry := range entries {
		if entry.QueuePosition != int64(i+1) {
			t.Fatalf("concurrent publishers reused queue positions: %+v", entries)
		}
	}

	type claimOutcome struct {
		claim ClaimResult
		ok    bool
		err   error
	}
	start := make(chan struct{})
	claimed := make(chan claimOutcome, 2)
	for _, scheduler := range []*mysqlScheduler{s, newScheduler(db, nil, "worker2", time.Minute)} {
		go func() {
			<-start
			claim, ok, err := scheduler.TryClaim(t.Context())
			claimed <- claimOutcome{claim, ok, err}
		}()
	}
	close(start)
	var claim ClaimResult
	acquired := 0
	for range 2 {
		outcome := <-claimed
		if outcome.err != nil {
			t.Fatal(outcome.err)
		}
		if outcome.ok {
			acquired++
			claim = outcome.claim
		}
	}
	if acquired != 1 || len(claim.Entries) != defaultClaimBatch {
		t.Fatalf("concurrent claims: acquired=%d claim=%+v", acquired, claim)
	}
	assertSQLQueueCounts(t, s, "kb", 33, 32)
	if remaining, err := s.Ack(t.Context(), "kb", claim.Token, claim.Entries); err != nil || remaining != 33 {
		t.Fatalf("ack remaining=%d want=33 err=%v", remaining, err)
	}
	second, ok, err := s.TryClaim(t.Context())
	if err != nil || !ok || len(second.Entries) != defaultClaimBatch {
		t.Fatalf("second claim=%+v ok=%v err=%v", second, ok, err)
	}
	if remaining, err := s.Ack(t.Context(), "kb", second.Token, second.Entries); err != nil || remaining != 1 {
		t.Fatalf("second ack remaining=%d want=1 err=%v", remaining, err)
	}
	lastClaim, ok, err := s.TryClaim(t.Context())
	if err != nil || !ok || len(lastClaim.Entries) != 1 {
		t.Fatalf("last claim=%+v ok=%v err=%v", lastClaim, ok, err)
	}
	if err := db.Model(&entity.KnowledgeCompileDataset{}).Where("dataset_id = ?", "kb").
		Update("claim_expires_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	recovered, ok, err := s.TryClaim(t.Context())
	if err != nil || !ok || recovered.Token == lastClaim.Token || !reflect.DeepEqual(recovered.Entries, lastClaim.Entries) {
		t.Fatalf("recovered=%+v previous=%+v ok=%v err=%v", recovered, lastClaim, ok, err)
	}
	if _, err := s.Ack(t.Context(), "kb", lastClaim.Token, lastClaim.Entries); !errors.Is(err, ErrClaimTokenMismatch) {
		t.Fatalf("stale acknowledgment error=%v", err)
	}
	if _, err := s.Ack(t.Context(), "kb", recovered.Token, recovered.Entries); err != nil {
		t.Fatal(err)
	}
	assertSQLQueueCounts(t, s, "kb", 0, 0)
}
