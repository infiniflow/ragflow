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
	"fmt"
	"strings"
	"sync"

	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"

	"gorm.io/gorm"
)

const (
	wikiMapExtractCompileKWD    = "wiki_map_extract"
	wikiMapActiveCompileKWD     = "wiki_map_active"
	wikiRefineResultCompileKWD  = "wiki_refine_result"
	wikiRewriteResultCompileKWD = "wiki_rewrite_result"
	wikiMapStoreBatchSize       = 500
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

func (s *wikiMapVersionStore) getCachedCompilationResult(ctx context.Context, tenantID, datasetID, key, rowType, label string) ([]byte, bool, error) {
	if s == nil || s.engine == nil {
		return nil, false, fmt.Errorf("wiki %s DocStore is not initialized", label)
	}
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(datasetID) == "" || strings.TrimSpace(key) == "" {
		return nil, false, nil
	}
	result, err := s.engine.Search(ctx, &types.SearchRequest{
		IndexNames:   []string{fmt.Sprintf("ragflow_%s", tenantID)},
		KbIDs:        []string{datasetID},
		Limit:        1,
		SelectFields: []string{"id", "compile_kwd", "type_kwd", "content_with_weight"},
		Filter: map[string]interface{}{
			"id":            []string{key},
			"type_kwd":      rowType,
			"available_int": 0,
		},
	})
	if err != nil {
		return nil, false, err
	}
	if result == nil || len(result.Chunks) == 0 {
		return nil, false, nil
	}
	row := result.Chunks[0]
	if types.CompilationRowType(row) != rowType {
		return nil, false, nil
	}
	payload := mapStoreString(row["content_with_weight"])
	if payload == "" {
		return nil, false, nil
	}
	return []byte(payload), true, nil
}

func (s *wikiMapVersionStore) putCachedCompilationResult(ctx context.Context, tenantID, datasetID, documentID, key, rowType, docPrefix, scopeKWD, label string, payload []byte) error {
	if s == nil || s.engine == nil {
		return fmt.Errorf("wiki %s DocStore is not initialized", label)
	}
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(datasetID) == "" ||
		strings.TrimSpace(documentID) == "" || strings.TrimSpace(key) == "" || len(payload) == 0 {
		return fmt.Errorf("save Wiki %s: scope, key, and payload are required", label)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, exists, err := s.getCachedCompilationResult(ctx, tenantID, datasetID, key, rowType, label); err != nil {
		return err
	} else if exists {
		return nil
	}
	if err := s.ensureInfinityChunkStore(ctx, tenantID, datasetID); err != nil {
		return err
	}
	row := map[string]interface{}{
		"id":                  key,
		"doc_id":              docPrefix + documentID,
		"kb_id":               datasetID,
		"compile_kwd":         "wiki",
		"type_kwd":            rowType,
		"scope_kwd":           scopeKWD,
		"source_doc_ids":      []string{documentID},
		"content_with_weight": string(payload),
		"available_int":       0,
	}
	_, err := s.engine.InsertChunks(ctx, []map[string]interface{}{row}, fmt.Sprintf("ragflow_%s", tenantID), datasetID, "")
	if err != nil {
		return fmt.Errorf("save Wiki %s: %w", label, err)
	}
	return nil
}

func (s *wikiMapVersionStore) GetWikiRefineResult(ctx context.Context, tenantID, datasetID, key string) ([]byte, bool, error) {
	return s.getCachedCompilationResult(ctx, tenantID, datasetID, key, wikiRefineResultCompileKWD, "REFINE cache")
}

func (s *wikiMapVersionStore) PutWikiRefineResult(ctx context.Context, tenantID, datasetID, documentID, key string, payload []byte) error {
	return s.putCachedCompilationResult(ctx, tenantID, datasetID, documentID, key,
		wikiRefineResultCompileKWD, "wiki_refine_cache:", "doc", "REFINE result", payload)
}

// GetWikiRewriteResult reads one completed dataset-level wiki page rewrite.
func (s *wikiMapVersionStore) GetWikiRewriteResult(ctx context.Context, tenantID, datasetID, key string) ([]byte, bool, error) {
	return s.getCachedCompilationResult(ctx, tenantID, datasetID, key, wikiRewriteResultCompileKWD, "rewrite cache")
}

// PutWikiRewriteResult stores one dataset-level wiki page rewrite result.
func (s *wikiMapVersionStore) PutWikiRewriteResult(ctx context.Context, tenantID, datasetID, documentID, key string, payload []byte) error {
	return s.putCachedCompilationResult(ctx, tenantID, datasetID, documentID, key,
		wikiRewriteResultCompileKWD, "wiki_rewrite_cache:", "dataset", "Wiki rewrite result", payload)
}

func wikiPromptResultCacheKey(version string, parts ...string) string {
	h := sha256.New()
	_, _ = h.Write([]byte(version))
	for _, part := range parts {
		_, _ = fmt.Fprintf(h, "\x00%d:%s", len(part), part)
	}
	return hex.EncodeToString(h.Sum(nil))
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
		"doc_id":              wikiMapCacheDocID(version.DocumentID),
		"kb_id":               version.DatasetID,
		"compile_kwd":         "wiki",
		"type_kwd":            wikiMapExtractCompileKWD,
		"scope_kwd":           "doc",
		"source_chunk_ids":    []string{version.ChunkID},
		"source_doc_ids":      []string{version.DocumentID},
		"chunk_hash_kwd":      version.ContentHash,
		"input_hash_kwd":      wikiMapInputFingerprint(version),
		"content_with_weight": string(version.Payload),
		"available_int":       0,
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
