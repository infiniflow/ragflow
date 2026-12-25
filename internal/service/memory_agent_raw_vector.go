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
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/permission"
)

// rawVectorSize reads only the configured model catalog. Saving a Raw must work
// with the embedding endpoint offline.
func rawVectorSize(info *models.ModelInfo) (int, error) {
	if info != nil && info.Catalog != nil {
		catalog := info.Catalog
		if catalog.MaxDimension != nil && *catalog.MaxDimension > 0 {
			return *catalog.MaxDimension, nil
		}
		best := 0
		for _, dim := range catalog.Dimensions {
			if dim > best {
				best = dim
			}
		}
		if best > 0 {
			return best, nil
		}
	}
	if info != nil && strings.EqualFold(strings.TrimSpace(info.ProviderName), "Builtin") {
		// Builtin embedding models ship in the desktop app without a provider
		// catalog row; their known embedding dimensions still allow Raw to be
		// persisted offline while async vector backfill waits for a local TEI.
		switch strings.TrimSpace(info.Name) {
		case "BAAI/bge-small-en-v1.5":
			return 384, nil
		case "BAAI/bge-m3", "Qwen/Qwen3-Embedding-0.6B":
			return 1024, nil
		}
	}
	return 0, errors.New("embedding model has no configured vector size")
}

func (s *MemoryService) resolveRawVectorSize(ctx context.Context, mem *entity.Memory) (int, error) {
	if s == nil || s.db == nil || mem == nil {
		return 0, errors.New("memory is not initialized")
	}
	modelCtx := permission.WithIdentity(ctx, mem.UserID, mem.TenantID)
	info, err := NewModelFactory().ResolveInfo(modelCtx, entity.ModelTypeEmbedding, mem.EmbdID)
	if err != nil {
		return 0, fmt.Errorf("resolve memory embedding model: %w", err)
	}
	size, err := rawVectorSize(info)
	if err != nil {
		return 0, fmt.Errorf("configure the embedding model dimension before saving: %w", err)
	}
	return size, nil
}

// ReconcileRawVectors fills captured Raw vectors in place after the Raw row is
// durable. It never replaces the original document, so ES/OpenSearch partial
// updates and Infinity in-place column updates preserve the raw text.
func (s *MemoryService) ReconcileRawVectors(ctx context.Context, limit int) error {
	if s == nil || s.db == nil || s.docEngine == nil {
		return nil
	}
	if !s.db.Migrator().HasTable(&entity.MemoryRawSource{}) {
		return nil
	}
	if limit <= 0 {
		limit = 10
	}
	var sources []entity.MemoryRawSource
	now := memoryNow()
	if err := s.db.WithContext(ctx).
		Where("vector_ready = ? AND visible = ? AND forgotten = ? AND (next_vector_retry_at IS NULL OR next_vector_retry_at <= ?)", false, true, false, now).
		Limit(limit).Find(&sources).Error; err != nil {
		return err
	}
	var allErr error
	for _, source := range sources {
		if ctx.Err() != nil {
			return errors.Join(allErr, ctx.Err())
		}
		err := s.reconcileOneRawVector(ctx, &source)
		if err != nil {
			retry := now.Add(30 * time.Second)
			writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			updateErr := s.db.WithContext(writeCtx).Model(&entity.MemoryRawSource{}).
				Where("id = ? AND vector_ready = ?", source.ID, false).Update("next_vector_retry_at", retry).Error
			cancel()
			allErr = errors.Join(allErr, fmt.Errorf("Raw vector reconciliation: %w", err), updateErr)
		}
	}
	return allErr
}

// reconcileOneRawVector resolves the model and embeds outside any held
// database transaction; the final comparison/update re-checks source visibility
// and version so a withdrawn source can never be restored by a stale task.
func (s *MemoryService) reconcileOneRawVector(ctx context.Context, source *entity.MemoryRawSource) error {
	var current entity.MemoryRawSource
	if err := s.db.WithContext(ctx).Where("id = ?", source.ID).Take(&current).Error; err != nil {
		return err
	}
	if current.VectorReady || !current.Visible || current.Forgotten {
		return nil
	}
	var mem entity.Memory
	if err := s.db.WithContext(ctx).Where("id = ?", current.MemoryID).Take(&mem).Error; err != nil {
		return err
	}
	row, err := s.docEngine.GetChunk(ctx, MemoryIndexName(mem.TenantID), current.ID, []string{mem.ID})
	if err != nil {
		return err
	}
	doc, ok := row.(map[string]any)
	if !ok || !memoryAgentRowVisible(doc) {
		return errors.New("Raw source is not readable")
	}
	var stored storedRawCapture
	if err := json.Unmarshal([]byte(memoryStringParam(doc["raw_input_json"])), &stored); err != nil {
		return fmt.Errorf("decode stored raw input: %w", err)
	}
	size := stored.VectorSize
	if size <= 0 {
		return errors.New("missing stored raw vector size")
	}
	modelCtx := permission.WithIdentity(ctx, mem.UserID, mem.TenantID)
	embeddingModel, err := NewModelFactory().NewEmbeddingModel(modelCtx, mem.EmbdID)
	if err != nil {
		return fmt.Errorf("resolve embedding model: %w", err)
	}
	vectors, err := embeddingModel.Embed(modelCtx, models.EmbedRequest{Texts: []string{memoryStringParam(doc["content"])}}, &models.EmbeddingConfig{Dimension: size}, nil)
	if err != nil {
		return fmt.Errorf("embed raw memory: %w", err)
	}
	if len(vectors) != 1 || len(vectors[0].Embedding) != size {
		return fmt.Errorf("expected one raw embedding of dimension %d", size)
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked entity.MemoryRawSource
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", current.ID).Take(&locked).Error; err != nil {
			return err
		}
		if locked.VectorReady || !locked.Visible || locked.Forgotten || locked.Version != current.Version {
			return nil
		}
		if err := s.docEngine.UpdateChunks(ctx, map[string]any{"id": locked.ID}, map[string]any{common.VectorColumnName(size): vectors[0].Embedding}, MemoryIndexName(mem.TenantID), mem.ID); err != nil {
			return err
		}
		return tx.Model(&locked).Updates(map[string]any{"vector_ready": true, "vector_size": size, "next_vector_retry_at": nil}).Error
	})
}

// rawVectorSupported keeps the engine capability check in one place.
func rawVectorSupported(e engine.DocEngine) bool { return supportsModelIndependentRaw(e) }
