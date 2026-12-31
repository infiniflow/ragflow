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

package service

import (
	"context"
	"encoding/hex"
	"ragflow/internal/dao"
	"ragflow/internal/entity"

	"github.com/zeebo/xxh3"
)

// Hash128 api.utils.common.hash128.
func Hash128(data string) string {
	sum := xxh3.Hash128([]byte(data)).Bytes()
	return hex.EncodeToString(sum[:])
}

// SyncState is the source-side state a synced document already records.
type SyncState struct {
	// Fingerprint is the stored content hash (content_hash).
	Fingerprint string
	// Revision is the cheap source revision (source_revision). It is empty for
	// documents that predate revision tracking.
	Revision string
	// Locator is the stored source path (source_locator). It is empty for
	// documents whose bytes RAGFlow holds.
	Locator string
	// ChunkNum is the number of parsed chunks the document serves to retrieval.
	ChunkNum int64
}

// ResolvedDocumentID contains legacy and new connector document IDs.
type ResolvedDocumentID struct {
	DocID             string
	LegacyID          string
	NewID             string
	StoredFingerprint string
	StoredRevision    string
	StoredLocator     string
	// ObsoleteIDs lists candidate IDs that exist in the DB but were not chosen
	// as DocID. The caller should delete these rows to prevent duplicates.
	ObsoleteIDs []string
}

// DocumentStore reads existing connector documents.
type DocumentStore interface {
	ListIDs(ctx context.Context, kbID, sourceType string) (map[string]struct{}, error)
	ListFingerprintsBySourceType(ctx context.Context, kbID, sourceType string) (map[string]string, error)
	GetSyncStatesByIDs(ctx context.Context, kbID, sourceType string, ids []string) (map[string]SyncState, error)
}

// DocumentIDResolver applies Python-compatible legacy/new ID rules.
type DocumentIDResolver struct {
	store DocumentStore
}

// NewDocumentIDResolver creates a document ID resolver.
func NewDocumentIDResolver(store DocumentStore) *DocumentIDResolver {
	return &DocumentIDResolver{store: store}
}

// ListFingerprintsBySourceType returns all fingerprints for one connector namespace.
func (r *DocumentIDResolver) ListFingerprintsBySourceType(ctx context.Context, kbID, sourceType string) (map[string]string, error) {
	return r.store.ListFingerprintsBySourceType(ctx, kbID, sourceType)
}

// Resolve chooses the document that already represents the source in the KB and
// returns its stored state so callers can detect unchanged documents.
//
// Three ID schemes are checked, oldest first, to handle documents imported
// by earlier Python releases. When several exist, the oldest one with parsed
// chunks wins, so retiring the others never removes the only searchable copy:
//   - Hash128(sourceID) — Python v0.24.0–v0.25.1 stored raw hash128(external_id)
//   - Hash128(connectorID+":"+sourceID) — Go and Python v0.27.1 legacy scheme
//   - Hash128(kbID+":"+connectorID+":"+sourceID) — current scheme
//
// Note: Python <= v0.22.1 assigned a random UUID as doc_id and ignored the
// syncer-provided external_id. Documents created by those releases cannot be
// matched by any hash candidate and are outside the scope of this resolver.
func (r *DocumentIDResolver) Resolve(ctx context.Context, kbID, connectorID, sourceType, sourceID string) (ResolvedDocumentID, error) {
	oldestLegacyID := Hash128(sourceID)
	legacyID := Hash128(connectorID + ":" + sourceID)
	newID := Hash128(kbID + ":" + connectorID + ":" + sourceID)

	states, err := r.store.GetSyncStatesByIDs(ctx, kbID, sourceType, []string{oldestLegacyID, legacyID, newID})
	if err != nil {
		return ResolvedDocumentID{}, err
	}

	var existing []string
	for _, candidate := range []string{oldestLegacyID, legacyID, newID} {
		if _, ok := states[candidate]; ok {
			existing = append(existing, candidate)
		}
	}

	docID := newID
	if len(existing) > 0 {
		docID = existing[0]
	}
	for _, candidate := range existing {
		if states[candidate].ChunkNum > 0 {
			docID = candidate
			break
		}
	}

	var obsolete []string
	for _, candidate := range existing {
		if candidate != docID {
			obsolete = append(obsolete, candidate)
		}
	}

	state := states[docID]
	return ResolvedDocumentID{
		DocID:             docID,
		LegacyID:          legacyID,
		NewID:             newID,
		StoredFingerprint: state.Fingerprint,
		StoredRevision:    state.Revision,
		StoredLocator:     state.Locator,
		ObsoleteIDs:       obsolete,
	}, nil
}

// GormDocumentStore reads documents from the current GORM database.
type GormDocumentStore struct{}

// NewGormDocumentStore creates a GORM-backed document store.
func NewGormDocumentStore() *GormDocumentStore {
	return &GormDocumentStore{}
}

// ListIDs returns existing connector document IDs in a KB.
func (s *GormDocumentStore) ListIDs(ctx context.Context, kbID, sourceType string) (map[string]struct{}, error) {
	var docs []entity.Document
	if err := dao.GetDB().WithContext(ctx).Select("id").Where("kb_id = ? AND source_type = ?", kbID, sourceType).Find(&docs).Error; err != nil {
		return nil, err
	}
	result := make(map[string]struct{}, len(docs))
	for _, doc := range docs {
		result[doc.ID] = struct{}{}
	}
	return result, nil
}

// ListFingerprintsBySourceType returns all existing fingerprints for one connector namespace.
func (s *GormDocumentStore) ListFingerprintsBySourceType(ctx context.Context, kbID, sourceType string) (map[string]string, error) {
	var docs []entity.Document
	if err := dao.GetDB().WithContext(ctx).
		Select("id", "content_hash").
		Where("kb_id = ? AND source_type = ?", kbID, sourceType).
		Find(&docs).Error; err != nil {
		return nil, err
	}
	result := make(map[string]string, len(docs))
	for _, doc := range docs {
		if doc.ContentHash == nil {
			result[doc.ID] = ""
			continue
		}
		result[doc.ID] = *doc.ContentHash
	}
	return result, nil
}

// GetSyncStatesByIDs returns the stored source-side state for the requested
// candidate IDs.
func (s *GormDocumentStore) GetSyncStatesByIDs(ctx context.Context, kbID, sourceType string, ids []string) (map[string]SyncState, error) {
	var docs []entity.Document
	if err := dao.GetDB().WithContext(ctx).
		Select("id", "content_hash", "source_revision", "source_locator", "chunk_num").
		Where("kb_id = ? AND source_type = ? AND id IN ?", kbID, sourceType, ids).
		Find(&docs).Error; err != nil {
		return nil, err
	}
	result := make(map[string]SyncState, len(docs))
	for _, doc := range docs {
		state := SyncState{ChunkNum: doc.ChunkNum}
		if doc.ContentHash != nil {
			state.Fingerprint = *doc.ContentHash
		}
		if doc.SourceRevision != nil {
			state.Revision = *doc.SourceRevision
		}
		if doc.SourceLocator != nil {
			state.Locator = *doc.SourceLocator
		}
		result[doc.ID] = state
	}
	return result, nil
}
