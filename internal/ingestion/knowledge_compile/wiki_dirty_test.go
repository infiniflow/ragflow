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
	"reflect"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/testutil"
)

func TestMarkWikiDocumentDirtyDebouncesAndMergesChunks(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.WikiDocumentDirty{}); err != nil {
		t.Fatalf("migrate dirty table: %v", err)
	}
	previousDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previousDB })

	if err := MarkWikiDocumentDirty(t.Context(), "tenant", "dataset", "document", []string{"chunk-b", "chunk-a"}, 0); err != nil {
		t.Fatalf("first dirty mark: %v", err)
	}
	var first entity.WikiDocumentDirty
	if err := db.First(&first, "document_id = ?", "document").Error; err != nil {
		t.Fatalf("load first dirty mark: %v", err)
	}
	time.Sleep(time.Millisecond)
	if err := MarkWikiDocumentDirty(t.Context(), "tenant", "dataset", "document", []string{"chunk-c", "chunk-b"}, 0); err != nil {
		t.Fatalf("second dirty mark: %v", err)
	}
	var second entity.WikiDocumentDirty
	if err := db.First(&second, "document_id = ?", "document").Error; err != nil {
		t.Fatalf("load second dirty mark: %v", err)
	}

	if second.Revision != 2 {
		t.Fatalf("revision = %d, want 2", second.Revision)
	}
	if !second.RunAfter.After(first.RunAfter) {
		t.Fatalf("run_after was not postponed: first=%s second=%s", first.RunAfter, second.RunAfter)
	}
	if got, want := parseDirtyChunkIDs(second.AffectedChunkIDs), []string{"chunk-a", "chunk-b", "chunk-c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("affected chunks = %v, want %v", got, want)
	}
	if delay := time.Until(second.RunAfter); delay < wikiDirtyDebounce-time.Second || delay > wikiDirtyDebounce+time.Second {
		t.Fatalf("debounce delay = %s, want about %s", delay, wikiDirtyDebounce)
	}
}

func TestWikiDirtyRevisionPreventsDroppingConcurrentMutation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.WikiDocumentDirty{}); err != nil {
		t.Fatalf("migrate dirty table: %v", err)
	}
	previousDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previousDB })

	if err := MarkWikiDocumentDirty(t.Context(), "tenant", "dataset", "document", []string{"chunk-a"}, 0); err != nil {
		t.Fatalf("dirty mark: %v", err)
	}
	if err := db.Model(&entity.WikiDocumentDirty{}).Where("document_id = ?", "document").Updates(map[string]any{
		"state": entity.WikiDirtyStateRunning, "claim_owner": "worker",
	}).Error; err != nil {
		t.Fatalf("claim dirty row: %v", err)
	}
	var claimed entity.WikiDocumentDirty
	if err := db.First(&claimed, "document_id = ?", "document").Error; err != nil {
		t.Fatalf("load claimed row: %v", err)
	}

	wikiDirtyCompilerState.Lock()
	previousCompiler := wikiDirtyCompilerState.compiler
	wikiDirtyCompilerState.compiler = func(_ context.Context, _ WikiDirtyRequest) error {
		return MarkWikiDocumentDirty(t.Context(), "tenant", "dataset", "document", []string{"chunk-b"}, 0)
	}
	wikiDirtyCompilerState.Unlock()
	t.Cleanup(func() { SetWikiDirtyCompiler(previousCompiler) })

	processWikiDirty(t.Context(), db, "worker", claimed)

	var pending entity.WikiDocumentDirty
	if err := db.First(&pending, "document_id = ?", "document").Error; err != nil {
		t.Fatalf("concurrent mutation was dropped: %v", err)
	}
	if pending.Revision != 2 || pending.State != entity.WikiDirtyStatePending {
		t.Fatalf("pending row = %+v, want revision 2 pending", pending)
	}
}

// TestMarkWikiDocumentDirtyNowSkipsTheDebounce pins the restore's entry point: it
// names every stranded document at once and has already cleared the backlog, so
// there is no burst to merge and the worker may pick the row up immediately. The
// debounced entry keeps its twenty-second window.
func TestMarkWikiDocumentDirtyNowSkipsTheDebounce(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.WikiDocumentDirty{}); err != nil {
		t.Fatalf("migrate dirty table: %v", err)
	}
	previousDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previousDB })

	if err := MarkWikiDocumentDirtyNow(t.Context(), "tenant", "dataset", "document", []string{"chunk-a"}, 7); err != nil {
		t.Fatalf("immediate dirty mark: %v", err)
	}
	var row entity.WikiDocumentDirty
	if err := db.First(&row, "document_id = ?", "document").Error; err != nil {
		t.Fatalf("load dirty row: %v", err)
	}
	if delay := time.Until(row.RunAfter); delay > 2*time.Second {
		t.Fatalf("run_after delay = %s, want the row available on the next poll", delay)
	}
	if row.SourceVersion != 7 {
		t.Fatalf("source version = %d, want the restore target", row.SourceVersion)
	}
}

// TestWikiDirtyKeepsTheUserBehindTheRegeneration pins the actor handoff. The
// worker runs minutes later on its own context, so the user whose edit scheduled
// the regeneration has to travel on the row; otherwise the version it writes
// names nobody. A mark with no user behind it (a restore, a sweep) must not
// erase the person whose edit is still the reason the pages exist.
func TestWikiDirtyKeepsTheUserBehindTheRegeneration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.WikiDocumentDirty{}); err != nil {
		t.Fatalf("migrate dirty table: %v", err)
	}
	previousDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previousDB })

	userCtx := permission.WithIdentity(t.Context(), "user-1", "tenant")
	if err := MarkWikiDocumentDirty(userCtx, "tenant", "dataset", "document", []string{"chunk-a"}, 0); err != nil {
		t.Fatalf("user dirty mark: %v", err)
	}
	var row entity.WikiDocumentDirty
	if err := db.First(&row, "document_id = ?", "document").Error; err != nil {
		t.Fatalf("load dirty row: %v", err)
	}
	if row.Actor != "user-1" {
		t.Fatalf("actor = %q, want the user whose edit marked the document", row.Actor)
	}

	if err := MarkWikiDocumentDirty(t.Context(), "tenant", "dataset", "document", nil, 0); err != nil {
		t.Fatalf("sweep dirty mark: %v", err)
	}
	if err := db.First(&row, "document_id = ?", "document").Error; err != nil {
		t.Fatalf("reload dirty row: %v", err)
	}
	if row.Actor != "user-1" {
		t.Fatalf("actor = %q, want the earlier user kept", row.Actor)
	}

	var got string
	wikiDirtyCompilerState.Lock()
	previousCompiler := wikiDirtyCompilerState.compiler
	wikiDirtyCompilerState.compiler = func(_ context.Context, request WikiDirtyRequest) error {
		got = request.Actor
		return nil
	}
	wikiDirtyCompilerState.Unlock()
	t.Cleanup(func() { SetWikiDirtyCompiler(previousCompiler) })

	var claimed entity.WikiDocumentDirty
	if err := db.First(&claimed, "document_id = ?", "document").Error; err != nil {
		t.Fatalf("load claimed row: %v", err)
	}
	processWikiDirty(t.Context(), db, "worker", claimed)
	if got != "user-1" {
		t.Fatalf("compiler actor = %q, want user-1", got)
	}
}
