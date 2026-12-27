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
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/testutil"
)

type hookClaimer struct {
	Claimer
	touchFn             func(ctx context.Context, datasetID, token string, ttl time.Duration) (bool, error)
	ackCalls, failCalls atomic.Int32
}

func (h *hookClaimer) TouchClaim(ctx context.Context, datasetID, token string, ttl time.Duration) (bool, error) {
	if h.touchFn != nil {
		return h.touchFn(ctx, datasetID, token, ttl)
	}
	return h.Claimer.TouchClaim(ctx, datasetID, token, ttl)
}

func (h *hookClaimer) Ack(ctx context.Context, datasetID, token string, acked []BacklogEntry) (int, error) {
	h.ackCalls.Add(1)
	return h.Claimer.Ack(ctx, datasetID, token, acked)
}

func (h *hookClaimer) FailClaim(ctx context.Context, datasetID, token, errMsg string, maxAttempts int, backoff time.Duration) (int, bool, error) {
	h.failCalls.Add(1)
	return h.Claimer.FailClaim(ctx, datasetID, token, errMsg, maxAttempts, backoff)
}

type blockingReader struct {
	fakeReader
	loadFn func(ctx context.Context, tenant, kb string, docIDs []string) (map[string][]kccommon.Product, error)
}

func (r *blockingReader) LoadDocProductsByDocs(ctx context.Context, tenant, kb string, docIDs []string) (map[string][]kccommon.Product, error) {
	if r.loadFn != nil {
		return r.loadFn(ctx, tenant, kb, docIDs)
	}
	return r.fakeReader.LoadDocProductsByDocs(ctx, tenant, kb, docIDs)
}

func (r *blockingReader) LoadDocumentWikiPagesBySlugs(context.Context, string, string, []string) ([]kccommon.Product, error) {
	return r.products, nil
}

func (r *blockingReader) LoadMergedWikiPages(context.Context, string, string) ([]kccommon.Product, error) {
	return nil, nil
}

func openLeaseCancelDB(t *testing.T, withScheduler bool) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")+"?_pragma=synchronous(OFF)"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	models := []any{&entity.PipelineOperationLog{}, &entity.IngestionTaskLog{}}
	if withScheduler {
		models = append(models, &entity.KnowledgeCompileDataset{}, &entity.KnowledgeCompileBacklog{}, &entity.KnowledgeCompileInflight{})
	}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func mustClaimWikiDoc(t *testing.T, sched interface {
	Publisher
	Claimer
}, event EventType) ClaimResult {
	t.Helper()
	if err := sched.Publish(t.Context(), "tenant-1", "kb-1", "doc-1", string(event), []string{"wiki"}, []string{kccommon.TaskTypeWiki}); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	cr, ok, err := sched.Claim(t.Context(), "kb-1")
	if err != nil || !ok {
		t.Fatalf("Claim = ok=%v err=%v", ok, err)
	}
	return cr
}

func newLeaseTestConsumer(claimer Claimer, db *gorm.DB, reader Reader, writer Writer, store wikiContributionStore) *Consumer {
	if writer == nil {
		writer = &fakeWriter{}
	}
	if store == nil {
		store = &memoryWikiContributionStore{items: map[string]wikiDocumentContribution{}}
	}
	c := NewConsumer(claimer, WithReader(reader), WithWriter(writer), withWikiContributionStore(store),
		WithDeduperFactory(func(context.Context, string) (Deduper, error) { return NewNoopDeduper(), nil }))
	c.db = db
	c.heartbeat = 5 * time.Millisecond
	return c
}

func waitClosed(t *testing.T, ch <-chan struct{}, msg string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal(msg)
	}
}

func latestTerminalEventMessage(t *testing.T, db *gorm.DB, token string) string {
	t.Helper()
	var ev entity.IngestionTaskLog
	if err := db.Where("pipeline_log_id = ? AND event_type = ?", datasetCompileLogID(token, kccommon.TaskTypeWiki), dao.EventTypeTerminal).
		Order("id DESC").First(&ev).Error; err != nil {
		t.Fatalf("load terminal event: %v", err)
	}
	return ev.Message
}

func TestProcessClaimCancelsBatchOnLeaseLoss(t *testing.T) {
	run := func(t *testing.T, db *gorm.DB, claimer *hookClaimer, cr ClaimResult, started chan struct{}, onStarted func()) {
		var canceled atomic.Bool
		reader := &blockingReader{loadFn: func(ctx context.Context, _, _ string, _ []string) (map[string][]kccommon.Product, error) {
			close(started)
			select {
			case <-ctx.Done():
				canceled.Store(true)
				return nil, ctx.Err()
			case <-time.After(2 * time.Second):
				return nil, errors.New("batch was not canceled")
			}
		}}
		c := newLeaseTestConsumer(claimer, db, reader, nil, nil)
		done := make(chan struct{})
		go func() { defer close(done); c.processClaim(t.Context(), cr) }()
		if onStarted != nil {
			waitClosed(t, started, "reader did not start")
			onStarted()
		}
		waitClosed(t, done, "processClaim blocked after lease loss")
		if !canceled.Load() || claimer.ackCalls.Load() != 0 || claimer.failCalls.Load() != 0 {
			t.Fatalf("canceled=%v acks=%d fails=%d, want true/0/0", canceled.Load(), claimer.ackCalls.Load(), claimer.failCalls.Load())
		}
	}

	t.Run("sql_cancel_inflight", func(t *testing.T) {
		db := openLeaseCancelDB(t, true)
		sched := newScheduler(db, nil, "worker-1", time.Minute)
		cr := mustClaimWikiDoc(t, sched, EventTypeCompleted)
		run(t, db, &hookClaimer{Claimer: sched}, cr, make(chan struct{}), func() {
			if err := sched.CancelInflight(t.Context(), "kb-1", ""); err != nil {
				t.Fatalf("CancelInflight: %v", err)
			}
		})
		if msg := latestTerminalEventMessage(t, db, cr.Token); !strings.Contains(msg, "lease was lost") {
			t.Fatalf("terminal event = %q, want lease-lost message", msg)
		}
	})

	t.Run("touch_error", func(t *testing.T) {
		base := NewFakeScheduler()
		cr := mustClaimWikiDoc(t, base, EventTypeCompleted)
		started := make(chan struct{})
		claimer := &hookClaimer{
			Claimer: base,
			touchFn: func(ctx context.Context, _, _ string, _ time.Duration) (bool, error) {
				select {
				case <-started:
					return false, errors.New("mysql connection lost")
				case <-ctx.Done():
					return false, ctx.Err()
				}
			},
		}
		run(t, nil, claimer, cr, started, nil)
	})
}

func TestProcessClaimHeartbeatLifecycle(t *testing.T) {
	t.Run("shutdown_not_misclassified", func(t *testing.T) {
		db := openLeaseCancelDB(t, false)
		for i := 0; i < 10; i++ {
			base := NewFakeScheduler()
			cr := mustClaimWikiDoc(t, base, EventTypeCompleted)
			touchEntered := make(chan struct{})
			var once sync.Once
			claimer := &hookClaimer{Claimer: base, touchFn: func(ctx context.Context, _, _ string, _ time.Duration) (bool, error) {
				once.Do(func() { close(touchEntered) })
				<-ctx.Done()
				return false, ctx.Err()
			}}
			reader := &blockingReader{loadFn: func(ctx context.Context, _, _ string, _ []string) (map[string][]kccommon.Product, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}}
			c := newLeaseTestConsumer(claimer, db, reader, nil, nil)
			runCtx, cancel := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() { defer close(done); c.processClaim(runCtx, cr) }()
			waitClosed(t, touchEntered, "TouchClaim did not start")
			cancel()
			waitClosed(t, done, "processClaim did not exit on shutdown")
			if msg := latestTerminalEventMessage(t, db, cr.Token); !strings.Contains(msg, "stopped during shutdown") {
				t.Fatalf("iter %d: terminal event = %q, want shutdown message", i, msg)
			}
		}
	})

	t.Run("completed_cancels_and_joins_heartbeat", func(t *testing.T) {
		base := NewFakeScheduler()
		cr := mustClaimWikiDoc(t, base, EventTypeCompleted)
		touchEntered, touchExited := make(chan struct{}), make(chan struct{})
		var once sync.Once
		claimer := &hookClaimer{Claimer: base, touchFn: func(ctx context.Context, _, _ string, _ time.Duration) (bool, error) {
			defer close(touchExited)
			once.Do(func() { close(touchEntered) })
			<-ctx.Done()
			return false, ctx.Err()
		}}
		reader := &blockingReader{loadFn: func(ctx context.Context, _, _ string, _ []string) (map[string][]kccommon.Product, error) {
			waitClosed(t, touchEntered, "TouchClaim did not start")
			return nil, nil
		}}
		c := newLeaseTestConsumer(claimer, nil, reader, nil, nil)
		done := make(chan struct{})
		go func() { defer close(done); c.processClaim(t.Context(), cr) }()
		waitClosed(t, done, "processClaim did not finish")
		select {
		case <-touchExited:
		default:
			t.Fatal("processClaim returned before in-flight TouchClaim exited")
		}
		if claimer.ackCalls.Load() != 1 || claimer.failCalls.Load() != 0 {
			t.Fatalf("acks=%d fails=%d, want 1/0", claimer.ackCalls.Load(), claimer.failCalls.Load())
		}
	})
}
