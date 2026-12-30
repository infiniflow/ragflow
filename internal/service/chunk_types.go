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
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/entity"
)

// RetrievalTestRequest retrieval test request
type RetrievalTestRequest struct {
	Datasets               common.StringSlice     `json:"dataset_ids" binding:"required"` // string or []string
	Question               string                 `json:"question"`
	Page                   *int                   `json:"page,omitempty"`
	Size                   *int                   `json:"size,omitempty"`
	RerankCandidatesCount  *int                   `json:"rerank_candidates_count,omitempty"`
	DocIDs                 []string               `json:"doc_ids,omitempty"`
	TopK                   *int                   `json:"top_k,omitempty"`
	CrossLanguages         []string               `json:"cross_languages,omitempty"`
	SearchID               *string                `json:"search_id,omitempty"`
	Filter                 map[string]interface{} `json:"meta_data_filter,omitempty"`
	TenantRerankID         *string                `json:"tenant_rerank_id,omitempty"`
	RerankID               *string                `json:"rerank_id,omitempty"`
	Keyword                *bool                  `json:"keyword,omitempty"`
	Highlight              *bool                  `json:"highlight,omitempty"`
	SimilarityThreshold    *float64               `json:"similarity_threshold,omitempty"`
	VectorSimilarityWeight *float64               `json:"vector_similarity_weight,omitempty"`
}

// RetrievalTestResponse retrieval test response
type RetrievalTestResponse struct {
	Chunks  []map[string]interface{} `json:"chunks"`
	DocAggs []map[string]interface{} `json:"doc_aggs"`
	Labels  *map[string]float64      `json:"labels"`
	Total   int64                    `json:"total"`
}

// GetChunkRequest request for getting a chunk by ID
type GetChunkRequest struct {
	DatasetID  string `json:"dataset_id"`
	DocumentID string `json:"document_id"`
	ChunkID    string `json:"chunk_id"`
}

// GetChunkResponse response for getting a chunk
type GetChunkResponse struct {
	Chunk map[string]interface{} `json:"chunk"`
}

// ParseFileRequest is the request body for reparsing documents in a dataset.
type ParseFileRequest struct {
	DocumentIDs []string `json:"document_ids"`
}

// AddChunkRequest request for adding a chunk
type AddChunkRequest struct {
	DatasetID         string      `json:"dataset_id"`
	DocumentID        string      `json:"document_id"`
	Content           string      `json:"content"`
	ImportantKeywords []string    `json:"important_keywords,omitempty"`
	Questions         []string    `json:"questions,omitempty"`
	TagKwd            []string    `json:"tag_kwd,omitempty"`
	TagFeas           interface{} `json:"tag_feas,omitempty"`
	ImageBase64       *string     `json:"image_base64,omitempty"`
}

// AddChunkResponse response for adding a chunk
type AddChunkResponse struct {
	Chunk map[string]interface{} `json:"chunk"`
}

// PendingChunk builds the client-visible identity of a chunk that is about to
// be written by the background add task. The id is deterministic (a hash of
// the text and document id), so it can be handed back with the "processing"
// acknowledgement and used by SDK/HTTP clients to track the pending chunk.
// The returned fields mirror AddChunkResponse.Chunk so callers see the same
// shape whether the write is synchronous or queued.
func PendingChunk(req *AddChunkRequest) map[string]interface{} {
	chunkID := common.ChunkID(req.DocumentID, req.Content)
	chunk := map[string]interface{}{
		"id":                 chunkID,
		"content":            req.Content,
		"dataset_id":         req.DatasetID,
		"document_id":        req.DocumentID,
		"important_keywords": req.ImportantKeywords,
		"tag_kwd":            req.TagKwd,
	}
	// A nil slice stored in the map is a non-nil interface but encodes as null.
	if req.ImportantKeywords == nil {
		chunk["important_keywords"] = []string{}
	}
	if req.TagKwd == nil {
		chunk["tag_kwd"] = []string{}
	}
	questions := make([]string, 0, len(req.Questions))
	for _, q := range req.Questions {
		if trimmed := strings.TrimSpace(q); trimmed != "" {
			questions = append(questions, trimmed)
		}
	}
	chunk["questions"] = questions
	// No image_id here: the real value embeds a hash of the uploaded image
	// bytes, which is only known after the background task stores the image.
	// A fabricated "<dataset>-<chunkID>" would be a storage key that never
	// exists; clients must GET the chunk later to obtain the real image_id.
	return chunk
}

// ErrorCoder exposes an application error code alongside an error string.
type ErrorCoder interface {
	error
	Code() common.ErrorCode
}

type StopParsingRequest struct {
	DocumentIDs []string `json:"document_ids"`
}

type StopParsingResponse struct {
	Data    map[string]interface{}
	Message string
}

func CheckDuplicateIDs(docList []string, idType string) ([]string, []string) {
	uniqueDocIDs := make([]string, 0)
	duplicateMessages := make([]string, 0)
	idCount := make(map[string]int)

	for _, docID := range docList {
		idCount[docID] += 1
	}

	for id, count := range idCount {
		if count > 1 {
			duplicateMessages = append(duplicateMessages, fmt.Sprintf("Duplicate %s ids: %s", idType, id))
		}
		uniqueDocIDs = append(uniqueDocIDs, id)
	}
	return uniqueDocIDs, duplicateMessages
}

func IndexName(uid string) string {
	return fmt.Sprintf("ragflow_%s", uid)
}

// ListChunksRequest request for listing chunks
type ListChunksRequest struct {
	DatasetID string   `json:"dataset_id,omitempty"`
	DocID     string   `json:"doc_id" binding:"required"`
	ChunkIDs  []string `json:"chunk_ids,omitempty"`
	// ChunkIDPrefix narrows the list to ids starting with it: the partial form of
	// ChunkIDs.
	ChunkIDPrefix string `json:"chunk_id_prefix,omitempty"`
	Page          *int   `json:"page,omitempty"`
	Size          *int   `json:"size,omitempty"`
	Keywords      string `json:"keywords,omitempty"`
	AvailableInt  *int   `json:"available_int,omitempty"`
}

// Chunk ids are 16 lowercase hex digits (common.ChunkID: %016x of a hash). Compiled
// rows carry 64-digit ids, but the list hides them.
const (
	// ChunkIDPrefixPattern matches a whole chunk id or a leading part of one.
	ChunkIDPrefixPattern = `^[0-9a-f]{1,16}$`
)

var chunkIDPrefixRE = regexp.MustCompile(ChunkIDPrefixPattern)

// IsChunkIDPrefix reports whether value can be a whole chunk id or a leading part
// of one.
func IsChunkIDPrefix(value string) bool {
	return chunkIDPrefixRE.MatchString(strings.ToLower(strings.TrimSpace(value)))
}

// NormalizeChunkIDPrefix lowercases and trims the one prefix a request may carry,
// returning "" for a value that cannot lead a chunk id.
func NormalizeChunkIDPrefix(raw string) string {
	prefix := strings.ToLower(strings.TrimSpace(raw))
	if !chunkIDPrefixRE.MatchString(prefix) {
		return ""
	}
	return prefix
}

// ListChunksResponse response for listing chunks
type ListChunksResponse struct {
	Chunks []map[string]interface{} `json:"chunks"`
	Doc    map[string]interface{}   `json:"doc"`
	Total  int64                    `json:"total"`
}

// UpdateChunkRequest request for updating a chunk
type UpdateChunkRequest struct {
	DatasetID    string        `json:"dataset_id"`
	DocumentID   string        `json:"document_id"`
	ChunkID      string        `json:"chunk_id"`
	Content      *string       `json:"content,omitempty"`
	ImportantKwd []string      `json:"important_keywords,omitempty"`
	Questions    []string      `json:"questions,omitempty"`
	Available    *bool         `json:"available,omitempty"`
	Positions    []interface{} `json:"positions,omitempty"`
	TagKwd       []string      `json:"tag_kwd,omitempty"`
	TagFeas      interface{}   `json:"tag_feas,omitempty"`
	// ImageBase64 and ImageUpdateMode replace or drop the chunk's stored image.
	// ImageUpdateMode is one of append (default), replace, remove.
	ImageBase64     *string `json:"image_base64,omitempty"`
	ImageUpdateMode *string `json:"image_update_mode,omitempty"`
	// ExpectedVersion carries the chunk version the caller read before
	// editing. An edition that keeps a chunk history compares it against the
	// current version and rejects the edit with a conflict when another edit
	// landed first; editions without history reject the field outright.
	ExpectedVersion *int `json:"expected_version,omitempty"`
}

var ErrChunkHasChildren = errors.New("delete all children of the parent chunk together")

// RemoveChunksRequest request for removing chunks
type RemoveChunksRequest struct {
	DatasetID string   `json:"-"`
	DocID     string   `json:"doc_id"`
	ChunkIDs  []string `json:"chunk_ids,omitempty"`
	DeleteAll bool     `json:"delete_all,omitempty"`
}

// SourcedChunk is a typed, normalized view over a retrieval result chunk.
// It decouples the ask pipeline (KbPrompt, ChunksFormat) from the raw
// map[string]interface{} that flows through the retrieval engine.
type SourcedChunk struct {
	ID               string // chunk_id or id
	Content          string // content_with_weight or content
	DocID            string // doc_id or document_id
	DocName          string // docnm_kwd or document_name
	DatasetID        string // kb_id or dataset_id
	ImageID          string // image_id or img_id
	ImageRefs        []entity.ChunkImageRef
	ImageEvidence    []string               `json:"-"`
	Positions        interface{}            // positions or position_int
	URL              string                 // url
	Similarity       float64                // similarity score
	VectorSimilarity float64                // vector_similarity score
	TermSimilarity   float64                // term_similarity score
	DocType          string                 // doc_type_kwd or doc_type
	DocumentMetadata map[string]interface{} // document_metadata
}

// NewSourcedChunks normalizes raw retrieval chunks into typed SourcedChunk values.
// It handles the key aliases used by different engine backends (ES, Infinity).
func NewSourcedChunks(raw []map[string]interface{}) []SourcedChunk {
	out := make([]SourcedChunk, 0, len(raw))
	for _, ck := range raw {
		if ck == nil {
			continue
		}
		descriptions, _ := ck["matched_image_descriptions"].([]string)
		out = append(out, SourcedChunk{
			ImageEvidence:    descriptions,
			ID:               getStr(ck, "chunk_id", "id"),
			Content:          getStr(ck, "content_with_weight", "content"),
			DocID:            getStr(ck, "doc_id", "document_id"),
			DocName:          getStr(ck, "docnm_kwd", "document_name"),
			DatasetID:        getStr(ck, "kb_id", "dataset_id"),
			ImageID:          getStr(ck, "image_id", "img_id"),
			ImageRefs:        entity.DecodeChunkImageRefs(ck),
			Positions:        getPositions(ck, "positions", "position_int"),
			URL:              getStr(ck, "url"),
			Similarity:       getFloat(ck, "similarity"),
			VectorSimilarity: getFloat(ck, "vector_similarity"),
			TermSimilarity:   getFloat(ck, "term_similarity"),
			DocType:          getStr(ck, "doc_type_kwd", "doc_type"),
			DocumentMetadata: getMap(ck, "document_metadata"),
		})
	}
	return out
}

// getPositions returns the first present, non-empty value for keys. Numeric
// arrays (for example [[2,0,0,0,0]] positions) are preserved as-is so callers
// can expose the structured citation payload.
func getPositions(m map[string]interface{}, keys ...string) interface{} {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		if s, ok := v.(string); ok && s == "" {
			continue
		}
		return v
	}
	return nil
}

// getStr tries each key in order and returns the first non-empty string value.
// The first key is the primary name; subsequent keys are fallback aliases
// used by different engine backends (e.g. "content_with_weight" vs "content").
func getStr(m map[string]interface{}, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

// getFloat extracts a float64 value from the map, handling the various
// numeric types that different JSON decoders and engine drivers may produce
// (float64, float32, json.Number, int, int64).
func getFloat(m map[string]interface{}, key string) float64 {
	if v, ok := m[key]; ok {
		switch f := v.(type) {
		case float64:
			return f
		case float32:
			return float64(f)
		case json.Number:
			if n, err := f.Float64(); err == nil {
				return n
			}
		case int:
			return float64(f)
		case int64:
			return float64(f)
		}
	}
	return 0
}

func getMap(m map[string]interface{}, key string) map[string]interface{} {
	if v, ok := m[key]; ok {
		if mm, ok := v.(map[string]interface{}); ok {
			// Return a shallow copy so callers cannot mutate the original chunk data.
			out := make(map[string]interface{}, len(mm))
			for k, val := range mm {
				out[k] = val
			}
			return out
		}
	}
	return nil
}
