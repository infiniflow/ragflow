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

//go:build !ee

package document

import (
	"context"

	"gorm.io/gorm"

	"ragflow/internal/engine"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/utility"
)

// documentHistoryEnabled is false here: this tree records no version history, so
// the shared paths skip the change set they would only hand to a no-op recorder.
const documentHistoryEnabled = false

// intentTablesEnabled is false here: this tree keeps no write-intent tables, so
// the shared paths open no intent and their sweeps read nothing. The derived
// writes still undo themselves in-process when the engine refuses; what this
// build does not carry is the record a later process would repair from.
const intentTablesEnabled = false

func (s *DocumentService) stopIngestionTasks(ctx context.Context, taskIDs []string) ([]*entity.IngestionTask, error) {
	userID := permission.UserIDFromContext(ctx)
	return s.ingestionTaskSvc.RequestStopMany(ctx, taskIDs, &userID)
}

// grantDocumentOwnerEE grants nothing: the community edition has no document
// permission records.
func grantDocumentOwnerEE(context.Context, *gorm.DB, *entity.Document) error { return nil }

// dedicatedParserExtension lets the enterprise edition bind a file type to its
// own built-in pipeline. The community build registers no such binding, so the
// community routing in dedicatedDocumentParserID is unchanged.
func dedicatedParserExtension(utility.FileType, string) string { return "" }

func inheritFallbackParserOptions(map[string]any, map[string]any, string) {}

// preparePreviewPresentationEE is a no-op outside the enterprise edition.
func preparePreviewPresentationEE(context.Context, *entity.Document, string) ([]byte, string, bool, error) {
	return nil, "", false, nil
}

// cleanupPreviewArtifactsEE is a no-op outside the enterprise edition.
func cleanupPreviewArtifactsEE(context.Context, *entity.Document) {}

// recordDocumentRemovalEE rows nothing: the community edition
// keeps no content history, so a removed document is not restorable.
func recordDocumentRemovalEE(context.Context, *entity.Document, *entity.Knowledgebase) error {
	return nil
}

// RestoreRemovedDocumentEE restores nothing: the community edition keeps no
// removed-document table, so a removed document cannot come back.
func RestoreRemovedDocumentEE(context.Context, string, string) (bool, error) {
	return false, nil
}

// keepFileBlobForDocumentRestore reports that nothing needs keeping: without a
// content history the blob has no reader after the delete.
func keepFileBlobForDocumentRestore() bool { return false }

// recordsMetadataHistory reports that this build keeps no dataset versions: a
// metadata write has nothing to stay consistent with, so it opens no intent.
func recordsMetadataHistory() bool { return false }

// blobIntentBegin records nothing: the community edition leaves no record of a
// blob an upload wrote, which is the behaviour this build has always had. An
// upload here still removes the objects it wrote when its transaction fails; it
// is only a process that dies in between that leaves one behind.
func blobIntentBegin(_ context.Context, _ []blobIntentRow) ([]string, error) {
	return nil, nil
}

// blobIntentRecord retires nothing: no intent was opened.
func blobIntentRecord(_ context.Context, _ *gorm.DB, _ []string) error { return nil }

// blobIntentDiscard drops nothing: no intent was opened.
func blobIntentDiscard(_ context.Context, _ []string) {}

// SweepBlobIntentsOnce is a no-op in the community edition: it keeps no blob
// intents, so there is nothing to settle at startup.
func SweepBlobIntentsOnce(_ context.Context) {}

// The seams below are the intent entry points the shared code still compiles in
// a community build: the two drop calls it makes, plus empty implementations of
// the sweep, repair and statistics paths whose real bodies live in the
// *_ee.go files. This build opens no intent, so none of them touches a table.

// markProjectionIntentRowsRecorded retires nothing: no intent was opened.
func markProjectionIntentRowsRecorded(context.Context, *gorm.DB, []string, int64, int64) (int64, error) {
	return 0, nil
}

// deleteProjectionIntentRows drops nothing: no intent was opened.
func deleteProjectionIntentRows(context.Context, *gorm.DB, []string) (int64, error) { return 0, nil }

// deleteMetadataIntentRows drops nothing: no intent was opened.
func deleteMetadataIntentRows(context.Context, *gorm.DB, []string) (int64, error) { return 0, nil }

// beginProjectionIntentRows records nothing: no intent is opened here.
func beginProjectionIntentRows(context.Context, string, string, string, []projectionWrite) ([]string, error) {
	return nil, nil
}

// sweepProjectionIntentsForDocuments repairs nothing: no intent was opened.
func (s *DocumentService) sweepProjectionIntentsForDocuments(context.Context, []string) {}

// sweepProjectionIntents repairs nothing: no intent was opened.
func (s *DocumentService) sweepProjectionIntents(context.Context, []string, []string) (int, error) {
	return 0, nil
}

// SweepStaleProjectionIntents repairs nothing: no intent was opened.
func (s *DocumentService) SweepStaleProjectionIntents(context.Context) (int, error) { return 0, nil }

// ProjectionIntentStats reports none: this build keeps no intents.
func (s *DocumentService) ProjectionIntentStats(context.Context) (ProjectionIntentStats, error) {
	return ProjectionIntentStats{}, nil
}

// SweepProjectionIntentsOnce is a no-op: this build keeps no intents.
func SweepProjectionIntentsOnce(context.Context) {}

// beginMetadataIntents records nothing: no intent is opened here.
func (s *DocumentService) beginMetadataIntents(context.Context, string, string, []metadataWrite) ([]string, error) {
	return nil, nil
}

// SweepStaleMetadataIntents repairs nothing: no intent was opened.
func (s *DocumentService) SweepStaleMetadataIntents(context.Context) (int, error) { return 0, nil }

// sweepMetadataIntentsForDocuments repairs nothing: no intent was opened.
func (s *DocumentService) sweepMetadataIntentsForDocuments(context.Context, []string) {}

// MetadataIntentStats reports none: this build keeps no intents.
func (s *DocumentService) MetadataIntentStats(context.Context) (MetadataIntentStats, error) {
	return MetadataIntentStats{}, nil
}

// SweepMetadataIntentsOnce is a no-op: this build keeps no intents.
func SweepMetadataIntentsOnce(context.Context) {}

// recordDocumentMetadataState records nothing: the community edition keeps no
// document metadata history, so there is nothing a restore could put back.
func recordDocumentMetadataState(_ context.Context, _ *gorm.DB, _, _ string, _ map[string]interface{}) error {
	return nil
}

// recordDocumentMetadataEditEE records nothing: the community edition keeps no
// metadata history, so there is no version to record and nothing to fail on.
func recordDocumentMetadataEditEE(_ context.Context, _ string, _ *entity.Document, _, _ map[string]interface{}, _ []string) error {
	return nil
}

// recordDocumentVersionMetadata records nothing: the community edition keeps no
// versions, so there is no number to address a document's metadata by.
func recordDocumentVersionMetadata(_ context.Context, _ *gorm.DB, _ int64, _, _ string, _ map[string]interface{}) error {
	return nil
}

// recordMetadataVersionChangesEE records nothing: the community edition keeps no
// dataset history, so a batch metadata write has no version to fail on and
// nothing to compensate for.
func recordMetadataVersionChangesEE(_ context.Context, _ string, _ []entity.DatasetVersionChange, _ map[string]map[string]interface{}, _ []string) error {
	return nil
}

// parkDocumentMetadataState parks nothing: the community edition keeps no
// document states, so a creation has no first state to record.
func parkDocumentMetadataState(_ context.Context, _ []*entity.Document) {}

// ReplayedDocumentMetadata is one document's values as a restore put them back.
// The community edition restores none, so the type only keeps the reader's
// signature the same across the two builds.
type ReplayedDocumentMetadata struct {
	DocumentID string
	DatasetID  string
	Meta       map[string]interface{}
}

// RestoreDocumentMetadataAtEE restores nothing: the community edition keeps no
// document metadata history.
func RestoreDocumentMetadataAtEE(_ context.Context, _ *gorm.DB, _ string, _ int64, _ []string, _ bool) ([]ReplayedDocumentMetadata, error) {
	return nil, nil
}

// RecordReplayedDocumentStatesAtVersionEE records nothing: the community edition
// keeps no document states to address by a version.
func RecordReplayedDocumentStatesAtVersionEE(_ context.Context, _ *gorm.DB, _ int64, _ []*entity.Document, _ []ReplayedDocumentMetadata) error {
	return nil
}

// recordDocumentParserSettingStates records nothing: the community edition keeps no
// parser settings history, so there is nothing a restore could put back.
func recordDocumentParserSettingStates(_ context.Context, _ *gorm.DB, _ []*entity.Document) error {
	return nil
}

// recordDocumentVersionSettingsTx records nothing: the community edition keeps no
// versions, so there is no number to address a document's state by.
func recordDocumentVersionSettingsTx(_ context.Context, _ *gorm.DB, _ string, _ []entity.DatasetVersionChange, _ []*entity.Document, _ entity.JSONMap) error {
	return nil
}

// RestoreParserSettingsAtEE restores nothing: the community edition keeps no
// parser settings history.
func RestoreParserSettingsAtEE(_ context.Context, _ *gorm.DB, _ string, _ int64) ([]*entity.Document, error) {
	return nil, nil
}

// parkDocumentParserSettingStates parks nothing: the community edition keeps no
// document states, and the sink it would park them in writes nothing.
func parkDocumentParserSettingStates(_ context.Context, _ *gorm.DB, _ []*entity.Document) {}

// DocumentStatusChange is one document a visibility switch moved. The community
// edition keeps no versions, so the type only keeps the shared caller's
// signature the same across the two builds.
type DocumentStatusChange struct {
	DocumentID     string
	DatasetID      string
	Name           string
	Status         string
	PreviousStatus string
}

// ApplyDocumentStatusChangesEE writes the status each document of a switch now
// holds. The community edition keeps no dataset history, so a switch has no
// version to commit beside the rows - only the rows themselves, which a batch
// still writes together, and the receipts of the engine write that preceded them.
func ApplyDocumentStatusChangesEE(ctx context.Context, db *gorm.DB, _ string, changes []DocumentStatusChange, intents []string) error {
	if db == nil || len(changes) == 0 {
		return nil
	}
	ordered := orderedStatusChanges(changes)
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := writeDocumentStatusColumns(ctx, tx, ordered); err != nil {
			return err
		}
		return markProjectionIntentsRecorded(ctx, tx, intents, 0)
	})
}

// RecordReplayedDocumentStatusAtVersionEE records nothing: the community edition
// keeps no document states to address by a version.
func RecordReplayedDocumentStatusAtVersionEE(_ context.Context, _ *gorm.DB, _ int64, _ []DocumentStatusChange) error {
	return nil
}

// RestoreDocumentStatusAtEE restores nothing: the community edition keeps no
// document status history.
func RestoreDocumentStatusAtEE(_ context.Context, _ *gorm.DB, _ string, _ int64) ([]DocumentStatusChange, error) {
	return nil, nil
}

func RequireDocumentParserFeature(context.Context, *entity.Document) error { return nil }

// recordDeleteVersion records nothing: the community edition keeps no dataset
// history, so there is no row to pin the reserved number to. The delete paths
// still reserve (the edition answers zero) and call this, which keeps them free
// of a build tag of their own.
func recordDeleteVersion(context.Context, string, int64, []entity.DatasetVersionChange) error {
	return nil
}

// recordDeleteVersionTx records nothing either: the removal paths call it inside
// the transaction that drops the rows, which keeps them free of a build tag.
func recordDeleteVersionTx(context.Context, *gorm.DB, string, int64, []entity.DatasetVersionChange) error {
	return nil
}

// ensureDocumentRemovalRecorded has nothing to check: a build without the removal
// table keeps no restorable copy of a removed document in the first place.
func ensureDocumentRemovalRecorded(context.Context, *entity.Document, *entity.Knowledgebase) error {
	return nil
}

// BeginChunkWriteIntentTx has nothing to describe here: this build keeps no chunk
// history, so a chunk write has no version to owe an engine row for - it is
// inserted and forgotten, exactly as before the history existed.
func BeginChunkWriteIntentTx(context.Context, *gorm.DB, string, string, string, string, int, int64) (string, error) {
	return "", nil
}

// SweepChunkWriteIntents has nothing to apply: no note is ever written here, and
// the intent table itself belongs to the enterprise edition.
func SweepChunkWriteIntents(context.Context, engine.DocEngine, string) {}
