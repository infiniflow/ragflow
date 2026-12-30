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
	"fmt"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service/datasetversion"
	"ragflow/internal/storage"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func lockDatasetProfile(ctx context.Context, tx *gorm.DB, kbID string) (string, error) {
	var locked entity.Knowledgebase
	if err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("id", "storage_profile").
		Where("id = ?", kbID).
		First(&locked).Error; err != nil {
		return "", err
	}
	return locked.StorageProfile, nil
}

// snapshotDatasetProfile reads the dataset route under the row lock, then
// releases the lock so blob staging does not hold the database connection.
func snapshotDatasetProfile(ctx context.Context, kb *entity.Knowledgebase) error {
	if kb == nil || kb.ID == "" {
		return fmt.Errorf("dataset is required")
	}
	return dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		profile, err := lockDatasetProfile(ctx, tx, kb.ID)
		if err != nil {
			return err
		}
		kb.StorageProfile = profile
		return nil
	})
}

func assertDatasetProfileUnchanged(ctx context.Context, tx *gorm.DB, kbID, expected string) error {
	profile, err := lockDatasetProfile(ctx, tx, kbID)
	if err != nil {
		return err
	}
	if profile != expected {
		return fmt.Errorf("resource_group changed during upload")
	}
	return nil
}

func prepareSyncDatasetStorage(ctx context.Context, kb *entity.Knowledgebase, reference bool) (storage.Storage, error) {
	if err := snapshotDatasetProfile(ctx, kb); err != nil {
		return nil, err
	}
	if reference {
		return nil, nil
	}
	return storageForUpload(kb)
}

func prepareDatasetUpload(ctx context.Context, kb *entity.Knowledgebase) (storage.Storage, string, error) {
	if err := snapshotDatasetProfile(ctx, kb); err != nil {
		return nil, "", err
	}
	impl, err := storageForUpload(kb)
	if err != nil {
		return nil, "", err
	}
	return impl, kb.StorageProfile, nil
}

func storageForUpload(kb *entity.Knowledgebase) (storage.Storage, error) {
	if kb == nil {
		return nil, fmt.Errorf("dataset is required")
	}
	return storage.StorageForProfile(kb.StorageProfile)
}

func assertSyncDatasetProfile(ctx context.Context, tx *gorm.DB, kb *entity.Knowledgebase) error {
	if kb == nil {
		return fmt.Errorf("dataset is required")
	}
	return assertDatasetProfileUnchanged(ctx, tx, kb.ID, kb.StorageProfile)
}

type preparedUpload struct {
	name     string
	location string
	doc      *entity.Document
}

func (s *DocumentService) publishLocalUploadsTx(ctx context.Context, tx *gorm.DB, kb *entity.Knowledgebase, kbFolder *entity.File, uploadProfile string, prepared []preparedUpload, blobIntents []string) error {
	if err := assertDatasetProfileUnchanged(ctx, tx, kb.ID, uploadProfile); err != nil {
		return err
	}
	docs := make([]*entity.Document, 0, len(prepared))
	for _, p := range prepared {
		docs = append(docs, p.doc)
	}
	return s.publishAddedDocumentsTx(ctx, tx, kb, kbFolder, docs, nil, true, blobIntents)
}

func (s *DocumentService) publishWebUploadTx(ctx context.Context, tx *gorm.DB, kb *entity.Knowledgebase, kbFolder *entity.File, uploadProfile string, doc *entity.Document, intentIDs []string) error {
	if err := assertDatasetProfileUnchanged(ctx, tx, kb.ID, uploadProfile); err != nil {
		return err
	}
	return s.publishAddedDocumentsTx(ctx, tx, kb, kbFolder, []*entity.Document{doc}, nil, true, intentIDs)
}

func (s *DocumentService) publishAddedDocumentsTx(ctx context.Context, tx *gorm.DB, kb *entity.Knowledgebase, kbFolder *entity.File, docs []*entity.Document, afterInsert func(*entity.Document) error, recordIntents bool, intentIDs []string) error {
	changes := make([]entity.DatasetVersionChange, 0, len(docs))
	for _, doc := range docs {
		if err := s.insertDocumentTx(ctx, tx, doc); err != nil {
			return wrapAddedDocumentError(len(docs) > 1, doc, err)
		}
		if afterInsert != nil {
			if err := afterInsert(doc); err != nil {
				return err
			}
		}
		if err := s.addFileFromKBTx(ctx, tx, doc, kbFolder.ID, kb.TenantID, kbFolder.UserID); err != nil {
			return wrapAddedDocumentError(len(docs) > 1, doc, err)
		}
		changes = append(changes, documentVersionChange(entity.DatasetVersionChangeActionAdd, doc))
	}
	// One version per request, not per file: a batch upload is one change to the
	// dataset's content, and one row per file would bury the configuration
	// history it sits next to. The change set keeps the per-file detail the
	// version's counters cannot show.
	version, verr := datasetversion.RecordContentVersionChanges(ctx, tx, kb.ID, entity.DatasetVersionKindUpload, changes)
	if verr != nil {
		return verr
	}
	// The parked settings the inserts recorded belong to this version: flushing
	// them here keeps them in the same commit as the rows they describe.
	if err := datasetversion.FlushStates(ctx, tx, kb.ID, version); err != nil {
		return err
	}
	if !recordIntents {
		return nil
	}
	// The documents that name these objects are in this commit, so retiring
	// their intents here is what makes "recorded" mean "the rows exist".
	return blobIntentRecord(ctx, tx, intentIDs)
}

func wrapAddedDocumentError(wrap bool, doc *entity.Document, err error) error {
	if !wrap || doc == nil || doc.Name == nil || *doc.Name == "" {
		return err
	}
	return fmt.Errorf("%s: %w", *doc.Name, err)
}

func lockDatasetRow(ctx context.Context, tx *gorm.DB, kbID string) error {
	var locked entity.Knowledgebase
	return tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("id").
		Where("id = ?", kbID).
		First(&locked).Error
}
