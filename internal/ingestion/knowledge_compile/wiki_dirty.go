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
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	wikiDirtyDebounce     = 20 * time.Second
	wikiDirtyLease        = 10 * time.Minute
	wikiDirtyPoll         = time.Second
	wikiDirtyHeartbeat    = 1 * time.Minute
	wikiDirtyMaxAttempts  = 3
	wikiDirtyRetryBackoff = 30 * time.Second
)

// WikiDirtyRequest describes one debounced document-level Wiki refresh.
type WikiDirtyRequest struct {
	TenantID   string
	DatasetID  string
	DocumentID string
	Revision   uint64
	// SourceVersion is the dataset version the mutation that scheduled this
	// regeneration produced; the regenerated rows are stamped with it. Zero means
	// the writer predates the column, and the compiler stamps them with the
	// dataset's current version instead.
	SourceVersion    int64
	AffectedChunkIDs []string
	// Actor is the user the regeneration is attributed to. The request is rebuilt
	// from the dirty row minutes after the edit, so the id travels on the row
	// rather than in the worker's context. Empty means nobody: a restore or a
	// sweep scheduled it.
	Actor string
}

// WikiDirtyCompiler regenerates the affected document-level Wiki products.
type WikiDirtyCompiler func(context.Context, WikiDirtyRequest) error

var wikiDirtyCompilerState struct {
	sync.RWMutex
	compiler WikiDirtyCompiler
}

// SetWikiDirtyCompiler installs the document-level compiler owned by the task
// composition root.
func SetWikiDirtyCompiler(compiler WikiDirtyCompiler) {
	wikiDirtyCompilerState.Lock()
	wikiDirtyCompilerState.compiler = compiler
	wikiDirtyCompilerState.Unlock()
}

// MarkWikiDocumentDirty durably applies a trailing-edge debounce. Repeated
// mutations merge chunk ids and postpone execution until twenty seconds after
// the most recent successful mutation.
func MarkWikiDocumentDirty(ctx context.Context, tenantID, datasetID, documentID string, chunkIDs []string, sourceVersion int64) error {
	return markWikiDocumentDirty(ctx, tenantID, datasetID, documentID, chunkIDs, sourceVersion,
		time.Now().Add(wikiDirtyDebounce))
}

// MarkWikiDocumentDirtyNow schedules the rebuild for the next worker poll instead
// of after the debounce window.
//
// A restore names every document it strands at once: the backlog it cleared holds
// no earlier mark to merge with, and a second restore seconds later is a different
// operation the worker's revision check already sorts out. Waiting twenty seconds
// there buys nothing and delays the pages the restore just made inconsistent.
func MarkWikiDocumentDirtyNow(ctx context.Context, tenantID, datasetID, documentID string, chunkIDs []string, sourceVersion int64) error {
	return markWikiDocumentDirty(ctx, tenantID, datasetID, documentID, chunkIDs, sourceVersion, time.Now())
}

// markWikiDocumentDirty is the writer both entry points share: they differ only in
// when the worker may pick the row up.
func markWikiDocumentDirty(ctx context.Context, tenantID, datasetID, documentID string, chunkIDs []string, sourceVersion int64, runAfter time.Time) error {
	// The publishing path (wiki_refresh, chunk) calls this from processes that
	// own the canonical DAO handle; it is an out-of-scope external API, so it
	// reads the global dao.DB rather than a package-scoped kcDB.
	db := dao.DB
	if db == nil {
		return fmt.Errorf("mark Wiki document dirty: database is unavailable")
	}
	if tenantID == "" || datasetID == "" || documentID == "" {
		return fmt.Errorf("mark Wiki document dirty: tenant, dataset, and document ids are required")
	}
	// The worker that regenerates the pages runs on its own context, so the user
	// behind this mark has to be stored here or the version it writes names
	// nobody.
	actor := permission.UserIDFromContext(ctx)
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		first := entity.WikiDocumentDirty{
			DocumentID:       documentID,
			DatasetID:        datasetID,
			TenantID:         tenantID,
			Revision:         1,
			SourceVersion:    sourceVersion,
			Actor:            actor,
			AffectedChunkIDs: marshalDirtyChunkIDs(chunkIDs),
			RunAfter:         runAfter,
			State:            entity.WikiDirtyStatePending,
		}
		// Reserve this revision with the insert. Two locking reads of a missing
		// row can deadlock on insert in InnoDB. Updating on conflict also keeps
		// the worker from deleting the previous mark before we merge its chunks.
		revision := clause.Column{Table: clause.CurrentTable, Name: "revision"}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "document_id"}},
			DoUpdates: clause.Assignments(map[string]any{"revision": gorm.Expr("? + 1", revision)}),
		}).Create(&first).Error; err != nil {
			return err
		}
		var row entity.WikiDocumentDirty
		if err := tx.Where("document_id = ?", documentID).First(&row).Error; err != nil {
			return err
		}
		if row.Revision == 1 {
			return nil
		}
		row.TenantID = tenantID
		row.DatasetID = datasetID
		// The merge keeps the newest mutation's version: the regenerated rows
		// describe the content after every edit in the window, so they belong to
		// the version the last of them produced.
		if sourceVersion > row.SourceVersion {
			row.SourceVersion = sourceVersion
		}
		// A mark with no user (a restore, a sweep) must not erase the person whose
		// edit caused the regeneration: the pages still exist because of that edit.
		if actor != "" {
			row.Actor = actor
		}
		row.AffectedChunkIDs = marshalDirtyChunkIDs(append(parseDirtyChunkIDs(row.AffectedChunkIDs), chunkIDs...))
		row.RunAfter = runAfter
		row.State = entity.WikiDirtyStatePending
		row.ErrorMsg = ""
		row.ClaimOwner = ""
		row.ClaimExpiresAt = nil
		row.AttemptCount = 0
		return tx.Save(&row).Error
	})
}

func runWikiDirtyWorker(ctx context.Context, db *gorm.DB, owner string) {
	ticker := time.NewTicker(wikiDirtyPoll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for {
				row, ok, err := claimWikiDirty(ctx, db, owner)
				if err != nil {
					common.Warn("wiki dirty worker: claim failed", zap.Error(err))
					break
				}
				if !ok {
					break
				}
				processWikiDirty(ctx, db, owner, row)
			}
		}
	}
}

// claimWikiDirty takes one row whose debounce has elapsed.
//
// A dataset under a restore lease is skipped: this worker is a separate path from
// the compile scheduler (SKIP LOCKED on its own table), so it would otherwise
// regenerate pages and publish events against a dataset whose content is being
// rewritten. The rows keep pending and are picked up once the lease is gone.
func claimWikiDirty(ctx context.Context, db *gorm.DB, owner string) (entity.WikiDocumentDirty, bool, error) {
	var claimed entity.WikiDocumentDirty
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		leaseTable := (entity.KnowledgeCompileDataset{}).TableName()
		dirtyTable := (entity.WikiDocumentDirty{}).TableName()
		underRestore := tx.Table(leaseTable).Select("1").
			Where(leaseTable+".dataset_id = "+dirtyTable+".dataset_id").
			Where("claim_owner LIKE ? AND claim_expires_at > ?", RestoreLeaseOwnerPrefix+"%", now)
		query := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("run_after <= ? AND (state = ? OR (state = ? AND claim_expires_at <= ?))",
				now, entity.WikiDirtyStatePending, entity.WikiDirtyStateRunning, now).
			Where("NOT EXISTS (?)", underRestore).
			Order("run_after ASC").Limit(1)
		if err := query.First(&claimed).Error; err != nil {
			return err
		}
		expires := now.Add(wikiDirtyLease)
		return tx.Model(&entity.WikiDocumentDirty{}).Where("document_id = ? AND revision = ?", claimed.DocumentID, claimed.Revision).
			Updates(map[string]interface{}{
				"state":            entity.WikiDirtyStateRunning,
				"claim_owner":      owner,
				"claim_expires_at": expires,
			}).Error
	})
	if err == gorm.ErrRecordNotFound {
		return entity.WikiDocumentDirty{}, false, nil
	}
	return claimed, err == nil, err
}

func processWikiDirty(ctx context.Context, db *gorm.DB, owner string, row entity.WikiDocumentDirty) {
	wikiDirtyCompilerState.RLock()
	compiler := wikiDirtyCompilerState.compiler
	wikiDirtyCompilerState.RUnlock()
	request := WikiDirtyRequest{
		TenantID:         row.TenantID,
		DatasetID:        row.DatasetID,
		DocumentID:       row.DocumentID,
		Revision:         row.Revision,
		SourceVersion:    row.SourceVersion,
		Actor:            row.Actor,
		AffectedChunkIDs: parseDirtyChunkIDs(row.AffectedChunkIDs),
	}
	// Renew the claim lease while a long document compile runs so another
	// replica cannot claim the same dirty row after the initial lease expires.
	stopHeartbeat := make(chan struct{})
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(wikiDirtyHeartbeat)
		defer ticker.Stop()
		for {
			select {
			case <-stopHeartbeat:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				expires := time.Now().Add(wikiDirtyLease)
				if err := db.WithContext(ctx).
					Model(&entity.WikiDocumentDirty{}).
					Where("document_id = ? AND revision = ? AND claim_owner = ?", row.DocumentID, row.Revision, owner).
					Update("claim_expires_at", expires).Error; err != nil {
					common.Warn("wiki dirty worker: lease heartbeat failed",
						zap.String("document_id", row.DocumentID), zap.Error(err))
				}
			}
		}
	}()
	var err error
	if compiler == nil {
		err = fmt.Errorf("Wiki dirty compiler is not configured")
	} else {
		err = compiler(ctx, request)
	}
	close(stopHeartbeat)
	<-heartbeatDone
	if err == nil {
		db.WithContext(ctx).Where("document_id = ? AND revision = ? AND claim_owner = ?", row.DocumentID, row.Revision, owner).
			Delete(&entity.WikiDocumentDirty{})
		return
	}
	attempt := row.AttemptCount + 1
	terminal := attempt >= wikiDirtyMaxAttempts
	updates := map[string]interface{}{
		"state":            entity.WikiDirtyStatePending,
		"claim_owner":      "",
		"claim_expires_at": nil,
		"error_msg":        err.Error(),
		"attempt_count":    attempt,
		"run_after":        time.Now().Add(wikiDirtyRetryBackoff),
	}
	if terminal {
		updates["state"] = entity.WikiDirtyStateFailed
		updates["run_after"] = time.Now()
	}
	common.Warn("wiki dirty worker: compile failed",
		zap.String("document_id", row.DocumentID), zap.Uint64("revision", row.Revision),
		zap.Int("attempt", attempt), zap.Int("max_attempts", wikiDirtyMaxAttempts), zap.Error(err))
	db.WithContext(ctx).Model(&entity.WikiDocumentDirty{}).
		Where("document_id = ? AND revision = ? AND claim_owner = ?", row.DocumentID, row.Revision, owner).
		Updates(updates)
}

func parseDirtyChunkIDs(raw string) []string {
	var ids []string
	_ = json.Unmarshal([]byte(raw), &ids)
	return common.DeduplicateSorted(ids)
}

func marshalDirtyChunkIDs(ids []string) string {
	payload, _ := json.Marshal(common.DeduplicateSorted(ids))
	return string(payload)
}
