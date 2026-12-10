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

package document

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

// errProjectionTargetGone means the row a projection belongs to no longer exists,
// so there is no value to repair to and the intent must be dropped rather than
// retried forever.
var errProjectionTargetGone = errors.New("document projection: the document or its dataset is gone")

// projectionWrite is one derived value a request is about to install.
type projectionWrite struct {
	docID string
	// targetID names the engine row when it is not the whole document (a chunk's
	// visibility). Empty for the document's own projections.
	targetID string
	before   string
	after    string
}

// documentProjectionLocks serializes the derived writes of one document.
//
// A switch and the sweep that may put it back must not interleave: the sweep
// decides what to write by reading the row, and a switch commits the row after its
// engine write, so without the lock a repair could overwrite a value the switch
// already installed (or the other way round).
var documentProjectionLocks = struct {
	sync.Mutex
	locks map[string]*documentProjectionLock
}{locks: make(map[string]*documentProjectionLock)}

// documentProjectionLock is held through a channel so a waiter can stop waiting: a
// switch holds it across an engine write, and a request whose client is gone must
// not keep waiting behind one.
type documentProjectionLock struct {
	refs int
	sem  chan struct{}
}

// lockDocumentProjection waits for the document's projection lock and returns the
// release. The caller must call it on the error path too, so the reference this
// call took is always given back.
func lockDocumentProjection(ctx context.Context, documentID string) (func(), error) {
	documentProjectionLocks.Lock()
	lock := documentProjectionLocks.locks[documentID]
	if lock == nil {
		lock = &documentProjectionLock{sem: make(chan struct{}, 1)}
		documentProjectionLocks.locks[documentID] = lock
	}
	lock.refs++
	documentProjectionLocks.Unlock()

	select {
	case lock.sem <- struct{}{}:
	case <-ctx.Done():
		unlockDocumentProjection(documentID)
		return nil, fmt.Errorf("document %s: waiting for a write of the same document: %w", documentID, ctx.Err())
	}
	return func() {
		<-lock.sem
		unlockDocumentProjection(documentID)
	}, nil
}

// unlockDocumentProjection drops the reference a lock took, forgetting the entry
// once no writer holds or waits for it.
func unlockDocumentProjection(documentID string) {
	documentProjectionLocks.Lock()
	defer documentProjectionLocks.Unlock()
	lock := documentProjectionLocks.locks[documentID]
	if lock == nil {
		return
	}
	lock.refs--
	if lock.refs == 0 {
		delete(documentProjectionLocks.locks, documentID)
	}
}

// ProjectionIntentsAvailable reports whether this build keeps the write-intent
// tables. Callers outside this package use it to decide whether a repair is even
// possible; the paths themselves check the constant.
func ProjectionIntentsAvailable() bool { return intentTablesEnabled }

// beginProjectionIntents writes the intents of one derived write, before any value
// leaves the metadata database for the engine.
//
// The rows are written in one transaction, so the write either owns a complete
// intent set or has not started. Only the enterprise edition keeps them: the note
// is read by a sweep that repairs what a dead process left, and that repair is
// what this edition records. A build without the tables opens nothing here and
// still undoes a refused write in-process.
func (s *DocumentService) beginProjectionIntents(ctx context.Context, datasetID, tenantID, kind string, writes []projectionWrite) ([]string, error) {
	return beginProjectionIntentRows(ctx, datasetID, tenantID, kind, writes)
}

// discardProjectionIntents drops the intents of a write that no longer needs
// repairing: either it finished (and the row transaction marked them), or it was
// undone and the engine is back where the row says.
func (s *DocumentService) discardProjectionIntents(ctx context.Context, ids []string) {
	DiscardProjectionIntents(ctx, ids)
}

// DiscardProjectionIntents drops the notes of a write that no longer owes a repair:
// the write finished, or it was undone and the engine is back where the row says.
func DiscardProjectionIntents(ctx context.Context, ids []string) {
	if len(ids) == 0 || dao.DB == nil {
		return
	}
	// The drop must not be lost to the cancellation that ended the request: a row
	// left behind is a rollback the sweep will repeat, not a correctness problem,
	// but it should not be repeated either.
	if _, err := deleteProjectionIntentRows(context.WithoutCancel(ctx), dao.DB, ids); err != nil {
		common.Warn("document projection: failed to drop the intents of an undone write", zap.Error(err))
	}
}

// markProjectionIntentsRecorded stamps the version onto the intents the write
// finished, inside the transaction that moves the row.
//
// A count short of len(ids) fails the transaction: it means the sweep took one of
// them first, so the engine value this write installed is already being put back
// and committing the row would leave the two disagreeing in a way nothing records.
func markProjectionIntentsRecorded(ctx context.Context, tx *gorm.DB, ids []string, version int64) error {
	if len(ids) == 0 {
		return nil
	}
	now, clockErr := entity.DBTimeMillis(tx)
	if clockErr != nil {
		now = time.Now().UnixMilli()
	}
	moved, err := markProjectionIntentRowsRecorded(ctx, tx, ids, version, now)
	if err != nil {
		return err
	}
	if int(moved) != len(ids) {
		return fmt.Errorf("document: %d of %d projection intents were already being repaired", len(ids)-int(moved), len(ids))
	}
	return nil
}

// projectDocumentValue writes one derived value to the engine.
//
// It is the single place that knows how a projection reaches the store, so a switch
// and a sweep put back the same thing by the same route.
func (s *DocumentService) projectDocumentValue(ctx context.Context, tenantID, datasetID, documentID, kind, value string) error {
	switch kind {
	case entity.ProjectionKindAvailability:
		available, err := strconv.Atoi(value)
		if err != nil {
			return fmt.Errorf("document: unreadable availability %q for document %s: %w", value, documentID, err)
		}
		return s.updateDocumentChunkAvailability(ctx, tenantID, datasetID, documentID, available)
	case entity.ProjectionKindTitle:
		doc, err := s.documentDAO.GetByID(ctx, dao.DB, documentID)
		if err != nil {
			if dao.IsNotFoundErr(err) {
				return errProjectionTargetGone
			}
			return err
		}
		kb, err := s.kbDAO.GetByID(ctx, dao.DB, datasetID)
		if err != nil {
			if dao.IsNotFoundErr(err) {
				return errProjectionTargetGone
			}
			return err
		}
		return s.mirrorDocumentTitleWithRetry(ctx, doc, kb, value)
	default:
		return fmt.Errorf("document: unknown projection kind %q", kind)
	}
}

// undoProjectionWrites puts the engine back for writes a switch installed and will
// not commit, and returns the documents it could not put back.
//
// The intents of the documents it did put back are dropped with it: nothing is
// left to describe. The rest keep theirs, so the sweep retries them - and the sweep
// decides from the row, which still holds Before.
func (s *DocumentService) undoProjectionWrites(ctx context.Context, tenantID, datasetID, kind string, writes []projectionWrite, intents []string) map[string]error {
	failures := make(map[string]error)
	restored := make([]string, 0, len(writes))
	for i := len(writes) - 1; i >= 0; i-- {
		intent := intentAt(intents, i)
		// Only put the engine back while the row still holds what this write replaced:
		// another switch may have committed in the meantime, and the value it installed
		// is the live one - putting the old value back would overwrite a change that
		// the history already records. The intent of that row is superseded either way,
		// so it is dropped with the ones that were put back.
		superseded := false
		if s.documentDAO != nil {
			doc, err := s.documentDAO.GetByID(ctx, dao.DB, writes[i].docID)
			switch {
			case err != nil && !dao.IsNotFoundErr(err):
				failures[writes[i].docID] = err
				continue
			case err != nil || doc == nil:
				// The document is gone: nothing to put back.
				superseded = true
			case projectionRowValue(doc, kind) != writes[i].before:
				superseded = true
			}
		}
		if !superseded {
			if err := s.projectDocumentValue(ctx, tenantID, datasetID, writes[i].docID, kind, writes[i].before); err != nil {
				failures[writes[i].docID] = err
				continue
			}
		}
		if intent != "" {
			restored = append(restored, intent)
		}
	}
	s.discardProjectionIntents(ctx, restored)
	return failures
}

// ProjectionIntentStats is what the deployment owes on derived writes: how many are
// unfinished and how long the oldest has been waiting.
type ProjectionIntentStats struct {
	Pending   int64
	OldestAge time.Duration
}

// projectionRowValue is the value the row currently holds for a projection. A
// document with no recorded status is enabled - every add path creates it that way.
func projectionRowValue(doc *entity.Document, kind string) string {
	switch kind {
	case entity.ProjectionKindTitle:
		if doc.Name == nil {
			return ""
		}
		return *doc.Name
	case entity.ProjectionKindAvailability:
		if doc.Status == nil || *doc.Status == "" {
			return string(entity.StatusValid)
		}
		return *doc.Status
	default:
		return ""
	}
}
