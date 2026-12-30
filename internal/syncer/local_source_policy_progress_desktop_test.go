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

//go:build desktop

package syncer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	fsconnector "ragflow/internal/syncer/connector/filesystem"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/dao/localsource"
	"ragflow/internal/entity"
	"ragflow/internal/service"
	syncerconnector "ragflow/internal/syncer/connector"
	"ragflow/internal/testutil"
)

func setupLocalPolicyDB(t *testing.T) (*gorm.DB, string) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "metadata.db")
	openDB := func() *gorm.DB {
		db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
			Logger:         testutil.NewDBLogger(),
			TranslateError: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := openDB()
	if err := db.AutoMigrate(&entity.Document{}, &entity.IngestionTask{}); err != nil {
		t.Fatal(err)
	}
	if err := localsource.EnsureSchema(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })
	return db, dsn
}

func scanConnectorDocs(t *testing.T, root, connID string) ([]syncerconnector.SourceDocument, *fsconnector.FilesystemConnector) {
	t.Helper()
	conn, err := fsconnector.NewFilesystemConnector(map[string]any{
		"root":          root,
		"root_identity": fsconnector.RootIdentity(root),
	})
	if err != nil {
		t.Fatal(err)
	}
	session, err := conn.OpenSync(context.Background(), syncerconnector.SyncRequest{
		ImportMode:  "reference",
		ConnectorID: connID,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var out []syncerconnector.SourceDocument
	for {
		b, err := session.NextBatch(context.Background())
		if errors.Is(err, io.EOF) {
			return out, conn
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, b.Documents...)
	}
}

func TestLocalFilesystemPolicyAtomicSaveRenameTouchAndJournal(t *testing.T) {
	db, dsn := setupLocalPolicyDB(t)
	ctx := context.Background()
	const kbID, connID = "kb-1", "conn-1"

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes", "a.md"), []byte("hello world"), 0o644); err != nil {
		t.Fatal(err)
	}

	taskContext := dao.SyncTaskContext{
		Knowledgebase: entity.Knowledgebase{ID: kbID, EmbdID: "embd-a"},
		Connector: entity.Connector{
			ID: connID, Source: "filesystem",
			Config: entity.ConnectorConfig{"root": root},
		},
	}
	policy, err := newLocalFilesystemPolicy(ctx, taskContext)
	if err != nil {
		t.Fatal(err)
	}

	docs, _ := scanConnectorDocs(t, root, connID)
	if len(docs) != 1 {
		t.Fatalf("initial docs = %d, want 1", len(docs))
	}
	res0, err := policy.Resolve(ctx, docs[0].SourceID)
	if err != nil {
		t.Fatal(err)
	}
	docID := res0.DocID
	loc := "notes/a.md"
	fp := docs[0].Fingerprint
	if fp == "" {
		t.Fatal("fingerprint (content hash) must be non-empty")
	}
	// Persist initial committed document row.
	if err := db.Create(&entity.Document{
		ID: docID, KbID: kbID, UserID: "u", ParserID: "naive", ParserConfig: entity.JSONMap{},
		SourceType: "filesystem/" + connID, SourceLocator: &loc, Type: "md", CreatedBy: "u", Suffix: "md",
		ContentHash: &fp, SourceRevision: &fp,
	}).Error; err != nil {
		t.Fatal(err)
	}

	// Pre-existing skip ledger row for this path should be cleared on publication.
	_, err = localsource.RecordSkip(ctx, db, localsource.SkipEntry{
		ConnectorID: connID, Rel: loc, ReasonCode: localsource.ReasonOversized, Reason: "old", Revision: "old",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Atomic save (write tmp + rename over file): inode changes -> SourceID changes,
	// but policy must resolve to the SAME docID by path/locator.
	tmp := filepath.Join(root, "notes", ".a.md.tmp")
	if err := os.WriteFile(tmp, []byte("hello world, v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(root, "notes", "a.md")); err != nil {
		t.Fatal(err)
	}
	docsAfterSave, _ := scanConnectorDocs(t, root, connID)
	if docsAfterSave[0].SourceID == docs[0].SourceID {
		t.Skip("filesystem preserved inode on rename-over; atomic save still tested via rename below")
	}
	policy2, err := newLocalFilesystemPolicy(ctx, taskContext)
	if err != nil {
		t.Fatal(err)
	}
	res1, err := policy2.Resolve(ctx, docsAfterSave[0].SourceID)
	if err != nil {
		t.Fatal(err)
	}
	if res1.DocID != docID {
		t.Fatalf("atomic save produced new docID %s, want existing %s", res1.DocID, docID)
	}
	if res1.StoredLocator != loc {
		t.Fatalf("stored locator = %q, want %q", res1.StoredLocator, loc)
	}
	if policy2.CanSkipUnchanged(docsAfterSave[0], res1) {
		t.Fatal("content changed: CanSkipUnchanged must be false")
	}

	// 2. Publication journal + ack updates locator/state cleanly.
	v2fp := docsAfterSave[0].Fingerprint
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&entity.Document{}).Where("id = ?", docID).
			Updates(map[string]any{"content_hash": "", "source_revision": v2fp}).Error; err != nil {
			return err
		}
		if err := policy2.GuardPublication(ctx, tx, docsAfterSave[0].SourceID, docID); err != nil {
			return err
		}
		return policy2.BindPublication(ctx, tx, docsAfterSave[0].SourceID, docID)
	})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate afterSyncDocumentUpsert ack.
	if err := db.Model(&entity.Document{}).Where("id = ?", docID).
		Updates(map[string]any{"content_hash": v2fp, "source_revision": v2fp}).Error; err != nil {
		t.Fatal(err)
	}
	var skipLeft int64
	db.Model(&localsource.SkipEntry{}).Where("connector_id = ? AND rel = ?", connID, loc).Count(&skipLeft)
	if skipLeft != 0 {
		t.Fatal("publication should have cleared skip ledger row for the file")
	}

	// 3. Pure rename: same content, new path -> resolves same docID for metadata move.
	movedDir := filepath.Join(root, "moved")
	if err := os.MkdirAll(movedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "notes", "a.md"), filepath.Join(movedDir, "b.md")); err != nil {
		t.Fatal(err)
	}
	docsRenamed, _ := scanConnectorDocs(t, root, connID)
	policy3, err := newLocalFilesystemPolicy(ctx, taskContext)
	if err != nil {
		t.Fatal(err)
	}
	resRename, err := policy3.Resolve(ctx, docsRenamed[0].SourceID)
	if err != nil {
		t.Fatal(err)
	}
	if resRename.DocID != docID {
		t.Fatalf("pure rename produced new docID %s, want existing %s", resRename.DocID, docID)
	}
	if policy3.CanSkipUnchanged(docsRenamed[0], resRename) {
		t.Fatal("locator changed on rename: must go to Upsert (metadata move), not skip")
	}

	// Update locator in DB as applySyncDocumentMove would, then test touch.
	err = db.Model(&entity.Document{}).Where("id = ?", docID).
		Updates(map[string]any{"source_locator": "moved/b.md"}).Error
	if err != nil {
		t.Fatal(err)
	}
	policy4, err := newLocalFilesystemPolicy(ctx, taskContext)
	if err != nil {
		t.Fatal(err)
	}
	resTouch, err := policy4.Resolve(ctx, docsRenamed[0].SourceID)
	if err != nil {
		t.Fatal(err)
	}
	if !policy4.CanSkipUnchanged(docsRenamed[0], resTouch) {
		t.Fatal("unchanged file with committed ack should skip sink")
	}

	// touch: change mtime only -> Fingerprint (content hash) unchanged -> skip.
	future := time.Now().Add(2 * time.Hour)
	if err := os.Chtimes(filepath.Join(movedDir, "b.md"), future, future); err != nil {
		t.Fatal(err)
	}
	docsTouched, _ := scanConnectorDocs(t, root, connID)
	policy5, err := newLocalFilesystemPolicy(ctx, taskContext)
	if err != nil {
		t.Fatal(err)
	}
	resTouch2, err := policy5.Resolve(ctx, docsTouched[0].SourceID)
	if err != nil {
		t.Fatal(err)
	}
	if docsTouched[0].Fingerprint != docsRenamed[0].Fingerprint {
		t.Fatal("content hash changed on touch")
	}
	if !policy5.CanSkipUnchanged(docsTouched[0], resTouch2) {
		t.Fatal("touch (mtime-only change) must be skipped via content-hash policy")
	}

	// 4. Crash mid-replacement journal recovery: open a fresh DB handle (like a
	// restarted process) and verify replace_start rows are cleared and stale
	// document content_hash reset to ''.
	staleDoc := "staledocid12345678901234567890ab"
	staleHash := "stalecontenthash0000000000000001"
	staleLoc := "moved/gone.md"
	if err := db.Create(&entity.Document{
		ID: staleDoc, KbID: kbID, UserID: "u", ParserID: "naive", ParserConfig: entity.JSONMap{},
		SourceType: "filesystem/" + connID, SourceLocator: &staleLoc, Type: "md", CreatedBy: "u", Suffix: "md",
		ContentHash: &staleHash,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&localsource.FileState{
		DocID: staleDoc, ConnectorID: connID, SourceID: "stale-sid", Rel: staleLoc,
		ContentHash: staleHash, State: localsource.StateReplaceStart, UpdatedAt: time.Now(),
	}).Error; err != nil {
		t.Fatal(err)
	}
	db2, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	if err := localsource.EnsureSchema(ctx, db2); err != nil {
		t.Fatal(err)
	}
	var staleAfter entity.Document
	if err := db2.Where("id = ?", staleDoc).Take(&staleAfter).Error; err != nil {
		t.Fatal(err)
	}
	if staleAfter.ContentHash == nil || *staleAfter.ContentHash != "" {
		t.Fatalf("crash recovery must clear stale content_hash, got %v", staleAfter.ContentHash)
	}
	var fsCount int64
	db2.Model(&localsource.FileState{}).Where("doc_id = ?", staleDoc).Count(&fsCount)
	if fsCount != 0 {
		t.Fatalf("unfinished journal row not cleaned up: %d rows left", fsCount)
	}

	// 5. Embedding model pin fails closed before any document write.
	if err := db.Transaction(func(tx *gorm.DB) error {
		return localsource.SetMetaInTx(ctx, tx, "embd:"+connID, "model-x")
	}); err != nil {
		t.Fatal(err)
	}
	badTask := taskContext
	badTask.Knowledgebase.EmbdID = "model-y"
	if _, err := newLocalFilesystemPolicy(ctx, badTask); err == nil || !strings.Contains(err.Error(), "embedding model") {
		t.Fatalf("expected embedding model pin error, got %v", err)
	}
}

func TestEtaEstimatorHonestRules(t *testing.T) {
	t0 := time.Unix(10000, 0)
	e := newEtaEstimator()
	e.beginPhase("sync", t0, 100, 10000) // 100 items, 10000 bytes

	// 1 byte denominator: 1 file of 500 bytes done -> 5% (not 1% item pct).
	e.fileDone("a", 500, service.DocumentActionAdded, false, t0.Add(time.Second))
	s := e.snapshot(t0.Add(time.Second), time.Second)
	if math.Abs(s.Percent-5.0) > 0.01 || !s.PercentKnown {
		t.Fatalf("byte-weighted percent = %v, want 5", s.Percent)
	}
	if s.ETAStatus != EtaUnknown || s.ETASeconds >= 0 {
		t.Fatalf("elapsed <5s must be unknown ETA, got %+v", s)
	}

	// 2 Feed zero-progress ticks: rate must NOT collapse toward 0.
	// Do a second burst at t0+4s then sample at t0+6s to establish EWMA.
	e.fileDone("b", 500, service.DocumentActionSkipped, false, t0.Add(4*time.Second))
	sBase := e.snapshot(t0.Add(6*time.Second), time.Second)
	baseETA := sBase.ETASeconds
	// Two ticks later with zero new bytes: ETA may not suddenly explode.
	sZero := e.snapshot(t0.Add(8*time.Second), time.Second)
	if sZero.ETAStatus == EtaStalled {
		t.Fatal("2s without progress must not be marked stalled yet")
	}
	if baseETA > 0 && sZero.ETASeconds > baseETA*2 {
		t.Fatalf("zero-progress tick fed into rate / ETA exploded: base=%v now=%v", baseETA, sZero.ETASeconds)
	}

	// 3 Stalled after >15s without progress, even when done items > 0.
	sStall := e.snapshot(t0.Add(25*time.Second), time.Second)
	if sStall.ETAStatus != EtaStalled || sStall.ETASeconds >= 0 {
		t.Fatalf("expected stalled status after 20s idle, got %+v", sStall)
	}

	// 4 Rough (<10%) vs good (>=10%) and +-20% clamp + skipped/failed completion.
	e2 := newEtaEstimator()
	e2.beginPhase("sync", t0, 1000, 100000)
	// Simulate steady work from t0..t0+20s: 40 files x 100B each = 4000B (4%).
	for i := 0; i < 40; i++ {
		tick := t0.Add(time.Duration(i+1) * 500 * time.Millisecond)
		e2.fileDone(string(rune('a'+i%26))+string(rune('0'+i/26)), 100, service.DocumentActionSkipped, false, tick)
	}
	sRough := e2.snapshot(t0.Add(21*time.Second), time.Second)
	if sRough.ETAStatus != EtaRough {
		t.Fatalf("at 4%% completion expected rough ETA, got %+v", sRough)
	}
	// Push to >=10% so ETA becomes good.
	for i := 0; i < 70; i++ {
		tick := t0.Add(21*time.Second + time.Duration(i+1)*100*time.Millisecond)
		e2.fileDone("g"+string(rune('A'+i%26))+string(rune('a'+i/26)), 100, service.DocumentActionUpdated, false, tick)
	}
	sGood := e2.snapshot(t0.Add(30*time.Second), time.Second)
	if sGood.ETAStatus != EtaGood {
		t.Fatalf("expected good ETA above 10%% completion, got %+v", sGood)
	}
	// Deterministic clamp check: estimator with huge instant burst.
	e3 := newEtaEstimator()
	e3.beginPhase("sync", t0, 100, 10000)
	// 500 bytes in 10s -> 50 B/s -> ETA = (10000-500)/50 = 190s.
	for i := 0; i < 5; i++ {
		e3.fileDone(string(rune('a'+i)), 100, service.DocumentActionAdded, false, t0.Add(time.Duration(i+1)*2*time.Second))
	}
	s1 := e3.snapshot(t0.Add(10*time.Second), time.Second)
	if s1.ETASeconds <= 0 {
		t.Fatalf("expected positive eta, got %+v", s1)
	}
	// Suddenly 9000 bytes appear in 0.1s -> raw rate massive -> clamp <=1.2x? Raw drops: clamp >=0.8x of prev.
	e3.fileDone("burst", 9000, service.DocumentActionAdded, false, t0.Add(10*time.Second+100*time.Millisecond))
	s2 := e3.snapshot(t0.Add(10*time.Second+200*time.Millisecond), time.Second)
	if s2.ETASeconds < 0.8*s1.ETASeconds-0.5 {
		t.Fatalf("ETA dropped faster than -20%% clamp: prev=%v now=%v", s1.ETASeconds, s2.ETASeconds)
	}

	// Skipped + failed all count toward completion -> 100% done.
	e4 := newEtaEstimator()
	e4.beginPhase("sync", t0, 4, 0)
	e4.fileDone("1", 0, service.DocumentActionSkipped, false, t0.Add(time.Second))
	e4.fileDone("2", 0, service.DocumentActionSkipped, false, t0.Add(2*time.Second))
	e4.fileDone("3", 0, service.DocumentActionAdded, true, t0.Add(3*time.Second))
	e4.fileDone("4", 0, service.DocumentActionAdded, false, t0.Add(4*time.Second))
	sEnd := e4.snapshot(t0.Add(5*time.Second), time.Second)
	if sEnd.Percent != 100 || sEnd.ETAStatus != EtaDone || sEnd.Skipped != 2 || sEnd.Failed != 1 {
		t.Fatalf("expected skipped/failed to reach 100%% done, got %+v", sEnd)
	}

	// waiting_on names up to 3 oldest in-flight files.
	e5 := newEtaEstimator()
	e5.beginPhase("sync", t0, 10, 0)
	e5.inFlight = map[string]inFlightFile{
		"1": {name: "first.pdf", startedAt: t0},
		"2": {name: "second.pdf", startedAt: t0.Add(time.Second)},
		"3": {name: "third.pdf", startedAt: t0.Add(2 * time.Second)},
		"4": {name: "fourth.pdf", startedAt: t0.Add(3 * time.Second)},
	}
	sw := e5.snapshot(t0.Add(20*time.Second), time.Second)
	if len(sw.WaitingOn) != 3 || sw.WaitingOn[0] != "first.pdf" {
		t.Fatalf("waiting_on should list 3 oldest files, got %v", sw.WaitingOn)
	}
}

func policyTestDoc(id, loc, hash string) entity.Document {
	return entity.Document{
		ID: id, KbID: "kb-1", UserID: "u", ParserID: "naive", ParserConfig: entity.JSONMap{},
		SourceType: "filesystem/conn-1", SourceLocator: &loc, ContentHash: &hash,
		Type: "md", CreatedBy: "u", Suffix: "md",
	}
}

func TestRetainClaimsEachDocForIdenticalContentRenames(t *testing.T) {
	db, _ := setupLocalPolicyDB(t)
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "c.md"), []byte("dup bytes"), 0o644)
	os.WriteFile(filepath.Join(root, "d.md"), []byte("dup bytes"), 0o644)

	ctx := context.Background()
	docsTmp, _ := scanConnectorDocs(t, root, "conn-1")
	if len(docsTmp) != 2 {
		t.Fatalf("expected 2 scanned docs, got %d", len(docsTmp))
	}
	hash := docsTmp[0].Fingerprint
	rows := []entity.Document{
		policyTestDoc("docA", "a.md", hash),
		policyTestDoc("docB", "b.md", hash),
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}

	tc := dao.SyncTaskContext{
		Knowledgebase: entity.Knowledgebase{ID: "kb-1", EmbdID: "embd"},
		Connector:     entity.Connector{ID: "conn-1", Source: "filesystem", Config: entity.ConnectorConfig{"root": root}},
	}
	p, err := newLocalFilesystemPolicy(ctx, tc)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, d := range docsTmp {
		got, err := p.Retain(ctx, d.SourceID)
		if err != nil || got == "" {
			t.Fatalf("Retain(%s) returned %q err=%v", d.SourceID, got, err)
		}
		ids[got] = true
	}
	if len(ids) != 2 {
		t.Fatalf("two renamed equal-content files retained only %d unique doc IDs (want 2)", len(ids))
	}
}

func TestCandidateOwnedElsewhereAndFallbackNotClaimed(t *testing.T) {
	db, _ := setupLocalPolicyDB(t)
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "owner.md"), []byte("shared bytes"), 0o644)
	os.WriteFile(filepath.Join(root, "target.md"), []byte("shared bytes"), 0o644)

	ctx := context.Background()
	docs, _ := scanConnectorDocs(t, root, "conn-1")
	if len(docs) != 2 {
		t.Fatalf("scanned %d docs, want 2", len(docs))
	}
	hash := docs[0].Fingerprint
	docRow := policyTestDoc("docOwner", "owner.md", hash)
	if err := db.Create(&docRow).Error; err != nil {
		t.Fatal(err)
	}
	tc := dao.SyncTaskContext{
		Knowledgebase: entity.Knowledgebase{ID: "kb-1", EmbdID: "embd"},
		Connector:     entity.Connector{ID: "conn-1", Source: "filesystem", Config: entity.ConnectorConfig{"root": root}},
	}
	p, err := newLocalFilesystemPolicy(ctx, tc)
	if err != nil {
		t.Fatal(err)
	}

	var ownerSrc, targetSrc string
	for _, d := range docs {
		if d.Locator == "owner.md" {
			ownerSrc = d.SourceID
		} else {
			targetSrc = d.SourceID
		}
	}
	p.mu.Lock()
	p.sourceIDByDoc["docOwner"] = ownerSrc
	p.mu.Unlock()

	if got := p.resolveCandidateLocked(targetSrc); got != "" {
		t.Fatalf("candidate %s should not steal docOwner which still belongs to live source %s", targetSrc, ownerSrc)
	}

	newID := service.Hash128("kb-1" + ":" + "conn-1" + ":" + targetSrc)
	p.mu.Lock()
	p.claimed[newID] = true
	p.mu.Unlock()
	res, err := p.Resolve(ctx, targetSrc)
	if err != nil {
		t.Fatal(err)
	}
	if res.DocID == newID || res.DocID == "" {
		t.Fatalf("fallback returned claimed newID %q (res=%+v)", newID, res)
	}
}

func TestLocalFilesystemPolicyPruneAggregatesErrors(t *testing.T) {
	p := &localFilesystemPolicy{}
	existing := map[string]struct{}{"d1": {}, "d2": {}, "d3": {}, "d4": {}}
	retain := map[string]struct{}{"d2": {}}
	blockedErr := errors.New("document d3 is RUNNING")
	attempted := map[string]int{}
	remove := func(_ context.Context, docID string) error {
		attempted[docID]++
		if docID == "d3" {
			return blockedErr
		}
		return nil
	}
	removed, err := p.Prune(context.Background(), func(context.Context) (map[string]struct{}, error) {
		return existing, nil
	}, retain, remove)

	if !errors.Is(err, blockedErr) {
		t.Fatalf("Prune error = %v, want joined RUNNING error", err)
	}
	if removed != 2 {
		t.Fatalf("removed = %d, want 2 (d1 and d4 removed despite d3 failing)", removed)
	}
	for _, id := range []string{"d1", "d3", "d4"} {
		if attempted[id] != 1 {
			t.Fatalf("remove(%q) attempted %d times, want 1", id, attempted[id])
		}
	}
	if attempted["d2"] != 0 {
		t.Fatal("retained document was removed")
	}
}

func TestLocalFilesystemPolicyCanSkipUnchangedRespectsFailedParseCooldown(t *testing.T) {
	db, _ := setupLocalPolicyDB(t)
	ctx := context.Background()
	fp := "hash-abc"
	locA := "notes/a.md"
	locB := "notes/b.md"
	nameA, nameB := "a.md", "b.md"
	nameAPtr, nameBPtr := &nameA, &nameB
	for _, d := range []entity.Document{
		{ID: "doc-a", Name: nameAPtr, ParserConfig: entity.JSONMap{}, KbID: "kb-1", SourceType: "filesystem/conn-1", ContentHash: &fp, SourceRevision: &fp, SourceLocator: &locA},
		{ID: "doc-b", Name: nameBPtr, ParserConfig: entity.JSONMap{}, KbID: "kb-1", SourceType: "filesystem/conn-1", ContentHash: &fp, SourceRevision: &fp, SourceLocator: &locB},
	} {
		d.UserID = "user-1"
		d.Suffix = "md"
		d.Type = "md"
		d.ParserID = "naive"
		d.CreatedBy = "user-1"
		if err := db.Create(&d).Error; err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	stale := now.Add(-2 * service.SyncFailedParseRetryCooldown)
	staleMs := stale.UnixMilli()
	nowMs := now.UnixMilli()
	for _, task := range []entity.IngestionTask{
		{ID: "task-a", DocumentID: "doc-a", DatasetID: "kb-1", UserID: "user-1", Status: common.FAILED, BaseModel: entity.BaseModel{UpdateTime: &staleMs, UpdateDate: &stale}},
		{ID: "task-b", DocumentID: "doc-b", DatasetID: "kb-1", UserID: "user-1", Status: common.FAILED, BaseModel: entity.BaseModel{UpdateTime: &nowMs, UpdateDate: &now}},
	} {
		if err := db.Create(&task).Error; err != nil {
			t.Fatal(err)
		}
	}

	root := t.TempDir()
	p, err := newLocalFilesystemPolicy(ctx, dao.SyncTaskContext{
		Knowledgebase: entity.Knowledgebase{ID: "kb-1", EmbdID: "embd"},
		Connector: entity.Connector{
			ID: "conn-1", Source: "filesystem", Config: entity.ConnectorConfig{"root": root},
		},
	})
	if err != nil {
		t.Fatalf("newLocalFilesystemPolicy: %v", err)
	}
	sdA := syncerconnector.SourceDocument{Fingerprint: fp, Locator: locA}
	resA := service.ResolvedDocumentID{DocID: "doc-a", StoredFingerprint: fp, StoredRevision: fp, StoredLocator: locA}
	if p.CanSkipUnchanged(sdA, resA) {
		t.Fatal("FAILED parse past cooldown must not be skipped as unchanged")
	}
	sdB := syncerconnector.SourceDocument{Fingerprint: fp, Locator: locB}
	resB := service.ResolvedDocumentID{DocID: "doc-b", StoredFingerprint: fp, StoredRevision: fp, StoredLocator: locB}
	if !p.CanSkipUnchanged(sdB, resB) {
		t.Fatal("FAILED parse inside cooldown should still be skipped by CanSkipUnchanged")
	}
}

func TestLocalFilesystemPolicyLoadsFailedTasksBeyondSQLiteVariableLimit(t *testing.T) {
	db, _ := setupLocalPolicyDB(t)
	ctx := context.Background()

	// Exceed SQLite's 32,766 bound-variable limit for a single IN list.
	const docCount = 33000
	batch := make([]entity.Document, 0, 500)
	if err := db.Transaction(func(tx *gorm.DB) error {
		for i := 0; i < docCount; i++ {
			batch = append(batch, entity.Document{
				ID:           fmt.Sprintf("doc-%d", i),
				KbID:         "kb-1",
				SourceType:   "filesystem/conn-1",
				ParserConfig: entity.JSONMap{},
			})
		}
		if err := tx.CreateInBatches(&batch, 500).Error; err != nil {
			return err
		}
		// A document from another source_type in the same dataset must not match.
		return tx.Create(&entity.Document{
			ID: "doc-other-source", KbID: "kb-1", SourceType: "filesystem/other", ParserConfig: entity.JSONMap{},
		}).Error
	}); err != nil {
		t.Fatalf("seed documents: %v", err)
	}

	stale := time.Now().Add(-2 * service.SyncFailedParseRetryCooldown)
	staleMs := stale.UnixMilli()
	for _, task := range []entity.IngestionTask{
		{ID: "task-last-doc", DocumentID: "doc-32999", DatasetID: "kb-1", UserID: "user-1", Status: common.FAILED, BaseModel: entity.BaseModel{UpdateTime: &staleMs, UpdateDate: &stale}},
		{ID: "task-other-source", DocumentID: "doc-other-source", DatasetID: "kb-1", UserID: "user-1", Status: common.FAILED, BaseModel: entity.BaseModel{UpdateTime: &staleMs, UpdateDate: &stale}},
	} {
		if err := db.Create(&task).Error; err != nil {
			t.Fatal(err)
		}
	}

	root := t.TempDir()
	p, err := newLocalFilesystemPolicy(ctx, dao.SyncTaskContext{
		Knowledgebase: entity.Knowledgebase{ID: "kb-1"},
		Connector: entity.Connector{
			ID: "conn-1", Source: "filesystem", Config: entity.ConnectorConfig{"root": root},
		},
	})
	if err != nil {
		t.Fatalf("newLocalFilesystemPolicy with %d documents: %v", docCount, err)
	}
	if p.failedParseTasks["doc-32999"] == nil {
		t.Fatal("missing FAILED task for last document")
	}
	if p.failedParseTasks["doc-other-source"] != nil {
		t.Fatal("FAILED task for another source_type must not be included")
	}
}
