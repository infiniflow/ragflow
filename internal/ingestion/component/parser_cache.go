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

package component

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/chunkcache"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"
)

const parserCacheSchemaVersion = "parser-output-v1"

type parserCacheVisionConfig struct {
	DOCXImageContextSize int    `json:"docx_image_context_size"`
	ModelID              string `json:"model_id"`
	SystemPrompt         string `json:"system_prompt"`
	Language             string `json:"language"`
}

type parserCacheConfig struct {
	Version       string                        `json:"version"`
	Filename      string                        `json:"filename"`
	RequestedType string                        `json:"requested_type"`
	FileType      string                        `json:"file_type"`
	TenantID      string                        `json:"tenant_id"`
	Lang          string                        `json:"lang"`
	InlineImages  bool                          `json:"inline_images"`
	Setups        map[string]schema.ParserSetup `json:"setups"`
	EnableVision  bool                          `json:"enable_vision"`
	Vision        parserCacheVisionConfig       `json:"vision"`
}

type parserCachePayload struct {
	Version  int              `json:"version"`
	FileType string           `json:"file_type"`
	JSON     []map[string]any `json:"json"`
	File     map[string]any   `json:"file,omitempty"`
	HasFile  bool             `json:"has_file,omitempty"`
	Warnings []string         `json:"warnings,omitempty"`
}

func (c *ParserComponent) parserCacheStore() chunkcache.Store {
	if c != nil && c.cache != nil {
		return c.cache
	}
	return chunkcache.Client()
}

func parserCacheKey(
	ctx context.Context,
	binary []byte,
	filename string,
	requestedType, fileType utility.FileType,
	inputs map[string]any,
	c *ParserComponent,
	lang, docID string,
) string {
	if c == nil {
		return ""
	}
	chunkID := strings.TrimSpace(docID)
	if chunkID == "" {
		chunkID = strings.TrimSpace(filename)
	}
	if chunkID == "" {
		return ""
	}
	tenantID, _ := getString(inputs, "tenant_id")
	configPayload, err := json.Marshal(parserCacheConfig{
		Version:       parserCacheSchemaVersion,
		Filename:      filename,
		RequestedType: string(requestedType),
		FileType:      string(fileType),
		TenantID:      tenantID,
		Lang:          lang,
		InlineImages:  parser.InlineImagesEnabled(ctx),
		Setups:        c.setups,
		EnableVision:  c.enableVisionEnhancement,
		Vision: parserCacheVisionConfig{
			DOCXImageContextSize: c.vision.docxImageContextSize,
			ModelID:              c.vision.modelID,
			SystemPrompt:         c.vision.systemPrompt,
			Language:             c.vision.language,
		},
	})
	if err != nil {
		return ""
	}
	contentSum := sha256.Sum256(binary)
	configSum := sha256.Sum256(configPayload)
	return chunkcache.Key(
		"parser",
		parserCacheSchemaVersion,
		chunkID,
		hex.EncodeToString(contentSum[:]),
		hex.EncodeToString(configSum[:]),
	)
}

func parserOutputItems(out map[string]any) []parser.DocItem {
	switch items := out["json"].(type) {
	case []parser.DocItem:
		return items
	case []map[string]any:
		return parser.MapsToItems(items)
	default:
		return nil
	}
}

func encodeParserCachePayload(out map[string]any, warnings []string) ([]byte, error) {
	fileType, _ := out["file_type"].(string)
	payload := parserCachePayload{
		Version:  1,
		FileType: fileType,
		JSON:     parser.ItemsToMaps(parserOutputItems(out)),
		Warnings: append([]string(nil), warnings...),
	}
	if file, ok := out["file"].(map[string]any); ok && file != nil {
		payload.File = file
		payload.HasFile = true
	}
	return json.Marshal(payload)
}

func parserItemsFromCache(maps []map[string]any) []parser.DocItem {
	items := make([]parser.DocItem, 0, len(maps))
	for _, item := range maps {
		if item == nil {
			continue
		}
		if docType, _ := item[parser.DocTypeKey].(string); docType == parser.DocTypeTable {
			if rawTable, exists := item["table"]; exists {
				if _, already := rawTable.(*entity.TableData); !already {
					if raw, err := json.Marshal(rawTable); err == nil {
						var table entity.TableData
						if err := json.Unmarshal(raw, &table); err == nil {
							copied := make(map[string]any, len(item))
							for k, v := range item {
								copied[k] = v
							}
							copied["table"] = &table
							item = copied
						}
					}
				}
			}
		}
		items = append(items, parser.DocItemFromMap(item))
	}
	return items
}

func decodeParserCachePayload(
	raw []byte,
	filename, lang, docID, bucket, path string,
) (map[string]any, []string, bool) {
	var payload parserCachePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, nil, false
	}
	if payload.Version != 1 || payload.FileType == "" || payload.JSON == nil {
		return nil, nil, false
	}
	out := map[string]any{
		"name":      filename,
		"file_type": payload.FileType,
		"json":      parserItemsFromCache(payload.JSON),
	}
	if lang != "" {
		out["lang"] = lang
	}
	if payload.HasFile && payload.File != nil {
		out["file"] = payload.File
	}
	if docID != "" {
		out["doc_id"] = docID
	}
	if bucket != "" {
		out["bucket"] = bucket
	}
	if path != "" {
		out["path"] = path
	}
	return out, append([]string(nil), payload.Warnings...), true
}
