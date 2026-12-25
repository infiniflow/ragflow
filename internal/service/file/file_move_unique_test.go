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

package file

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/server/config"
	"ragflow/internal/storage"
	"ragflow/internal/utility"

	"github.com/alicebob/miniredis/v2"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"
)

// countingObjExistStorage counts existence probes without changing the
// backend's behavior, so the test measures the I/O cost, not a mock's opinion.
type countingObjExistStorage struct {
	storage.Storage
	objExistCalls int
}

func (s *countingObjExistStorage) ObjectExists(ctx context.Context, bucket, fnm string) (bool, error) {
	s.objExistCalls++
	return s.Storage.ObjectExists(ctx, bucket, fnm)
}

func seedMoveUniqueTestDB(t *testing.T) {
	t.Helper()
	setupFolderTestDB(t)
	insertMoveTestFiles(t)
}

func insertMoveTestFiles(t *testing.T) {
	t.Helper()
	for _, f := range []*entity.File{
		{ID: "pf1", ParentID: "pf1", TenantID: "tenant-1", CreatedBy: "tenant-1", Name: "root", Type: FileTypeFolder},
		{ID: "d1", ParentID: "pf1", TenantID: "tenant-1", CreatedBy: "tenant-1", Name: "dest", Type: FileTypeFolder},
		{ID: "s1", ParentID: "pf1", TenantID: "tenant-1", CreatedBy: "tenant-1", Name: "report.txt", Location: sptr("report.txt"), Type: "pdf"},
	} {
		if err := dao.DB.Create(f).Error; err != nil {
			t.Fatalf("seed %s: %v", f.ID, err)
		}
	}
}

func installCountingStorage(t *testing.T, existingKeys ...string) *countingObjExistStorage {
	t.Helper()
	mem := storage.NewMemoryStorage()
	ctx := t.Context()
	if err := mem.Put(ctx, "pf1", "report.txt", []byte("payload")); err != nil {
		t.Fatalf("seed source object: %v", err)
	}
	for _, key := range existingKeys {
		if err := mem.Put(ctx, "d1", key, []byte("taken")); err != nil {
			t.Fatalf("seed destination object %q: %v", key, err)
		}
	}
	store := &countingObjExistStorage{Storage: mem}
	factory := storage.GetStorageFactory()
	original := factory.GetStorage()
	factory.SetStorage(store)
	t.Cleanup(func() { factory.SetStorage(original) })
	return store
}

func movedUniqueLocation(t *testing.T) string {
	t.Helper()
	var f entity.File
	if err := dao.DB.Where("id = ?", "s1").Take(&f).Error; err != nil {
		t.Fatalf("read moved file: %v", err)
	}
	if f.Location == nil || *f.Location == "" {
		t.Fatal("moved file has no location")
	}
	return *f.Location
}

func moveUniqueTest(t *testing.T, existingKeys ...string) (*countingObjExistStorage, string) {
	t.Helper()
	seedMoveUniqueTestDB(t)
	store := installCountingStorage(t, existingKeys...)
	svc := testFileService()
	if err := svc.MoveFiles(fileTestContext(t, "tenant-1", "tenant-1"), []string{"s1"}, "d1", ""); err != nil {
		t.Fatalf("MoveFiles: %v", err)
	}
	return store, movedUniqueLocation(t)
}

// K occupied names used to cost K+1 serial storage round-trips. A unique
// candidate must be chosen in a bounded number of probes.
func TestMoveFilesUsesBoundedExistenceProbes(t *testing.T) {
	taken := []string{"report.txt", "report.txt_", "report.txt__"}
	store, location := moveUniqueTest(t, taken...)
	if store.objExistCalls > 2 {
		t.Errorf("ObjectExists calls = %d, want at most 2", store.objExistCalls)
	}
	for _, key := range taken {
		if location == key {
			t.Errorf("location %q collides with an existing object", location)
		}
	}
	if !store.Storage.ObjExist(t.Context(), "d1", location) {
		t.Errorf("no object at the recorded location %q", location)
	}
}

// The conflict-free path is the common path and must stay byte-identical:
// no suffix, exactly one existence probe.
func TestMoveFilesKeepsOriginalNameWhenFree(t *testing.T) {
	store, location := moveUniqueTest(t)
	if location != "report.txt" {
		t.Errorf("location = %q, want unchanged report.txt", location)
	}
	if store.objExistCalls != 1 {
		t.Errorf("ObjectExists calls = %d, want 1", store.objExistCalls)
	}
	if store.Storage.ObjExist(t.Context(), "pf1", "report.txt") {
		t.Error("committed move left the source behind")
	}
}

func TestMoveFilesKeepsSourceWhenMetadataUpdateFails(t *testing.T) {
	seedMoveUniqueTestDB(t)
	store := installCountingStorage(t)
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	if err := dao.DB.Exec(`CREATE TRIGGER reject_move BEFORE UPDATE OF location ON file
		BEGIN SELECT RAISE(ABORT, 'move rejected'); END`).Error; err != nil {
		t.Fatal(err)
	}
	svc := testFileService()
	if err := svc.MoveFiles(ctx, []string{"s1"}, "d1", "new.txt"); err == nil || !strings.Contains(err.Error(), "move rejected") {
		t.Fatalf("expected metadata error, got %v", err)
	}
	file, err := svc.GetFileContent(ctx, "s1")
	if err != nil || file.ParentID != "pf1" || file.Name != "report.txt" || file.Location == nil || *file.Location != "report.txt" {
		t.Fatalf("original record changed: %+v, %v", file, err)
	}
	if got, err := store.Get(ctx, file.ParentID, *file.Location); err != nil || string(got) != "payload" {
		t.Errorf("original file unreadable: got %q, err %v", got, err)
	}
	if store.ObjExist(ctx, "d1", "new.txt") {
		t.Error("failed move left a destination object")
	}
}

func TestUploadFileCleansUpRejectedInsert(t *testing.T) {
	seedMoveUniqueTestDB(t)
	store := installCountingStorage(t, "report.txt")
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	if err := dao.DB.Exec(`CREATE TRIGGER reject_upload BEFORE INSERT ON file
		BEGIN SELECT RAISE(ABORT, 'insert rejected'); END`).Error; err != nil {
		t.Fatal(err)
	}
	fh := makeUploadInfoHeader(t, "report.txt", []byte("upload"))
	_, err := testFileService().UploadFile(ctx, "d1", []*multipart.FileHeader{fh}, 1024)
	if err == nil || !strings.Contains(err.Error(), "insert rejected") {
		t.Fatalf("expected insert error, got %v", err)
	}
	if store.ObjExist(ctx, "d1", "report(1).txt") || countChildren(t, "d1") != 0 {
		t.Fatal("rejected upload left an object or a file record")
	}
	if got, err := store.Get(ctx, "d1", "report.txt"); err != nil || string(got) != "taken" {
		t.Fatalf("existing object changed: %q, %v", got, err)
	}
}

func TestWriteFolderObjectKeepsReferencedKeyOnAmbiguousCommit(t *testing.T) {
	seedMoveUniqueTestDB(t)
	store := installCountingStorage(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	lost := errors.New("commit acknowledgement lost")
	err := writeFolderObject(ctx, store, "d1", "tenant-1", func(writeCtx context.Context, _ *gorm.DB) (string, error) {
		if err := store.Put(writeCtx, "d1", "new.txt", []byte("new")); err != nil {
			return "", err
		}
		insertFolderTestFile(t, "confirmed", "d1", "new.txt")
		cancel()
		return "new.txt", lost
	})
	if !errors.Is(err, lost) {
		t.Fatal(err)
	}
	if got, err := store.Get(t.Context(), "d1", "new.txt"); err != nil || string(got) != "new" {
		t.Fatalf("committed payload lost: %q, %v", got, err)
	}
}

type lostCommitAckPool struct{ *sql.DB }

func (p lostCommitAckPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	tx, err := p.DB.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &lostCommitAckTx{tx}, nil
}

type lostCommitAckTx struct{ *sql.Tx }

func (tx lostCommitAckTx) Commit() error {
	if err := tx.Tx.Commit(); err != nil {
		return err
	}
	return errors.New("lost commit acknowledgement")
}

func TestMoveFilesRejectsUncommittedSQLiteDestination(t *testing.T) {
	seedMoveUniqueTestDB(t)
	store := installCountingStorage(t)
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	pool, err := dao.DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	// A deferred constraint lets the update succeed and rejects COMMIT. The
	// driver can return the same connection with its failed transaction open.
	for _, stmt := range []string{
		"PRAGMA foreign_keys = ON",
		"CREATE TABLE allowed_folder (id TEXT PRIMARY KEY)",
		"CREATE TABLE moved (folder_id TEXT REFERENCES allowed_folder(id) DEFERRABLE INITIALLY DEFERRED)",
		`CREATE TRIGGER defer_move_failure AFTER UPDATE OF parent_id ON file
			BEGIN INSERT INTO moved VALUES (NEW.parent_id); END`,
	} {
		if err := dao.DB.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	err = testFileService().MoveFiles(ctx, []string{"s1"}, "d1", "")
	// Discard any still-open transaction before checking durable state.
	_, _ = pool.ExecContext(ctx, "ROLLBACK")
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "foreign key") {
		t.Errorf("expected a rejected commit, got %v", err)
	}
	requireParent(t, "s1", "pf1")
	if data, err := store.Get(ctx, "pf1", "report.txt"); err != nil || string(data) != "payload" {
		t.Fatalf("failed commit lost source: %q, %v", data, err)
	}
}

func TestMoveFilesReconcilesCommittedDestinationBeforeSourceCleanup(t *testing.T) {
	seedMoveUniqueTestDB(t)
	store := installCountingStorage(t, "report.txt")
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	pool, err := dao.DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	original := dao.DB.Statement.ConnPool
	dao.DB.Statement.ConnPool = lostCommitAckPool{pool}
	defer func() { dao.DB.Statement.ConnPool = original }()
	if err := testFileService().MoveFiles(ctx, []string{"s1"}, "d1", ""); err != nil {
		t.Fatalf("committed move reported as failed: %v", err)
	}
	requireParent(t, "s1", "d1")
	if store.ObjExist(ctx, "pf1", "report.txt") {
		t.Fatal("confirmed move retained the source")
	}
	if got, err := store.Get(ctx, "d1", movedUniqueLocation(t)); err != nil || string(got) != "payload" {
		t.Fatalf("committed file unreadable: %q, %v", got, err)
	}
}

func TestMoveFilesAvoidsOccupiedParentKey(t *testing.T) {
	store, key := moveUniqueTest(t, "report.txt", "s1")
	if strings.HasPrefix(key, "s1/") {
		t.Errorf("key %q requires an existing file to be a directory", key)
	}
	if got, err := store.Get(t.Context(), "d1", "s1"); err != nil || string(got) != "taken" {
		t.Errorf("existing object changed: got %q, err %v", got, err)
	}
}

func TestMoveFilesDoesNotTreatProbeFailureAsFree(t *testing.T) {
	seedMoveUniqueTestDB(t)
	store := installCountingStorage(t, "report.txt")
	probeErr := errors.New("destination unavailable")
	storage.GetStorageFactory().SetStorage(&countingRemoveStorage{Storage: store, existsErr: probeErr})
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	if err := testFileService().MoveFiles(ctx, []string{"s1"}, "d1", ""); !errors.Is(err, probeErr) {
		t.Fatalf("expected storage error, got %v", err)
	}
	requireParent(t, "s1", "pf1")
	if got, err := store.Get(ctx, "d1", "report.txt"); err != nil || string(got) != "taken" {
		t.Fatalf("existing object changed: got %q, err %v", got, err)
	}
}

func TestMoveFilesRollsBackRenameOnCopyFailure(t *testing.T) {
	seedMoveUniqueTestDB(t)
	valid := string(entity.StatusValid)
	if err := dao.DB.Create(&entity.UserTenant{ID: "owner", UserID: "tenant-1", TenantID: "tenant-1", Role: string(permission.RoleOwner), Status: &valid}).Error; err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Create(&entity.Knowledgebase{ID: "kb", TenantID: "tenant-1", CreatedBy: "tenant-1"}).Error; err != nil {
		t.Fatal(err)
	}
	insertFolderTestDocument(t, "doc", "kb", "report.txt")
	insertFolderTestFile2Document(t, "link", "s1", "doc")
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	store := installCountingStorage(t)
	if err := store.Remove(ctx, "pf1", "report.txt"); err != nil {
		t.Fatal(err)
	}
	svc := testFileService()
	if err := svc.MoveFiles(ctx, []string{"s1"}, "d1", "new.txt"); err == nil || !strings.Contains(err.Error(), "storage layer") {
		t.Fatalf("expected copy failure, got %v", err)
	}
	file, err := svc.GetFileContent(ctx, "s1")
	if err != nil || file.ParentID != "pf1" || file.Name != "report.txt" || file.Location == nil || *file.Location != "report.txt" {
		t.Fatalf("move persisted despite copy failure: %+v, %v", file, err)
	}
	doc, err := dao.NewDocumentDAO().GetByID(ctx, dao.DB, "doc")
	if err != nil || doc.Name == nil || *doc.Name != "report.txt" {
		t.Fatalf("linked rename persisted despite copy failure: %+v, %v", doc, err)
	}
}

func TestMoveFilesPreservesReferencedSourceDuringCleanup(t *testing.T) {
	seedMoveUniqueTestDB(t)
	store := installCountingStorage(t)
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	// By cleanup time a different row owns the original location.
	insertFolderTestFile(t, "other", "pf1", "report.txt")
	if err := testFileService().MoveFiles(ctx, []string{"s1"}, "d1", ""); err != nil {
		t.Fatal(err)
	}
	requireParent(t, "s1", "d1")
	if data, err := store.Get(ctx, "pf1", "report.txt"); err != nil || string(data) != "payload" {
		t.Fatalf("cleanup deleted a referenced object: %q, %v", data, err)
	}
}

type lostCopyResponse struct{ storage.Storage }

func (s lostCopyResponse) Copy(ctx context.Context, srcBucket, srcPath, destBucket, destPath string) bool {
	s.Storage.Copy(ctx, srcBucket, srcPath, destBucket, destPath)
	return false
}

func TestMoveFilesCleansUpDeletedSourceFolderSafely(t *testing.T) {
	seedMoveUniqueTestDB(t)
	store := installCountingStorage(t, "old.txt")
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	if err := removeUnreferencedObject(ctx, store, "d1", "other-tenant", "old.txt"); !errors.Is(err, gorm.ErrRecordNotFound) || !store.ObjExist(ctx, "d1", "old.txt") {
		t.Fatalf("cleanup crossed the tenant boundary: %v", err)
	}
	if err := dao.NewFileDAO().Delete(ctx, dao.DB, "d1"); err != nil {
		t.Fatal(err)
	}
	if err := checkWriteFolder(dao.DB, "d1", "tenant-1", false); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("missing folder accepted for a write: %v", err)
	}
	insertFolderTestFile(t, "referenced", "d1", "old.txt")
	if err := removeUnreferencedObject(ctx, store, "d1", "tenant-1", "old.txt"); err != nil || !store.ObjExist(ctx, "d1", "old.txt") {
		t.Fatalf("cleanup removed a referenced object: %v", err)
	}
	if err := dao.NewFileDAO().Delete(ctx, dao.DB, "referenced"); err != nil {
		t.Fatal(err)
	}
	if err := removeUnreferencedObject(ctx, store, "d1", "tenant-1", "old.txt"); err != nil || store.ObjExist(ctx, "d1", "old.txt") {
		t.Fatalf("unreferenced source survived cleanup: %v", err)
	}
}

func TestMoveFilesReconcilesLostCopyResponse(t *testing.T) {
	seedMoveUniqueTestDB(t)
	store := installCountingStorage(t)
	storage.GetStorageFactory().SetStorage(lostCopyResponse{store})
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	if err := testFileService().MoveFiles(ctx, []string{"s1"}, "d1", ""); err == nil {
		t.Fatal("expected copy error")
	}
	requireParent(t, "s1", "pf1")
	if !store.ObjExist(ctx, "pf1", "report.txt") || store.ObjExist(ctx, "d1", "report.txt") {
		t.Fatal("lost copy response left an orphan or deleted the source")
	}
}

type retryingRemoveStorage struct {
	storage.Storage
	betweenAttempts func()
}

func (s retryingRemoveStorage) Remove(ctx context.Context, bucket, key string, tenantID ...string) error {
	if bucket == "pf1" {
		if err := s.Storage.Remove(ctx, bucket, key, tenantID...); err != nil {
			return err
		}
		s.betweenAttempts()
	}
	return s.Storage.Remove(ctx, bucket, key, tenantID...)
}

func TestMoveFilesReservesSourceAcrossDeleteRetries(t *testing.T) {
	seedMoveUniqueTestDB(t)
	store := installCountingStorage(t)
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	svc := testFileService()
	var moveBackErr error
	storage.GetStorageFactory().SetStorage(retryingRemoveStorage{store, func() {
		waitCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		moveBackErr = svc.MoveFiles(waitCtx, []string{"s1"}, "pf1", "")
	}})
	if err := svc.MoveFiles(ctx, []string{"s1"}, "d1", ""); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(moveBackErr, context.DeadlineExceeded) {
		t.Fatalf("move back did not wait for delete retry: %v", moveBackErr)
	}
	if err := svc.MoveFiles(ctx, []string{"s1"}, "pf1", ""); err != nil {
		t.Fatal(err)
	}
	if data, err := store.Get(ctx, "pf1", "report.txt"); err != nil || string(data) != "payload" {
		t.Fatalf("returned file missing: %q, %v", data, err)
	}
}

func TestMoveFilesReportsCleanupWarningAlongsideLaterFailure(t *testing.T) {
	seedMoveUniqueTestDB(t)
	insertFolderTestFile(t, "s2", "pf1", "missing.txt")
	store := &countingRemoveStorage{Storage: installCountingStorage(t), removeErr: context.DeadlineExceeded}
	storage.GetStorageFactory().SetStorage(store)
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	err := testFileService().MoveFiles(ctx, []string{"s1", "s2"}, "d1", "")
	if !errors.Is(err, ErrPartialMoveCleanup) || errors.Is(err, ErrMoveCleanup) || !strings.Contains(err.Error(), "storage layer") || !strings.Contains(err.Error(), "old copy") {
		t.Fatalf("expected both the failure and the cleanup warning, got %v", err)
	}
	requireParent(t, "s1", "d1")
	requireParent(t, "s2", "pf1")
}

func TestMoveFilesPreservesPermissionCauseAndOneWarning(t *testing.T) {
	err := moveResult(permission.ErrPermissionDenied, ErrMoveCleanup)
	err = moveResult(err, ErrMoveCleanup)
	if !errors.Is(err, permission.ErrPermissionDenied) || !errors.Is(err, ErrPartialMoveCleanup) ||
		errors.Is(err, ErrMoveCleanup) || strings.Count(err.Error(), "old copy") != 1 {
		t.Fatalf("unexpected partial move result: %v", err)
	}
}

type interruptedCleanupStorage struct{ storage.Storage }

func (s interruptedCleanupStorage) Remove(context.Context, string, string, ...string) error {
	panic("interrupted before delete")
}

func TestMoveFilesRecordsSourceForCleanup(t *testing.T) {
	for _, mode := range []string{"success", "interruption", "rejected update"} {
		t.Run(mode, func(t *testing.T) {
			seedMoveUniqueTestDB(t)
			store := installCountingStorage(t)
			ctx := fileTestContext(t, "tenant-1", "tenant-1")
			server := miniredis.RunT(t)
			port, _ := strconv.Atoi(server.Port())
			kv, err := kvrocks.Dial(ctx, config.KvrocksConfig{Host: server.Host(), Port: port})
			if err != nil {
				t.Fatal(err)
			}
			defer kv.GetClient().Close()
			svc := testFileService()
			svc.moveCleanup = kv
			if mode == "interruption" {
				storage.GetStorageFactory().SetStorage(interruptedCleanupStorage{store})
			} else if mode == "rejected update" {
				if err := dao.DB.Exec(`CREATE TRIGGER reject_publish BEFORE UPDATE OF location ON file
					BEGIN SELECT RAISE(ABORT, 'update rejected'); END`).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := dao.DB.Callback().Update().Before("gorm:update").Register("test:cleanup_marker", func(*gorm.DB) {
				if keys := server.Keys(); len(keys) != 1 || !strings.HasPrefix(keys[0], pendingMoveCleanup) {
					t.Errorf("missing source marker before metadata write: %v", keys)
				}
			}); err != nil {
				t.Fatal(err)
			}
			func() {
				if mode == "interruption" {
					defer func() {
						if got := recover(); got != "interrupted before delete" {
							t.Fatalf("unexpected interruption: %v", got)
						}
					}()
				}
				err := svc.MoveFiles(ctx, []string{"s1"}, "d1", "")
				if (err != nil) != (mode == "rejected update") {
					t.Fatalf("move: %v", err)
				}
			}()
			keys := server.Keys()
			if mode != "interruption" {
				if len(keys) != 0 {
					t.Fatalf("stale cleanup record: %v", keys)
				}
				return
			}
			requireParent(t, "s1", "d1")
			if len(keys) != 1 || server.TTL(keys[0]) != 24*time.Hour {
				t.Fatalf("expected one expiring marker: %v", keys)
			}
			raw, err := kv.Get(ctx, keys[0])
			var fields map[string]string
			want := fmt.Sprintf("%x", sha256.Sum256([]byte(keys[0]+"\x00report.txt")))
			if err != nil || json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 2 ||
				fields["bucket"] != "pf1" || fields["key_digest"] != want {
				t.Fatalf("unexpected recovery information: %v, %v", fields, err)
			}
			server.FastForward(24 * time.Hour)
			if server.Exists(keys[0]) {
				t.Fatal("interrupted move left a permanent marker")
			}
		})
	}
}

func TestMoveFilesWarnsWhenCleanupJournalUnavailable(t *testing.T) {
	seedMoveUniqueTestDB(t)
	installCountingStorage(t)
	core, logs := observer.New(zap.WarnLevel)
	previous := common.Logger
	common.Logger = zap.New(core)
	t.Cleanup(func() { common.Logger = previous })
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	if err := testFileService().MoveFiles(ctx, []string{"s1"}, "d1", "renamed.txt"); err != nil {
		t.Fatal(err)
	}
	if logs.FilterMessage("Unable to record pending file move cleanup").Len() != 1 {
		t.Fatalf("missing fallback warning: %v", logs.All())
	}
}

func TestMoveFilesKeepsCommittedCopyWhenSourceRemovalFails(t *testing.T) {
	seedMoveUniqueTestDB(t)
	store := &countingRemoveStorage{Storage: installCountingStorage(t), removeErr: errors.New("delete failed")}
	storage.GetStorageFactory().SetStorage(store)
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	if err := testFileService().MoveFiles(ctx, []string{"s1"}, "d1", ""); !errors.Is(err, ErrMoveCleanup) {
		t.Fatalf("expected cleanup warning, got %v", err)
	}
	if len(store.removeCalls) != 3 || store.removeCalls[0] != "pf1/report.txt" {
		t.Fatalf("unexpected cleanup: %v", store.removeCalls)
	}
	requireParent(t, "s1", "d1")
	if got, err := store.Get(ctx, "d1", movedUniqueLocation(t)); err != nil || string(got) != "payload" {
		t.Fatalf("committed destination unreadable: got %q, err %v", got, err)
	}
}

type interleavedMoveStorage struct {
	storage.Storage
	beforeFirstCopy func()
	copies          atomic.Int32
}

func (s *interleavedMoveStorage) Copy(ctx context.Context, srcBucket, srcPath, destBucket, destPath string) bool {
	if s.copies.Add(1) == 1 {
		s.beforeFirstCopy()
	}
	return s.Storage.Copy(ctx, srcBucket, srcPath, destBucket, destPath)
}

func TestCreateFolderAvoidsStaleSQLiteSnapshot(t *testing.T) {
	db := setupFolderTestDBWithDSN(t, filepath.Join(t.TempDir(), "folder.db")+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(2000)")
	insertMoveTestFiles(t)
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	done := make(chan struct{})
	var updateErr error
	if err := db.Callback().Create().Before("gorm:create").Register("test:between_lookup_and_insert", func(tx *gorm.DB) {
		go func() {
			defer close(done)
			updateErr = db.Model(&entity.File{}).Where("id = ?", "s1").Update("name", "changed.txt").Error
		}()
		// A read-first transaction lets the competing writer invalidate its
		// snapshot. A write-first transaction queues it until the insert commits.
		select {
		case <-done:
		case <-time.After(100 * time.Millisecond):
		}
	}); err != nil {
		t.Fatal(err)
	}
	_, err := testFileService().CreateFolder(ctx, "child", "d1", FileTypeFolder)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("unrelated writer did not finish")
	}
	if err != nil || updateErr != nil || countChildren(t, "d1") != 1 {
		t.Fatalf("folder creation: %v, concurrent update: %v", err, updateErr)
	}
}

func TestMoveFilesKeepsFolderWhenUploadArrivesDuringCopy(t *testing.T) {
	seedMergeFolders(t)
	insertFolderTestFile(t, "a1", "a", "original.txt")
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	store := installCountingStorage(t)
	if err := store.Put(ctx, "a", "original.txt", []byte("original")); err != nil {
		t.Fatal(err)
	}
	svc := testFileService()
	storage.GetStorageFactory().SetStorage(&interleavedMoveStorage{Storage: store, beforeFirstCopy: func() {
		fh := makeUploadInfoHeader(t, "late.txt", []byte("late"))
		if _, err := svc.UploadFile(ctx, "a", []*multipart.FileHeader{fh}, 1024); err != nil {
			t.Fatal(err)
		}
	}})
	err := svc.MoveFiles(ctx, []string{"a"}, "d1", "")
	if err == nil || !strings.Contains(err.Error(), "folder changed during move") {
		t.Fatalf("expected concurrent folder change, got %v", err)
	}
	requireParent(t, "a", "pf1")
	dest := childByName(t, "d1", "photos")
	requireParent(t, "a1", dest.ID)
	late := childByName(t, "a", "late.txt")
	if late.Location == nil {
		t.Fatal("late upload has no location")
	}
	if got, err := store.Get(ctx, "a", *late.Location); err != nil || string(got) != "late" {
		t.Fatalf("late upload unreadable: %q, %v", got, err)
	}
	if err := svc.MoveFiles(ctx, []string{late.ID}, dest.ID, ""); err != nil {
		t.Fatalf("moving remaining items: %v", err)
	}
	requireParent(t, late.ID, dest.ID)
	if got, err := store.Get(ctx, dest.ID, "late.txt"); err != nil || string(got) != "late" {
		t.Fatalf("remaining item unreadable after move: %q, %v", got, err)
	}
}

func TestMoveFilesDoesNotBlockUnrelatedSQLiteWrites(t *testing.T) {
	db := setupFolderTestDBWithDSN(t, filepath.Join(t.TempDir(), "slow.db")+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(50)")
	insertMoveTestFiles(t)
	insertFolderTestFile(t, "s2", "pf1", "other.txt")
	store := installCountingStorage(t)
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	// Keep the copy in flight until a separate writer finishes or times out.
	var otherErr error
	blocked := &interleavedMoveStorage{Storage: store, beforeFirstCopy: func() {
		otherErr = db.Model(&entity.File{}).Where("id = ?", "s2").Update("name", "renamed.txt").Error
	}}
	storage.GetStorageFactory().SetStorage(blocked)
	if err := testFileService().MoveFiles(ctx, []string{"s1"}, "d1", ""); err != nil {
		t.Fatal(err)
	}
	if otherErr != nil || blocked.copies.Load() != 1 {
		t.Fatalf("write during copy: %v, copies: %d", otherErr, blocked.copies.Load())
	}
}

func TestMoveFilesRejectsFolderDeletedDuringCopy(t *testing.T) {
	seedMoveUniqueTestDB(t)
	store := installCountingStorage(t)
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	storage.GetStorageFactory().SetStorage(&interleavedMoveStorage{Storage: store, beforeFirstCopy: func() {
		if err := dao.NewFileDAO().Delete(ctx, dao.DB, "d1"); err != nil {
			t.Fatal(err)
		}
	}})
	if err := testFileService().MoveFiles(ctx, []string{"s1"}, "d1", ""); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("expected missing folder, got %v", err)
	}
	requireParent(t, "s1", "pf1")
	if !store.ObjExist(ctx, "pf1", "report.txt") || store.ObjExist(ctx, "d1", "report.txt") {
		t.Fatal("failed move did not restore the original object layout")
	}
	if _, _, err := testFileService().destinationFolder(ctx, "d1", "tenant-1", "sub"); !errors.Is(err, gorm.ErrRecordNotFound) || countChildren(t, "d1") != 0 {
		t.Fatalf("created a child under a deleted folder: %v", err)
	}
}

func TestMoveFilesSerializesRenameWithCopy(t *testing.T) {
	seedMoveUniqueTestDB(t)
	insertFolderTestFile(t, "s2", "d1", "other.txt")
	store := installCountingStorage(t, "other.txt")
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	svc := testFileService()
	var competingErr error
	storage.GetStorageFactory().SetStorage(&interleavedMoveStorage{Storage: store, beforeFirstCopy: func() {
		waitCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		competingErr = svc.MoveFiles(waitCtx, []string{"s2"}, "", "report.txt")
	}})
	err := svc.MoveFiles(ctx, []string{"s1"}, "d1", "")
	if err != nil || !errors.Is(competingErr, context.DeadlineExceeded) {
		t.Fatalf("move: %v, competing rename: %v", err, competingErr)
	}
	if err := svc.MoveFiles(ctx, []string{"s2"}, "d1", "report.txt"); err == nil || !strings.Contains(err.Error(), "duplicated file name") {
		t.Fatalf("expected conflict after move, got %v", err)
	}
	if childByName(t, "d1", "report.txt").ID != "s1" || childByName(t, "d1", "other.txt").ID != "s2" {
		t.Fatal("competing rename changed the destination")
	}
}

func TestMoveFilesRejectsNameTakenDuringCopy(t *testing.T) {
	seedMoveUniqueTestDB(t)
	insertFolderTestFile(t, "s2", "d1", "other.txt")
	store := installCountingStorage(t, "other.txt")
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	svc := testFileService()
	storage.GetStorageFactory().SetStorage(&interleavedMoveStorage{Storage: store, beforeFirstCopy: func() {
		// Simulate a metadata change outside the File Service reservation.
		if err := dao.DB.Model(&entity.File{}).Where("id = ?", "s2").Update("name", "report.txt").Error; err != nil {
			t.Fatal(err)
		}
	}})
	if err := svc.MoveFiles(ctx, []string{"s1"}, "d1", ""); err == nil || !strings.Contains(err.Error(), "duplicated file name") {
		t.Fatalf("expected name conflict, got %v", err)
	}
	requireParent(t, "s1", "pf1")
	if childByName(t, "d1", "report.txt").ID != "s2" || !store.ObjExist(ctx, "pf1", "report.txt") || store.ObjExist(ctx, "d1", "report.txt") {
		t.Fatal("a failed move must preserve the rename and remove only its own copy")
	}
}

func seedMergeFolders(t *testing.T) {
	t.Helper()
	seedMoveUniqueTestDB(t)
	// Both selected folders pass preflight before either is created in d1.
	for _, f := range []*entity.File{
		{ID: "p2", ParentID: "pf1", Name: "other"},
		{ID: "a", ParentID: "pf1", Name: "photos"},
		{ID: "b", ParentID: "p2", Name: "photos"},
	} {
		f.TenantID, f.CreatedBy, f.Type = "tenant-1", "tenant-1", FileTypeFolder
		if err := dao.DB.Create(f).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestMoveFilesRejectsCaseVariantBatchBeforeMovingFiles(t *testing.T) {
	seedMergeFolders(t)
	insertFolderTestFile(t, "a1", "a", "Report.txt")
	insertFolderTestFile(t, "b1", "b", "report.txt")
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	store := installCountingStorage(t)
	for id, name := range map[string]string{"a": "Report.txt", "b": "report.txt"} {
		if err := store.Put(ctx, id, name, []byte(id)); err != nil {
			t.Fatal(err)
		}
	}
	if err := testFileService().MoveFiles(ctx, []string{"a1", "b1"}, "d1", ""); err == nil || !strings.Contains(err.Error(), "duplicated file name") {
		t.Fatalf("expected case-insensitive file conflict, got %v", err)
	}
	requireParent(t, "a1", "a")
	requireParent(t, "b1", "b")
	if store.objExistCalls != 0 || !store.ObjExist(ctx, "a", "Report.txt") || !store.ObjExist(ctx, "b", "report.txt") {
		t.Fatal("a case-variant conflict modified storage")
	}
}

func seedMixedMerge(t *testing.T) {
	t.Helper()
	seedMergeFolders(t)
	insertFolderTestFile(t, "a1", "a", "notes")
	if err := dao.DB.Create(&entity.File{ID: "b1", ParentID: "b", TenantID: "tenant-1", CreatedBy: "tenant-1", Name: "notes", Type: FileTypeFolder}).Error; err != nil {
		t.Fatal(err)
	}
}

func TestMoveEntryRecursiveChecksExistingDestinationChildren(t *testing.T) {
	seedMixedMerge(t)
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	store := installCountingStorage(t)
	source, dest := childByName(t, "pf1", "photos"), childByName(t, "pf1", "other")
	err := testFileService().moveEntryRecursive(ctx, source, dest, "", true)
	if err == nil || !strings.Contains(err.Error(), "duplicated file name") || store.objExistCalls != 0 {
		t.Fatalf("expected conflict before copying into existing folder, got %v, probes %d", err, store.objExistCalls)
	}
	requireParent(t, "a1", "a")
	requireParent(t, "b1", "b")
}

func TestMoveFilesRejectsMixedMergeBeforeMovingSiblings(t *testing.T) {
	seedMixedMerge(t)
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	store := installCountingStorage(t)
	if err := store.Put(ctx, "a", "notes", []byte("original")); err != nil {
		t.Fatal(err)
	}
	if err := testFileService().MoveFiles(ctx, []string{"a", "b"}, "d1", ""); err == nil || !strings.Contains(err.Error(), "duplicated file name") {
		t.Fatalf("expected file/folder conflict, got %v", err)
	}
	requireParent(t, "a1", "a")
	requireParent(t, "b1", "b")
	if !store.ObjExist(ctx, "a", "notes") || store.objExistCalls != 0 {
		t.Fatal("conflicting merge started moving files before preflight finished")
	}
}

func TestMoveFilesDoesNotMergeCaseDistinctSQLiteFolders(t *testing.T) {
	seedMixedMerge(t)
	if err := dao.DB.Model(&entity.File{}).Where("id = ?", "b").Update("name", "Photos").Error; err != nil {
		t.Fatal(err)
	}
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	store := installCountingStorage(t)
	if err := store.Put(ctx, "a", "notes", []byte("original")); err != nil {
		t.Fatal(err)
	}
	if err := testFileService().MoveFiles(ctx, []string{"a", "b"}, "d1", ""); err != nil {
		t.Fatal(err)
	}
	requireParent(t, "a1", childByName(t, "d1", "photos").ID)
	if childByName(t, childByName(t, "d1", "Photos").ID, "notes").Type != FileTypeFolder {
		t.Fatal("case-distinct folder lost its nested folder")
	}
}

func TestMoveFilesMergesSameNamedChildren(t *testing.T) {
	seedMergeFolders(t)
	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	store := installCountingStorage(t)
	for _, id := range []string{"a", "b"} {
		insertFolderTestFile(t, id+"1", id, "shared.txt")
		if err := store.Put(ctx, id, "shared.txt", []byte(id)); err != nil {
			t.Fatal(err)
		}
	}
	svc := testFileService()
	if err := svc.MoveFiles(ctx, []string{"a", "b"}, "d1", ""); err != nil {
		t.Fatal(err)
	}
	folder := childByName(t, "d1", "photos")
	for _, id := range []string{"a", "b"} {
		f, err := svc.GetFileContent(ctx, id+"1")
		if err != nil || f.ParentID != folder.ID || f.Name != "shared.txt" || f.Location == nil {
			t.Fatalf("merged file %s: %+v, %v", id, f, err)
		}
		if data, err := store.Get(ctx, folder.ID, *f.Location); err != nil || string(data) != id {
			t.Fatalf("merged payload %s: %q, %v", id, data, err)
		}
	}
}

func TestMoveFilesConcurrentMoves(t *testing.T) {
	prefix := strings.Repeat("界", 90)
	for _, tc := range []struct {
		label, firstName, secondID, secondName, wantError string
		occupied                                          []string
	}{
		{"same short name", "", "s2", "report.txt", "duplicated file name", nil},
		{"same file and fallback", "", "s1", "", "file changed during move", []string{"report.txt"}},
		{"shared long prefix", prefix + "A.txt", "s2", prefix + "B.txt", "", nil},
		{"upload during cancelled request", "", "", "report.txt", "", nil},
	} {
		t.Run(tc.label, func(t *testing.T) {
			// WAL lets a second connection read the committed rows during the first copy.
			db := setupFolderTestDBWithDSN(t, filepath.Join(t.TempDir(), "move.db")+"?_pragma=journal_mode(WAL)")
			insertMoveTestFiles(t)
			insertFolderTestFile(t, "s2", "pf1", "other.txt")
			store := installCountingStorage(t, tc.occupied...)
			ctx := fileTestContext(t, "tenant-1", "tenant-1")
			if err := store.Put(ctx, "pf1", "other.txt", []byte("other payload")); err != nil {
				t.Fatal(err)
			}
			svc := testFileService()
			moveCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			// Let the second request read the old rows during the first copy.
			ready := make(chan struct{})
			signal := sync.OnceFunc(func() { close(ready) })
			if err := db.Callback().Query().After("gorm:query").Register("test:second_writer", func(tx *gorm.DB) {
				_, checkedName := tx.Statement.Dest.(*int64)
				if tx.Statement.Context == ctx && tx.Statement.Table == "file" && (checkedName || tc.secondID == "") {
					signal()
				}
			}); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			racing := &interleavedMoveStorage{Storage: store, beforeFirstCopy: func() {
				if tc.secondID == "" {
					cancel()
					fh := makeUploadInfoHeader(t, tc.secondName, []byte("upload"))
					go func() {
						defer signal()
						_, err := svc.UploadFile(ctx, "d1", []*multipart.FileHeader{fh}, 1024)
						done <- err
					}()
				} else {
					go func() {
						defer signal()
						done <- svc.MoveFiles(ctx, []string{tc.secondID}, "d1", tc.secondName)
					}()
				}
				<-ready
			}}
			storage.GetStorageFactory().SetStorage(racing)
			if err := svc.MoveFiles(moveCtx, []string{"s1"}, "d1", tc.firstName); err != nil {
				t.Fatal(err)
			}
			competingErr := <-done
			if tc.wantError == "" {
				if competingErr != nil {
					t.Fatal(competingErr)
				}
			} else if competingErr == nil || !strings.Contains(competingErr.Error(), tc.wantError) || racing.copies.Load() != 1 {
				t.Fatalf("competing move: %v, copies = %d, want %q before copying", competingErr, racing.copies.Load(), tc.wantError)
			}
			requireParent(t, "s1", "d1")
			if tc.firstName != "" {
				requireParent(t, "s2", "d1")
			} else {
				requireParent(t, "s2", "pf1")
			}
			if tc.secondID == "" {
				if got, err := store.Get(ctx, "d1", "report(1).txt"); err != nil || string(got) != "upload" {
					t.Fatalf("reading upload: got %q, err %v", got, err)
				}
			}
			for id, want := range map[string]string{"s1": "payload", "s2": "other payload"} {
				file, err := svc.GetFileContent(ctx, id)
				if err != nil || file.Location == nil || len(*file.Location) > utility.StorageKeyMaxBytes || !utf8.ValidString(*file.Location) {
					t.Fatalf("invalid record for %s: %+v, %v", id, file, err)
				}
				if got, err := store.Get(ctx, file.ParentID, *file.Location); err != nil || string(got) != want {
					t.Fatalf("reading %s: got %q, err %v, want %q", id, got, err, want)
				}
			}
		})
	}
}

func TestMoveFilesKeepsLongNameWithinLocationLimit(t *testing.T) {
	const limit = utility.StorageKeyMaxBytes
	for label, name := range map[string]string{
		"near-limit":     strings.Repeat("a", limit-5),
		"ascii-at-limit": strings.Repeat("a", limit-len(".txt")) + ".txt",
		"utf8-at-limit":  strings.Repeat("界", 83) + "ab.txt",
	} {
		t.Run(label, func(t *testing.T) {
			seedMoveUniqueTestDB(t)
			// SQLite does not enforce the location column's declared width.
			if err := dao.DB.Exec(`CREATE TRIGGER check_move_location BEFORE UPDATE OF location ON file
				WHEN length(NEW.location) > 255
				BEGIN SELECT RAISE(ABORT, 'location too long'); END`).Error; err != nil {
				t.Fatal(err)
			}
			if err := dao.DB.Model(&entity.File{}).Where("id = ?", "s1").Update("name", name).Error; err != nil {
				t.Fatal(err)
			}
			store := installCountingStorage(t, name)
			ctx := fileTestContext(t, "tenant-1", "tenant-1")
			svc := testFileService()
			if err := svc.MoveFiles(ctx, []string{"s1"}, "d1", ""); err != nil {
				t.Fatal(err)
			}
			file, err := svc.GetFileContent(ctx, "s1")
			if err != nil {
				t.Fatal(err)
			}
			if file.Name != name || file.ParentID != "d1" || file.Location == nil {
				t.Fatalf("unexpected moved file: %+v", file)
			}
			key := *file.Location
			if len(key) > limit || !utf8.ValidString(key) {
				t.Fatalf("invalid destination key %q (%d bytes)", key, len(key))
			}
			if data, err := store.Get(ctx, file.ParentID, key); err != nil || string(data) != "payload" {
				t.Fatalf("reading moved file: got %q, err %v", data, err)
			}
			if data, err := store.Get(ctx, "d1", name); err != nil || string(data) != "taken" {
				t.Fatalf("reading pre-existing object: got %q, err %v", data, err)
			}
		})
	}
}

func TestUniqueStorageLocationRepeatedCollisionsAtByteLimit(t *testing.T) {
	store := storage.NewMemoryStorage()
	name := strings.Repeat("a", utility.StorageKeyMaxBytes)
	for i := 0; i < 4; i++ {
		key, err := uniqueStorageLocation(t.Context(), store, "dest", "s1", name)
		if err != nil {
			t.Fatal(err)
		}
		if len(key) > utility.StorageKeyMaxBytes || store.ObjExist(t.Context(), "dest", key) {
			t.Fatalf("attempt %d: invalid or occupied key %q", i, key)
		}
		if i == 0 && key != name {
			t.Fatalf("free destination: got %q, want original name", key)
		}
		if err := store.Put(t.Context(), "dest", key, []byte("taken")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMoveFilesProbeCountIsIndependentOfCollisionCount(t *testing.T) {
	taken := []string{"report.txt"}
	for i := 1; i <= 15; i++ {
		taken = append(taken, "report.txt"+strings.Repeat("_", i))
	}
	store, location := moveUniqueTest(t, taken...)
	if store.objExistCalls > 2 {
		t.Errorf("ObjectExists calls = %d with %d collisions, want at most 2", store.objExistCalls, len(taken))
	}
	for _, key := range taken {
		if location == key {
			t.Fatalf("location %q collides with an existing object", location)
		}
	}
}
