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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"

	"gorm.io/gorm"
)

const (
	wikiMapExtractCompileKWD = "wiki_map_extract"
	wikiMapActiveCompileKWD  = "wiki_map_active"
	wikiMapStoreBatchSize    = 500
)

type wikiMapVersionStore struct {
	engine            engine.DocEngine
	db                *gorm.DB
	resolveVectorSize func(context.Context) (int, error)
	// resolveLanguage returns the dataset language a missing Infinity chunk
	// table is created with; nil reads it from the dataset row via db.
	resolveLanguage func(ctx context.Context, datasetID string) (string, error)
	writeMu         sync.Mutex
}

func (s *wikiMapVersionStore) GetWikiMapActiveState(ctx context.Context, tenantID, datasetID, key string) ([]byte, error) {
	if s == nil || s.engine == nil {
		return nil, fmt.Errorf("wiki MAP active-state DocStore is not initialized")
	}
	result, err := s.engine.Search(ctx, &types.SearchRequest{
		IndexNames:   []string{fmt.Sprintf("ragflow_%s", tenantID)},
		KbIDs:        []string{datasetID},
		Limit:        1,
		SelectFields: []string{"id", "compile_kwd", "type_kwd", "content_with_weight"},
		Filter: map[string]interface{}{
			"id":            []string{key},
			"type_kwd":      wikiMapActiveCompileKWD,
			"available_int": 0,
		},
	})
	if err != nil || result == nil || len(result.Chunks) == 0 {
		return nil, err
	}
	payload := mapStoreString(result.Chunks[0]["content_with_weight"])
	if payload == "" {
		return nil, nil
	}
	return []byte(payload), nil
}

func (s *wikiMapVersionStore) PutWikiMapActiveState(ctx context.Context, state kccommon.WikiMapActiveState) error {
	if s == nil || s.engine == nil {
		return fmt.Errorf("wiki MAP active-state DocStore is not initialized")
	}
	if state.Key == "" || state.TenantID == "" || state.DatasetID == "" || state.DocumentID == "" {
		return fmt.Errorf("save Wiki MAP active state: key and scope are required")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.ensureInfinityChunkStore(ctx, state.TenantID, state.DatasetID); err != nil {
		return err
	}
	row := map[string]interface{}{
		"id":                  state.Key,
		"doc_id":              "wiki_map_active:" + state.DocumentID,
		"kb_id":               state.DatasetID,
		"compile_kwd":         "wiki",
		"type_kwd":            wikiMapActiveCompileKWD,
		"scope_kwd":           "doc",
		"source_doc_ids":      []string{state.DocumentID},
		"content_with_weight": string(state.Payload),
		"available_int":       0,
	}
	_, err := s.engine.InsertChunks(ctx, []map[string]interface{}{row}, fmt.Sprintf("ragflow_%s", state.TenantID), state.DatasetID, "")
	return err
}

// PruneWikiMapState removes MAP extract versions older than retention that are
// not referenced by any active MAP snapshot of the dataset. Active snapshots
// are current compile state and stay until they are replaced.
func (s *wikiMapVersionStore) PruneWikiMapState(ctx context.Context, tenantID, datasetID string, retention time.Duration) (int, error) {
	if s == nil || s.engine == nil {
		return 0, fmt.Errorf("wiki MAP version DocStore is not initialized")
	}
	if retention <= 0 || strings.TrimSpace(tenantID) == "" || strings.TrimSpace(datasetID) == "" {
		return 0, nil
	}
	indexName := fmt.Sprintf("ragflow_%s", tenantID)
	activeKeys := make(map[string]struct{})
	activeResult, err := s.engine.Search(ctx, &types.SearchRequest{
		IndexNames:   []string{indexName},
		KbIDs:        []string{datasetID},
		Limit:        5000,
		SelectFields: []string{"id", "compile_kwd", "type_kwd", "content_with_weight"},
		Filter: map[string]interface{}{
			"type_kwd":      wikiMapActiveCompileKWD,
			"available_int": 0,
		},
	})
	if err != nil {
		return 0, fmt.Errorf("prune wiki MAP state: load active state: %w", err)
	}
	if activeResult != nil {
		for _, row := range activeResult.Chunks {
			if types.CompilationRowType(row) != wikiMapActiveCompileKWD {
				continue
			}
			payload := mapStoreString(row["content_with_weight"])
			if payload == "" {
				continue
			}
			var snapshot struct {
				Chunks map[string]struct {
					Key string `json:"key"`
				} `json:"chunks"`
			}
			if err := json.Unmarshal([]byte(payload), &snapshot); err != nil {
				continue
			}
			for _, chunk := range snapshot.Chunks {
				if chunk.Key != "" {
					activeKeys[chunk.Key] = struct{}{}
				}
			}
		}
	}
	cutoff := float64(time.Now().Add(-retention).Unix())
	oldResult, err := s.engine.Search(ctx, &types.SearchRequest{
		IndexNames:   []string{indexName},
		KbIDs:        []string{datasetID},
		Limit:        2000,
		SelectFields: []string{"id", "compile_kwd", "type_kwd", "create_timestamp_flt"},
		Filter: map[string]interface{}{
			"type_kwd":      wikiMapExtractCompileKWD,
			"available_int": 0,
			"create_timestamp_flt": map[string]interface{}{
				"gt": 0.0,
				"lt": cutoff,
			},
		},
	})
	if err != nil {
		return 0, fmt.Errorf("prune wiki MAP state: load old versions: %w", err)
	}
	if oldResult == nil || len(oldResult.Chunks) == 0 {
		return 0, nil
	}
	ids := make([]string, 0, len(oldResult.Chunks))
	for _, row := range oldResult.Chunks {
		if types.CompilationRowType(row) != wikiMapExtractCompileKWD {
			continue
		}
		id := mapStoreString(row["id"])
		if id == "" {
			continue
		}
		if _, active := activeKeys[id]; active {
			continue
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return 0, nil
	}
	if _, err := s.engine.DeleteChunks(ctx, map[string]interface{}{"id": ids, "kb_id": datasetID}, indexName, datasetID); err != nil {
		return 0, fmt.Errorf("prune wiki MAP state: delete versions: %w", err)
	}
	return len(ids), nil
}

// NewWikiMapVersionStoreWithVectorSizeResolver creates a Wiki MAP store that
// can initialize an Infinity chunk table before inserting metadata-only MAP
// rows. Elasticsearch does not need this resolver because it can create its
// mapping dynamically.
func NewWikiMapVersionStoreWithVectorSizeResolver(
	db *gorm.DB,
	docEngine engine.DocEngine,
	resolveVectorSize func(context.Context) (int, error),
) kccommon.WikiMapVersionStore {
	return &wikiMapVersionStore{
		engine:            docEngine,
		db:                db,
		resolveVectorSize: resolveVectorSize,
	}
}

func (s *wikiMapVersionStore) ensureInfinityChunkStore(ctx context.Context, tenantID, datasetID string) error {
	if engine.Type(s.engine) != engine.EngineInfinity {
		return nil
	}
	baseName := fmt.Sprintf("ragflow_%s", tenantID)
	exists, err := s.engine.ChunkStoreExists(ctx, baseName, datasetID)
	if err != nil {
		return fmt.Errorf("check Infinity chunk store for Wiki MAP: %w", err)
	}
	if exists {
		return nil
	}
	if s.resolveVectorSize == nil {
		return fmt.Errorf("initialize Infinity chunk store for Wiki MAP: vector-size resolver is not configured")
	}
	vectorSize, err := s.resolveVectorSize(ctx)
	if err != nil {
		return fmt.Errorf("resolve Wiki MAP vector size: %w", err)
	}
	if vectorSize <= 0 {
		return fmt.Errorf("resolve Wiki MAP vector size: got %d", vectorSize)
	}
	// The table is the dataset's chunk table, and Infinity fixes its fulltext
	// analyzer here, so it has to be created with the dataset language.
	resolveLanguage := s.resolveLanguage
	if resolveLanguage == nil {
		resolveLanguage = func(ctx context.Context, datasetID string) (string, error) {
			return datasetLanguageByID(ctx, s.db, datasetID)
		}
	}
	language, err := resolveLanguage(ctx, datasetID)
	if err != nil {
		return fmt.Errorf("resolve Wiki MAP dataset language: %w", err)
	}
	if err := s.engine.CreateChunkStore(ctx, baseName, datasetID, vectorSize, "", language); err != nil {
		return fmt.Errorf("initialize Infinity chunk store for Wiki MAP: %w", err)
	}
	return nil
}

// datasetLanguageByID reads the dataset's language, "" when it is unset (or
// when no database handle was wired — the caller then tokenizes as English).
func datasetLanguageByID(ctx context.Context, db *gorm.DB, datasetID string) (string, error) {
	if db == nil {
		return "", nil
	}
	kb, err := dao.NewKnowledgebaseDAO().GetByID(ctx, db, datasetID)
	if err != nil {
		return "", err
	}
	if kb.Language == nil {
		return "", nil
	}
	return *kb.Language, nil
}

func (s *wikiMapVersionStore) GetWikiMapVersions(ctx context.Context, tenantID, datasetID string, keys []string) (map[string][]byte, error) {
	out := make(map[string][]byte, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	if s == nil || s.engine == nil {
		return nil, fmt.Errorf("wiki MAP version DocStore is not initialized")
	}
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(datasetID) == "" {
		return nil, fmt.Errorf("load Wiki MAP versions: tenant_id and dataset_id are required")
	}
	for start := 0; start < len(keys); start += wikiMapStoreBatchSize {
		end := min(start+wikiMapStoreBatchSize, len(keys))
		result, err := s.engine.Search(ctx, &types.SearchRequest{
			IndexNames: []string{fmt.Sprintf("ragflow_%s", tenantID)},
			KbIDs:      []string{datasetID},
			Limit:      end - start,
			SelectFields: []string{
				"id", "compile_kwd", "type_kwd", "content_with_weight",
			},
			Filter: map[string]interface{}{
				"id":            keys[start:end],
				"type_kwd":      wikiMapExtractCompileKWD,
				"available_int": 0,
			},
		})
		if err != nil {
			return nil, fmt.Errorf("load Wiki MAP versions: %w", err)
		}
		if result == nil {
			continue
		}
		for _, row := range result.Chunks {
			if types.CompilationRowType(row) != wikiMapExtractCompileKWD {
				continue
			}
			id := mapStoreString(row["id"])
			payload := mapStoreString(row["content_with_weight"])
			if id != "" && payload != "" {
				out[id] = []byte(payload)
			}
		}
	}
	return out, nil
}

func (s *wikiMapVersionStore) PutWikiMapVersions(ctx context.Context, versions []kccommon.WikiMapVersion) error {
	if len(versions) == 0 {
		return nil
	}
	if s == nil || s.engine == nil {
		return fmt.Errorf("wiki MAP version DocStore is not initialized")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	byScope := make(map[string][]kccommon.WikiMapVersion)
	for _, version := range versions {
		if version.Key == "" || version.DatasetID == "" || version.TenantID == "" {
			return fmt.Errorf("save Wiki MAP version: key, tenant_id, and dataset_id are required")
		}
		scope := version.TenantID + "\x00" + version.DatasetID
		byScope[scope] = append(byScope[scope], version)
	}
	for _, scopedVersions := range byScope {
		if err := s.ensureInfinityChunkStore(ctx, scopedVersions[0].TenantID, scopedVersions[0].DatasetID); err != nil {
			return err
		}
		for start := 0; start < len(scopedVersions); start += wikiMapStoreBatchSize {
			end := min(start+wikiMapStoreBatchSize, len(scopedVersions))
			batch := scopedVersions[start:end]
			keys := make([]string, len(batch))
			for i := range batch {
				keys[i] = batch[i].Key
			}
			existing, err := s.GetWikiMapVersions(ctx, batch[0].TenantID, batch[0].DatasetID, keys)
			if err != nil {
				return err
			}
			rows := make([]map[string]interface{}, 0, len(batch))
			for _, version := range batch {
				if _, exists := existing[version.Key]; !exists {
					rows = append(rows, wikiMapVersionRow(version))
				}
			}
			if len(rows) == 0 {
				continue
			}
			if _, err := s.engine.InsertChunks(ctx, rows, fmt.Sprintf("ragflow_%s", batch[0].TenantID), batch[0].DatasetID, ""); err != nil {
				return fmt.Errorf("save Wiki MAP versions: %w", err)
			}
		}
	}
	return nil
}

func wikiMapVersionRow(version kccommon.WikiMapVersion) map[string]interface{} {
	return map[string]interface{}{
		"id": version.Key,
		// Keep immutable MAP history in a separate document namespace so source
		// document deletion cannot remove a reusable chunk/hash version.
		"doc_id":               wikiMapCacheDocID(version.DocumentID),
		"kb_id":                version.DatasetID,
		"compile_kwd":          "wiki",
		"type_kwd":             wikiMapExtractCompileKWD,
		"scope_kwd":            "doc",
		"source_chunk_ids":     []string{version.ChunkID},
		"source_doc_ids":       []string{version.DocumentID},
		"chunk_hash_kwd":       version.ContentHash,
		"input_hash_kwd":       wikiMapInputFingerprint(version),
		"content_with_weight":  string(version.Payload),
		"create_timestamp_flt": float64(time.Now().Unix()),
		"available_int":        0,
	}
}

// WikiMapCacheDocID is the doc_id namespace a document's MAP extract cache
// lives under. A caller that reclaims the cache of a document no version can
// restore needs the same spelling the writer used, which is why this is the
// exported form of the store's own prefix rather than a literal at the call
// site: a drifted second spelling would delete nothing and look like a success.
func WikiMapCacheDocID(documentID string) string {
	return wikiMapCacheDocID(documentID)
}

func wikiMapCacheDocID(documentID string) string {
	return "wiki_map_cache:" + documentID
}

func wikiMapInputFingerprint(version kccommon.WikiMapVersion) string {
	sum := sha256.Sum256([]byte(version.TemplateFingerprint + "\x00" + version.LLMFingerprint))
	return hex.EncodeToString(sum[:])
}

func mapStoreString(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case []string:
		if len(typed) == 1 {
			return strings.TrimSpace(typed[0])
		}
	case []interface{}:
		if len(typed) == 1 {
			if value, ok := typed[0].(string); ok {
				return strings.TrimSpace(value)
			}
		}
	}
	return ""
}
