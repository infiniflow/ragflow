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
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/testutil"
)

// TestIsLeaseConflictSeparatesContentionFromAFailure pins what the restore reports
// as a conflict. A lock wait, a deadlock or a row another writer inserted between
// the lookup and the insert are things to retry; a refused connection or bad
// credentials are not, and calling them conflicts would send the user to wait for
// an operation that is not running.
func TestIsLeaseConflictSeparatesContentionFromAFailure(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"duplicate row", gorm.ErrDuplicatedKey, true},
		{"lock wait timeout", &mysql.MySQLError{Number: 1205}, true},
		{"deadlock", &mysql.MySQLError{Number: 1213}, true},
		{"access denied", &mysql.MySQLError{Number: 1045}, false},
		{"connection refused", errors.New("dial tcp: connection refused"), false},
		{"no error", nil, false},
	}
	for _, tc := range cases {
		if got := isLeaseConflict(tc.err); got != tc.want {
			t.Fatalf("%s: isLeaseConflict = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func openLeaseTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.KnowledgeCompileDataset{}, &entity.KnowledgeCompileWriteLock{}, &entity.KnowledgeCompileBacklog{},
		&entity.KnowledgeCompileInflight{}); err != nil {
		t.Fatalf("migrate the compile tables: %v", err)
	}
	previousDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previousDB })
	return db
}

// TestRestoreLeaseOccupiesTheDatasetAndReleasesIt pins the three things the
// scheduler relies on: the lease it reads is claim_expires_at, the batch a worker
// had in flight is requeued rather than stranded, and releasing it returns the
// dataset to the state its backlog implies.
func TestRestoreLeaseOccupiesTheDatasetAndReleasesIt(t *testing.T) {
	db := openLeaseTestDB(t)
	if err := db.Create(&entity.KnowledgeCompileInflight{
		DatasetID: "ds-1", DocID: "doc-inflight", QueuePosition: 1, EventType: "chunk",
		Variants: []string{}, TaskTypes: []string{},
	}).Error; err != nil {
		t.Fatalf("seed an inflight batch: %v", err)
	}

	token, err := BeginRestoreLease(t.Context(), "ds-1", time.Minute)
	if err != nil {
		t.Fatalf("BeginRestoreLease: %v", err)
	}
	if token == "" {
		t.Fatal("BeginRestoreLease returned no token")
	}

	var row entity.KnowledgeCompileDataset
	if err := db.First(&row, "dataset_id = ?", "ds-1").Error; err != nil {
		t.Fatalf("load the dataset row: %v", err)
	}
	if !strings.HasPrefix(row.ClaimOwner, RestoreLeaseOwnerPrefix) {
		t.Fatalf("claim owner = %q, want the restore prefix", row.ClaimOwner)
	}
	if row.ClaimToken != token {
		t.Fatalf("claim token = %q, want %q", row.ClaimToken, token)
	}
	if row.ClaimExpiresAt == nil || !row.ClaimExpiresAt.After(time.Now()) {
		t.Fatalf("claim expiry = %v, want a live lease", row.ClaimExpiresAt)
	}

	// The worker's batch is back in the queue: the restore is about to rewrite what
	// that batch would have produced.
	var inflight int64
	if err := db.Model(&entity.KnowledgeCompileInflight{}).Where("dataset_id = ?", "ds-1").Count(&inflight).Error; err != nil {
		t.Fatalf("count inflight rows: %v", err)
	}
	if inflight != 0 {
		t.Fatalf("inflight rows = %d, want the batch requeued", inflight)
	}
	var backlog int64
	if err := db.Model(&entity.KnowledgeCompileBacklog{}).Where("dataset_id = ?", "ds-1").Count(&backlog).Error; err != nil {
		t.Fatalf("count backlog rows: %v", err)
	}
	if backlog != 1 {
		t.Fatalf("backlog rows = %d, want the requeued document", backlog)
	}

	// A touch with the right token extends the lease; one with a foreign token does
	// not, which is how the caller notices the exclusion was lost.
	renewed, err := TouchRestoreLease(t.Context(), "ds-1", token, time.Minute)
	if err != nil || !renewed {
		t.Fatalf("TouchRestoreLease = %v, %v; want the lease renewed", renewed, err)
	}
	renewed, err = TouchRestoreLease(t.Context(), "ds-1", "other-token", time.Minute)
	if err != nil {
		t.Fatalf("TouchRestoreLease with a foreign token: %v", err)
	}
	if renewed {
		t.Fatal("a foreign token renewed the lease")
	}

	if err := EndRestoreLease(t.Context(), "ds-1", token); err != nil {
		t.Fatalf("EndRestoreLease: %v", err)
	}
	var released entity.KnowledgeCompileDataset
	if err := db.First(&released, "dataset_id = ?", "ds-1").Error; err != nil {
		t.Fatalf("load the released row: %v", err)
	}
	if released.ClaimOwner != "" || released.ClaimToken != "" || released.ClaimExpiresAt != nil {
		t.Fatalf("released row still holds a lease: %#v", released)
	}
	if released.State != DatasetStatePending {
		t.Fatalf("state after release = %q, want pending while the backlog is not empty", released.State)
	}
}

// TestEndRestoreLeaseLeavesAForeignLeaseAlone pins that a restore whose lease
// lapsed and was claimed by someone else does not unlock that someone.
func TestEndRestoreLeaseLeavesAForeignLeaseAlone(t *testing.T) {
	db := openLeaseTestDB(t)
	if err := db.Create(&entity.KnowledgeCompileDataset{
		DatasetID: "ds-1", State: DatasetStateRunning, ClaimOwner: "worker", ClaimToken: "worker-token",
	}).Error; err != nil {
		t.Fatalf("seed a claimed dataset: %v", err)
	}

	if err := EndRestoreLease(t.Context(), "ds-1", "stale-restore-token"); err != nil {
		t.Fatalf("EndRestoreLease: %v", err)
	}
	var row entity.KnowledgeCompileDataset
	if err := db.First(&row, "dataset_id = ?", "ds-1").Error; err != nil {
		t.Fatalf("load the dataset row: %v", err)
	}
	if row.ClaimToken != "worker-token" {
		t.Fatalf("claim token = %q, want the worker's lease untouched", row.ClaimToken)
	}
}

// TestExpiredRestoreLeaseLetsTheSchedulerClaimAgain pins the crash path: a restore
// that dies without releasing leaves a lease, and the scheduler has to pick the
// dataset up by itself once the lease lapses. The scheduler decides from
// claim_expires_at alone, so this also pins that the token and owner are not a
// second gate.
func TestExpiredRestoreLeaseLetsTheSchedulerClaimAgain(t *testing.T) {
	db := openLeaseTestDB(t)
	if err := db.Create(&entity.KnowledgeCompileBacklog{
		DatasetID: "ds-1", DocID: "doc-a", QueuePosition: 1, EventType: "chunk",
		Variants: []string{}, TaskTypes: []string{},
	}).Error; err != nil {
		t.Fatalf("seed a backlog entry: %v", err)
	}
	if _, err := BeginRestoreLease(t.Context(), "ds-1", time.Hour); err != nil {
		t.Fatalf("BeginRestoreLease: %v", err)
	}

	scheduler := &mysqlScheduler{db: db}
	if id, claimable, err := scheduler.findClaimableID(t.Context(), db, time.Now()); err != nil {
		t.Fatalf("findClaimableID under a live lease: %v", err)
	} else if claimable {
		t.Fatalf("dataset %q was claimable under a live restore lease", id)
	}

	// The restore crashed: the lease lapses, and the dataset returns to the pool on
	// its own.
	if err := db.Model(&entity.KnowledgeCompileDataset{}).
		Where("dataset_id = ?", "ds-1").
		UpdateColumn("claim_expires_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatalf("expire the lease: %v", err)
	}
	id, claimable, err := scheduler.findClaimableID(t.Context(), db, time.Now())
	if err != nil {
		t.Fatalf("findClaimableID after the lease lapsed: %v", err)
	}
	if !claimable || id != "ds-1" {
		t.Fatalf("claimable = %v id = %q, want the dataset back", claimable, id)
	}
}

// TestClaimWikiDirtySkipsADatasetUnderRestoreLease pins the guard the dirty worker
// needs: it runs from its own table, outside the scheduler's claim, so without the
// check it would compile pages against a dataset whose content is being rewound.
func TestClaimWikiDirtySkipsADatasetUnderRestoreLease(t *testing.T) {
	db := openLeaseTestDB(t)
	if err := db.AutoMigrate(&entity.WikiDocumentDirty{}); err != nil {
		t.Fatalf("migrate the wiki edit backlog: %v", err)
	}
	if err := db.Create(&entity.WikiDocumentDirty{
		DocumentID: "doc-a", DatasetID: "ds-1", TenantID: "tenant", AffectedChunkIDs: "[]",
		State: entity.WikiDirtyStatePending, RunAfter: time.Now().Add(-time.Minute),
	}).Error; err != nil {
		t.Fatalf("seed a pending edit: %v", err)
	}

	token, err := BeginRestoreLease(t.Context(), "ds-1", time.Minute)
	if err != nil {
		t.Fatalf("BeginRestoreLease: %v", err)
	}
	if _, claimed, err := claimWikiDirty(t.Context(), db, "worker"); err != nil {
		t.Fatalf("claimWikiDirty: %v", err)
	} else if claimed {
		t.Fatal("a dataset under a restore lease had its edit claimed")
	}

	if err := EndRestoreLease(t.Context(), "ds-1", token); err != nil {
		t.Fatalf("EndRestoreLease: %v", err)
	}
	row, claimed, err := claimWikiDirty(t.Context(), db, "worker")
	if err != nil {
		t.Fatalf("claimWikiDirty after release: %v", err)
	}
	if !claimed || row.DocumentID != "doc-a" {
		t.Fatalf("claimed = %v (%q), want the edit picked up once the lease is gone", claimed, row.DocumentID)
	}
}

func TestPublishFailedDatasetPreservesLiveRestoreLease(t *testing.T) {
	db := openLeaseTestDB(t)
	if err := db.AutoMigrate(&entity.WikiDocumentDirty{}); err != nil {
		t.Fatalf("migrate the wiki edit backlog: %v", err)
	}
	if err := db.Create(&entity.KnowledgeCompileDataset{
		DatasetID: "ds-1", TenantID: "tenant", State: DatasetStateFailed,
		RetryCount: 2, ErrorMsg: "retry budget exhausted",
	}).Error; err != nil {
		t.Fatalf("seed a failed dataset: %v", err)
	}
	if err := db.Create(&entity.WikiDocumentDirty{
		DocumentID: "doc-a", DatasetID: "ds-1", TenantID: "tenant", AffectedChunkIDs: "[]",
		State: entity.WikiDirtyStatePending, RunAfter: time.Now().Add(-time.Minute),
	}).Error; err != nil {
		t.Fatalf("seed a pending edit: %v", err)
	}

	token, err := BeginRestoreLease(t.Context(), "ds-1", time.Hour)
	if err != nil {
		t.Fatalf("BeginRestoreLease: %v", err)
	}
	scheduler := &mysqlScheduler{db: db}
	if err := scheduler.publish(t.Context(), "tenant", "ds-1", "doc-new", "doc_completed", nil, nil); err != nil {
		t.Fatalf("publish new work for failed dataset: %v", err)
	}

	var row entity.KnowledgeCompileDataset
	if err := db.First(&row, "dataset_id = ?", "ds-1").Error; err != nil {
		t.Fatalf("load dataset row: %v", err)
	}
	if row.State != DatasetStatePending || row.RetryCount != 0 || row.ErrorMsg != "" {
		t.Fatalf("published row = state=%q retry=%d error=%q, want pending/0/empty", row.State, row.RetryCount, row.ErrorMsg)
	}
	if row.ClaimToken != token || row.ClaimExpiresAt == nil || !row.ClaimExpiresAt.After(time.Now()) {
		t.Fatalf("published row lost the restore lease: token=%q expires=%v", row.ClaimToken, row.ClaimExpiresAt)
	}
	if renewed, err := TouchRestoreLease(t.Context(), "ds-1", token, time.Minute); err != nil || !renewed {
		t.Fatalf("TouchRestoreLease = %v, %v; want the lease still renewed", renewed, err)
	}
	if _, claimable, err := scheduler.findClaimableID(t.Context(), db, time.Now()); err != nil {
		t.Fatalf("findClaimableID: %v", err)
	} else if claimable {
		t.Fatal("published failed dataset became claimable under a live restore lease")
	}
	if _, claimed, err := scheduler.Claim(t.Context(), "ds-1"); err != nil {
		t.Fatalf("Claim: %v", err)
	} else if claimed {
		t.Fatal("worker claimed the published failed dataset under a live restore lease")
	}
	if _, claimed, err := claimWikiDirty(t.Context(), db, "worker"); err != nil {
		t.Fatalf("claimWikiDirty: %v", err)
	} else if claimed {
		t.Fatal("dirty wiki worker claimed an edit under a live restore lease")
	}
}
