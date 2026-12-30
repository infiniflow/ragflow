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
	fsconnector "ragflow/internal/syncer/connector/filesystem"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/dao/localsource"
	"ragflow/internal/entity"
	"ragflow/internal/service"
	syncerconnector "ragflow/internal/syncer/connector"
)

// prepareLocalSyncIdentity is the desktop hook called by the CE
// prepareSyncIdentity stub. Only filesystem sources get a policy; every other
// connector keeps the default context, and the server build compiles
// sync_identity_local_default.go (a no-op).
func prepareLocalSyncIdentity(ctx context.Context, taskContext dao.SyncTaskContext, _ syncerconnector.Connector) (context.Context, error) {
	if taskContext.Connector.Source != fsconnector.SourceFilesystem || dao.DB == nil {
		return ctx, nil
	}
	p, err := newLocalFilesystemPolicy(ctx, taskContext)
	if err != nil {
		return nil, err
	}
	return service.WithSyncIdentityPolicy(ctx, p), nil
}

type localFilesystemPolicy struct {
	mu          sync.Mutex
	kbID        string
	connectorID string
	sourceType  string
	root        string
	embdID      string

	byID          map[string]entity.Document
	byLocator     map[string][]string // candidate docIDs (verified against locatorByDoc on lookup)
	byContent     map[string][]string
	locatorByDoc  map[string]string
	sourceIDByDoc map[string]string
	fsBySourceID  map[string]localsource.FileState
	claimed       map[string]bool
	// failedParseTasks holds the latest FAILED ingestion task per document as of
	// policy construction. It is read-only after construction (CanSkipUnchanged
	// may be called concurrently). Keeping the set in memory avoids one SQLite
	// query per unchanged file on large trees.
	failedParseTasks map[string]*entity.IngestionTask
}

func newLocalFilesystemPolicy(ctx context.Context, taskContext dao.SyncTaskContext) (*localFilesystemPolicy, error) {
	if err := localsource.EnsureSchema(ctx, dao.DB); err != nil {
		return nil, fmt.Errorf("ensure local source tables: %w", err)
	}
	connectorID := taskContext.Connector.ID
	kbID := taskContext.Knowledgebase.ID
	sourceType := service.SourceType(taskContext.Connector.Source, connectorID)

	config, err := common.DecryptConnectorCredentials(taskContext.Connector.Config)
	if err != nil {
		return nil, err
	}
	root, _ := config["root"].(string)

	p := &localFilesystemPolicy{
		kbID:             kbID,
		connectorID:      connectorID,
		sourceType:       sourceType,
		root:             root,
		embdID:           taskContext.Knowledgebase.EmbdID,
		byID:             map[string]entity.Document{},
		byLocator:        map[string][]string{},
		byContent:        map[string][]string{},
		locatorByDoc:     map[string]string{},
		sourceIDByDoc:    map[string]string{},
		fsBySourceID:     map[string]localsource.FileState{},
		claimed:          map[string]bool{},
		failedParseTasks: map[string]*entity.IngestionTask{},
	}

	var docs []entity.Document
	if err := dao.DB.WithContext(ctx).
		Select("id", "content_hash", "source_revision", "source_locator").
		Where("kb_id = ? AND source_type = ?", kbID, sourceType).
		Find(&docs).Error; err != nil {
		return nil, err
	}
	for _, d := range docs {
		p.byID[d.ID] = d
		loc := ""
		if d.SourceLocator != nil {
			loc = *d.SourceLocator
		}
		p.locatorByDoc[d.ID] = loc
		if loc != "" {
			p.byLocator[loc] = append(p.byLocator[loc], d.ID)
		}
		if d.ContentHash != nil && *d.ContentHash != "" {
			p.byContent[*d.ContentHash] = append(p.byContent[*d.ContentHash], d.ID)
		}
	}
	if len(docs) > 0 {
		// Use a subquery rather than binding every document ID: SQLite caps bound
		// variables at 32,766, so a large dataset's IN list would fail policy
		// construction on every sync and prune.
		docScope := dao.DB.WithContext(ctx).Model(&entity.Document{}).
			Select("id").
			Where("kb_id = ? AND source_type = ?", kbID, sourceType)
		var failedTasks []*entity.IngestionTask
		if err := dao.DB.WithContext(ctx).
			Select("document_id", "status", "update_time", "update_date", "create_time").
			Where("dataset_id = ? AND status = ? AND document_id IN (?)", kbID, common.FAILED, docScope).
			Order("COALESCE(create_time, 0) DESC").
			Find(&failedTasks).Error; err != nil {
			return nil, err
		}
		for _, task := range failedTasks {
			if _, seen := p.failedParseTasks[task.DocumentID]; !seen {
				p.failedParseTasks[task.DocumentID] = task
			}
		}
	}

	var fstates []localsource.FileState
	if err := dao.DB.WithContext(ctx).Where("connector_id = ?", connectorID).Find(&fstates).Error; err != nil {
		return nil, err
	}
	for _, fsrow := range fstates {
		p.fsBySourceID[fsrow.SourceID] = fsrow
		if fsrow.DocID != "" {
			p.sourceIDByDoc[fsrow.DocID] = fsrow.SourceID
		}
	}

	// Embedding identity pin: fail closed before writing a single document if
	// this source already indexed content under a different embedding model.
	embdKey := "embd:" + connectorID
	storedEmbd, err := localsource.GetMeta(ctx, dao.DB, embdKey)
	if err != nil {
		return nil, err
	}
	if storedEmbd != "" && p.embdID != "" && storedEmbd != p.embdID && len(docs) > 0 {
		return nil, fmt.Errorf(
			"the embedding model of this local source changed from %s to %s: existing vectors belong to the old model and new vectors must not mix into it; re-parse or rebuild the dataset's local folder source first",
			storedEmbd, p.embdID,
		)
	}
	if storedEmbd == "" && p.embdID != "" {
		if err := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return localsource.SetMetaInTx(ctx, tx, embdKey, p.embdID)
		}); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func strDeref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// resolveCandidate returns the existing doc ID matching this source entry, or
// "" when no existing document matches. Always called with p.mu held.
func (p *localFilesystemPolicy) resolveCandidateLocked(sourceID string) string {
	legacyID := service.Hash128(p.connectorID + ":" + sourceID)
	newID := service.Hash128(p.kbID + ":" + p.connectorID + ":" + sourceID)

	// 1. Exact deterministic IDs (covers legacy inode/path SourceIDs and the
	// ordinary SourceID-keyed IDs).
	for _, id := range []string{legacyID, newID} {
		if _, exists := p.byID[id]; exists && !p.claimed[id] {
			return id
		}
	}

	snap := fsconnector.GetFilesystemSnapshot(p.connectorID, p.root)
	var locator, contentHash string
	if snap != nil {
		if item, ok := snap.BySourceID[sourceID]; ok {
			locator = item.Rel
			contentHash = item.ContentHash
		}
	}
	if locator == "" {
		if fsrow, ok := p.fsBySourceID[sourceID]; ok {
			locator = fsrow.Rel
		}
	}
	if locator == "" && strings.HasPrefix(sourceID, "path:") {
		locator = strings.TrimPrefix(sourceID, "path:")
	}

	// A candidate that still owns a different live SourceID in this scan must
	// not be stolen by content/locator matching for another path; its owning
	// entry resolves it by step 1 and merging them would drop a live file's doc.
	ownedElsewhere := func(id string) bool {
		candSrc, known := p.sourceIDByDoc[id]
		if !known || candSrc == "" || candSrc == sourceID || snap == nil {
			return false
		}
		if item, ok := snap.BySourceID[candSrc]; ok {
			return item.Rel != locator
		}
		return false
	}

	// 2. FileState binding by sourceID or rel (covers docs whose path was moved
	// in an earlier interrupted run).
	if fsrow, ok := p.fsBySourceID[sourceID]; ok && fsrow.DocID != "" {
		if _, exists := p.byID[fsrow.DocID]; exists && !p.claimed[fsrow.DocID] && !ownedElsewhere(fsrow.DocID) {
			return fsrow.DocID
		}
	}

	// 3. Same path on disk (editor atomic save changed inode -> SourceID changed,
	// but the path is the same file from the user's point of view).
	if locator != "" {
		for _, id := range p.byLocator[locator] {
			if !p.claimed[id] && p.locatorByDoc[id] == locator && !ownedElsewhere(id) {
				return id
			}
		}
	}

	// 4. Pure rename / move on any OS: an unmatched existing document has the
	// same content hash and its old locator is no longer present in the tree.
	if contentHash != "" && snap != nil {
		for _, id := range p.byContent[contentHash] {
			if p.claimed[id] || ownedElsewhere(id) {
				continue
			}
			oldLoc := p.locatorByDoc[id]
			if oldLoc == "" || oldLoc == locator {
				continue
			}
			if snap.PresentRels[oldLoc] {
				// Old file still exists at old path -> this is a second copy, not
				// a rename. Never merge two distinct live paths into one doc.
				continue
			}
			return id
		}
	}
	return ""
}

func (p *localFilesystemPolicy) Resolve(ctx context.Context, sourceID string) (service.ResolvedDocumentID, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	legacyID := service.Hash128(p.connectorID + ":" + sourceID)
	newID := service.Hash128(p.kbID + ":" + p.connectorID + ":" + sourceID)
	existingID := p.resolveCandidateLocked(sourceID)
	if existingID == "" {
		// Fallback must never hand out a DocID already claimed by another
		// source in this batch, nor an ID belonging to another live document.
		fallbackID := newID
		for i := 0; i < 64; i++ {
			_, exists := p.byID[fallbackID]
			belongsElsewhere := exists && p.sourceIDByDoc[fallbackID] != sourceID
			if !p.claimed[fallbackID] && !belongsElsewhere {
				break
			}
			fallbackID = service.Hash128(fallbackID + "\x00" + sourceID)
		}
		p.claimed[fallbackID] = true
		return service.ResolvedDocumentID{DocID: fallbackID, LegacyID: legacyID, NewID: newID}, nil
	}
	p.claimed[existingID] = true
	doc := p.byID[existingID]
	return service.ResolvedDocumentID{
		DocID:             existingID,
		LegacyID:          legacyID,
		NewID:             newID,
		StoredFingerprint: strDeref(doc.ContentHash),
		StoredRevision:    strDeref(doc.SourceRevision),
		StoredLocator:     strDeref(doc.SourceLocator),
	}, nil
}

func (p *localFilesystemPolicy) CanSkipUnchanged(sd syncerconnector.SourceDocument, resolved service.ResolvedDocumentID) bool {
	if sd.Fingerprint == "" || resolved.DocID == "" {
		return false
	}
	// Both content_hash and source_revision are written together at the very end
	// of afterSyncDocumentUpsert (after parse enqueue succeeded). Equality with
	// the source content hash proves the revision was enqueued, but not that
	// parsing succeeded: a FAILED task past its cooldown must reach Upsert so
	// ensureSyncDocumentPostWrite can re-enqueue it.
	if resolved.StoredFingerprint != sd.Fingerprint ||
		resolved.StoredRevision != sd.Fingerprint ||
		resolved.StoredLocator != sd.Locator {
		return false
	}
	return !service.ShouldRetryFailedParse(p.failedParseTasks[resolved.DocID], time.Now())
}

func (p *localFilesystemPolicy) relFor(sourceID, docID string) string {
	if snap := fsconnector.GetFilesystemSnapshot(p.connectorID, p.root); snap != nil {
		if item, ok := snap.BySourceID[sourceID]; ok {
			return item.Rel
		}
	}
	return p.locatorByDoc[docID]
}

// GuardPublication runs inside the document publication transaction, before
// chunks/parse state are replaced. It persists replace_start in the same commit
// that sets content_hash=”, so a kill -9 at any later point can never make a
// half-written file look acknowledged.
func (p *localFilesystemPolicy) GuardPublication(ctx context.Context, tx *gorm.DB, sourceID, docID string) error {
	p.mu.Lock()
	locator := p.relFor(sourceID, docID)
	p.locatorByDoc[docID] = locator
	p.sourceIDByDoc[docID] = sourceID
	p.claimed[docID] = true
	contentHash := ""
	if snap := fsconnector.GetFilesystemSnapshot(p.connectorID, p.root); snap != nil {
		if item, ok := snap.ByRel[locator]; ok {
			contentHash = item.ContentHash
		}
	}
	p.mu.Unlock()

	if tx == nil || docID == "" {
		return nil
	}
	now := time.Now()
	row := localsource.FileState{
		DocID:       docID,
		ConnectorID: p.connectorID,
		SourceID:    sourceID,
		Rel:         locator,
		ContentHash: contentHash,
		State:       localsource.StateReplaceStart,
		UpdatedAt:   now,
	}
	if err := tx.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "doc_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"connector_id", "source_id", "rel", "content_hash", "state", "updated_at",
		}),
	}).Create(&row).Error; err != nil {
		return err
	}
	// File passed admission and is being written: clear any prior skip record.
	return localsource.ClearSkip(ctx, tx, p.connectorID, locator)
}

func (p *localFilesystemPolicy) BindPublication(ctx context.Context, tx *gorm.DB, sourceID, docID string) error {
	p.mu.Lock()
	rel := p.relFor(sourceID, docID)
	if rel != "" {
		p.locatorByDoc[docID] = rel
		p.byLocator[rel] = append(p.byLocator[rel], docID)
	}
	p.mu.Unlock()

	if tx == nil || docID == "" {
		return nil
	}
	return tx.WithContext(ctx).Model(&localsource.FileState{}).
		Where("doc_id = ?", docID).
		Update("state", localsource.StateBound).Error
}

// GuardCompletion runs inside CompleteSync/CompletePrune's transaction. Only
// documents whose acknowledgement hash actually landed become `clean`; rows
// for deleted documents are garbage-collected.
func (p *localFilesystemPolicy) GuardCompletion(ctx context.Context, tx *gorm.DB) error {
	if tx == nil {
		return nil
	}
	if err := tx.WithContext(ctx).Exec(
		`UPDATE desktop_local_source_files SET state = ?, updated_at = ?
		 WHERE connector_id = ? AND state != ?
		   AND doc_id IN (SELECT id FROM document WHERE kb_id = ? AND content_hash IS NOT NULL AND content_hash != '')`,
		localsource.StateClean, time.Now(), p.connectorID, localsource.StateClean, p.kbID,
	).Error; err != nil {
		return err
	}
	return nil
}

func (p *localFilesystemPolicy) Retain(ctx context.Context, sourceID string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	docID := p.resolveCandidateLocked(sourceID)
	if docID != "" {
		// Claim it so two renamed files with identical content cannot both
		// retain the same old document while the second old document is pruned.
		p.claimed[docID] = true
	}
	return docID, nil
}

// Prune removes only source documents absent from the complete on-disk
// snapshot's retained set (mirrors the default prune behaviour). A failed
// removal does not stop the rest of the batch: errors are joined and returned
// after every candidate has been attempted, so the failed ones can be retried
// on the next pass without stranding the others.
func (p *localFilesystemPolicy) Prune(ctx context.Context, load func(context.Context) (map[string]struct{}, error), retain map[string]struct{}, remove func(context.Context, string) error) (int64, error) {
	existing, err := load(ctx)
	if err != nil {
		return 0, err
	}
	var removed int64
	var errs []error
	for docID := range existing {
		if _, ok := retain[docID]; ok {
			continue
		}
		if err := remove(ctx, docID); err != nil {
			errs = append(errs, err)
			continue
		}
		removed++
	}
	return removed, errors.Join(errs...)
}
