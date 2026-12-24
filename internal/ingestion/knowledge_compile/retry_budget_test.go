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
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/testutil"
)

func TestFakeSchedulerFailClaimCapsAttempts(t *testing.T) {
	ctx := context.Background()
	f := NewFakeScheduler()
	if err := f.Publish(ctx, "tenant", "kb", "doc", "doc_completed", nil, nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	cr, ok, err := f.Claim(ctx, "kb")
	if err != nil || !ok {
		t.Fatalf("Claim #1 = ok=%v err=%v", ok, err)
	}
	attempt, terminal, err := f.FailClaim(ctx, "kb", cr.Token, "boom", 2, 0)
	if err != nil || attempt != 1 || terminal {
		t.Fatalf("FailClaim #1 = attempt=%d terminal=%v err=%v", attempt, terminal, err)
	}
	cr, ok, err = f.Claim(ctx, "kb")
	if err != nil || !ok {
		t.Fatalf("Claim #2 = ok=%v err=%v", ok, err)
	}
	attempt, terminal, err = f.FailClaim(ctx, "kb", cr.Token, "boom", 2, 0)
	if err != nil || attempt != 2 || !terminal {
		t.Fatalf("FailClaim #2 = attempt=%d terminal=%v err=%v", attempt, terminal, err)
	}
	if _, ok, _ := f.Claim(ctx, "kb"); ok {
		t.Fatal("failed dataset must not be claimed automatically")
	}
	if _, ok, _ := f.TryClaim(ctx); ok {
		t.Fatal("TryClaim must skip a failed dataset")
	}
	// New work resets the retry budget and allows another attempt.
	if err := f.Publish(ctx, "tenant", "kb", "doc", "doc_completed", nil, nil); err != nil {
		t.Fatalf("Publish after failure: %v", err)
	}
	if _, ok, err := f.Claim(ctx, "kb"); err != nil || !ok {
		t.Fatalf("Claim after new work = ok=%v err=%v", ok, err)
	}
}

func TestFakeSchedulerFailClaimAppliesBackoff(t *testing.T) {
	ctx := context.Background()
	f := NewFakeScheduler()
	if err := f.Publish(ctx, "tenant", "kb", "doc", "doc_completed", nil, nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	cr, ok, _ := f.Claim(ctx, "kb")
	if !ok {
		t.Fatal("initial Claim failed")
	}
	if _, terminal, err := f.FailClaim(ctx, "kb", cr.Token, "boom", 3, time.Hour); err != nil || terminal {
		t.Fatalf("FailClaim = terminal=%v err=%v", terminal, err)
	}
	if _, ok, _ := f.Claim(ctx, "kb"); ok {
		t.Fatal("claim succeeded during retry backoff window")
	}
	// Expire the backoff window; the batch becomes claimable again.
	f.mu.Lock()
	f.rows["kb"].expires = nil
	f.mu.Unlock()
	if _, ok, err := f.Claim(ctx, "kb"); err != nil || !ok {
		t.Fatalf("Claim after backoff = ok=%v err=%v", ok, err)
	}
}

func TestWikiDirtyWorkerRetryCapAndReset(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.WikiDocumentDirty{}, &entity.KnowledgeCompileDataset{}); err != nil {
		t.Fatalf("migrate dirty table: %v", err)
	}
	previousDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previousDB })

	previousCompiler := wikiDirtyCompilerState.compiler
	SetWikiDirtyCompiler(func(context.Context, WikiDirtyRequest) error {
		return errors.New("compile failed")
	})
	t.Cleanup(func() { SetWikiDirtyCompiler(previousCompiler) })

	if err := MarkWikiDocumentDirtyNow(t.Context(), "tenant", "dataset", "document", []string{"c1"}, 0); err != nil {
		t.Fatalf("mark dirty: %v", err)
	}
	for attempt := 1; attempt <= wikiDirtyMaxAttempts; attempt++ {
		row, ok, err := claimWikiDirty(t.Context(), db, "worker")
		if err != nil || !ok {
			t.Fatalf("claim #%d = ok=%v err=%v", attempt, ok, err)
		}
		processWikiDirty(t.Context(), db, "worker", row)
		var stored entity.WikiDocumentDirty
		if err := db.First(&stored, "document_id = ?", "document").Error; err != nil {
			t.Fatalf("load row: %v", err)
		}
		if stored.AttemptCount != attempt {
			t.Fatalf("attempt_count = %d, want %d", stored.AttemptCount, attempt)
		}
		if attempt < wikiDirtyMaxAttempts {
			if stored.State != entity.WikiDirtyStatePending {
				t.Fatalf("state after attempt %d = %q, want pending", attempt, stored.State)
			}
			if err := db.Model(&entity.WikiDocumentDirty{}).Where("document_id = ?", "document").
				Update("run_after", time.Now().Add(-time.Second)).Error; err != nil {
				t.Fatalf("fast-forward run_after: %v", err)
			}
		} else if stored.State != entity.WikiDirtyStateFailed {
			t.Fatalf("state after final attempt = %q, want failed", stored.State)
		}
	}
	if _, ok, err := claimWikiDirty(t.Context(), db, "worker"); err != nil || ok {
		t.Fatalf("failed dirty row claimed again: ok=%v err=%v", ok, err)
	}
	// A new mutation resets the attempt budget and re-queues the row.
	if err := MarkWikiDocumentDirtyNow(t.Context(), "tenant", "dataset", "document", []string{"c2"}, 0); err != nil {
		t.Fatalf("re-mark dirty: %v", err)
	}
	var reset entity.WikiDocumentDirty
	if err := db.First(&reset, "document_id = ?", "document").Error; err != nil {
		t.Fatalf("load reset row: %v", err)
	}
	if reset.State != entity.WikiDirtyStatePending || reset.AttemptCount != 0 {
		t.Fatalf("reset row = state=%q attempts=%d, want pending/0", reset.State, reset.AttemptCount)
	}
	if _, ok, err := claimWikiDirty(t.Context(), db, "worker"); err != nil || !ok {
		t.Fatalf("claim after re-mark = ok=%v err=%v", ok, err)
	}
}

func TestConsumerFailureUsesFailClaimRetryBudget(t *testing.T) {
	ctx := context.Background()
	f := NewFakeScheduler()
	if err := f.Publish(ctx, "tenant", "kb", "doc", string(EventTypeCompleted), []string{"wiki"}, nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	consumer := NewConsumer(f)
	consumer.maxClaimAttempts = 2
	consumer.claimRetryBackoff = 0

	cr, ok, err := f.Claim(ctx, "kb")
	if err != nil || !ok {
		t.Fatalf("Claim #1 = ok=%v err=%v", ok, err)
	}
	consumer.processClaim(ctx, cr)
	f.mu.Lock()
	row := f.rows["kb"]
	firstAttempt, firstState := row.retryCount, row.state
	f.mu.Unlock()
	if firstAttempt != 1 || firstState != DatasetStatePending {
		t.Fatalf("after first failure: attempt=%d state=%q, want 1/pending", firstAttempt, firstState)
	}

	cr, ok, err = f.Claim(ctx, "kb")
	if err != nil || !ok {
		t.Fatalf("Claim #2 = ok=%v err=%v", ok, err)
	}
	consumer.processClaim(ctx, cr)
	f.mu.Lock()
	row = f.rows["kb"]
	secondAttempt, secondState := row.retryCount, row.state
	f.mu.Unlock()
	if secondAttempt != 2 || secondState != DatasetStateFailed {
		t.Fatalf("after second failure: attempt=%d state=%q, want 2/failed", secondAttempt, secondState)
	}
	if _, ok, _ := f.Claim(ctx, "kb"); ok {
		t.Fatal("terminal failed dataset was claimed again")
	}
}

func TestFakeSchedulerPublishPreservesLiveLeaseAfterFailure(t *testing.T) {
	ctx := context.Background()
	f := NewFakeScheduler()
	expires := time.Now().Add(time.Hour)
	f.mu.Lock()
	f.rows["kb"] = &fakeRow{
		tenant: "tenant", state: DatasetStateFailed, retryCount: 2, errorMsg: "exhausted",
		expires: &expires, owner: RestoreLeaseOwnerPrefix + "token", token: "token",
	}
	f.mu.Unlock()

	if err := f.Publish(ctx, "tenant", "kb", "doc", string(EventTypeCompleted), []string{"wiki"}, nil); err != nil {
		t.Fatalf("Publish after failure: %v", err)
	}
	f.mu.Lock()
	row := f.rows["kb"]
	state, retryCount, errMsg, gotExpires := row.state, row.retryCount, row.errorMsg, row.expires
	f.mu.Unlock()
	if state != DatasetStatePending || retryCount != 0 || errMsg != "" {
		t.Fatalf("published row = state=%q retry=%d error=%q, want pending/0/empty", state, retryCount, errMsg)
	}
	if gotExpires == nil || !gotExpires.Equal(expires) {
		t.Fatalf("published row expiry = %v, want preserved %v", gotExpires, expires)
	}
	if _, ok, err := f.Claim(ctx, "kb"); err != nil || ok {
		t.Fatalf("Claim under preserved lease = ok=%v err=%v, want skipped", ok, err)
	}
}
