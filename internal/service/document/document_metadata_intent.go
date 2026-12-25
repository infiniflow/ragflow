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
	"time"

	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	enginetypes "ragflow/internal/engine/types"
)

// discardMetadataIntents drops the intents of a write that no longer needs
// repairing: either it finished (and the record transaction marked them), or it
// was undone and the values are back.
func (s *DocumentService) discardMetadataIntents(ctx context.Context, ids []string) {
	if len(ids) == 0 || dao.DB == nil {
		return
	}
	// The drop must not be lost to the cancellation that ended the request: a row
	// left behind is a rollback the sweep will repeat, not a correctness problem,
	// but it should not be repeated either.
	if _, err := deleteMetadataIntentRows(context.WithoutCancel(ctx), dao.DB, ids); err != nil {
		common.Warn("document metadata: failed to drop the intents of an undone write", zap.Error(err))
	}
}

// failMetadataWrites undoes a batch and returns the error to report.
//
// The intents outlive a failed undo: they hold the only copy of the values to put
// back, so a rollback the engine refused is retried by the sweep instead of being
// forgotten. They are dropped only once the values are actually back.
func (s *DocumentService) failMetadataWrites(ctx context.Context, applied []metadataWrite, intents []string, cause error) error {
	if undoErr := s.undoMetadataWrites(ctx, applied); undoErr != nil {
		return fmt.Errorf("%w; undoing the batch also failed: %w", cause, undoErr)
	}
	s.discardMetadataIntents(ctx, intents)
	return cause
}

// failDocumentMetadataWrite is the single-document form of failMetadataWrites.
//
// A nil pre-image means the values could not be read, and the edit is refused
// before it is written (see documentMetadataBeforeWrite), so there is nothing to
// put back - and writing an empty map would clear values nobody asked about.
func (s *DocumentService) failDocumentMetadataWrite(ctx context.Context, docID string, before map[string]interface{}, intents []string, cause error) error {
	if errors.Is(cause, enginetypes.ErrVersionConflict) {
		// Another concurrent writer won the version race before this write
		// modified the document; leave the winner intact rather than
		// overwriting it with our stale pre-image.
		s.discardMetadataIntents(ctx, intents)
		return cause
	}
	if before == nil {
		return cause
	}
	if err := s.restoreDocumentMetadataValues(ctx, docID, before); err != nil {
		return fmt.Errorf("%w; %w", cause, err)
	}
	s.discardMetadataIntents(ctx, intents)
	return cause
}

// MetadataIntentStats is what the deployment owes on metadata writes: how many are
// unfinished and how long the oldest has been waiting.
type MetadataIntentStats struct {
	Pending   int64
	OldestAge time.Duration
}
