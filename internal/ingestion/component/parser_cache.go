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
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	ragcommon "ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/chunkcache"
	"ragflow/internal/ingestion/component/globals"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/media"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"
)

const (
	parserCacheSchemaVersion             = "parser-output-v3"
	parserCacheImageMarker               = "_parser_cache_image"
	defaultParserCacheMaxImageBytes      = int64(4 << 20)
	defaultParserCacheMaxTotalImageBytes = int64(16 << 20)
	defaultParserCacheMaxImages          = 64
)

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
	KBID          string                        `json:"kb_id"`
	Lang          string                        `json:"lang"`
	InlineImages  bool                          `json:"inline_images"`
	Setups        map[string]schema.ParserSetup `json:"setups"`
	EnableVision  bool                          `json:"enable_vision"`
	Vision        parserCacheVisionConfig       `json:"vision"`
}

type parserCacheImage struct {
	Key    string `json:"key"`
	Format string `json:"format"`
	MIME   string `json:"mime"`
	Size   int64  `json:"size,omitempty"`
}

type parserCachePayload struct {
	Version  int                         `json:"version"`
	FileType string                      `json:"file_type"`
	JSON     []map[string]any            `json:"json"`
	File     map[string]any              `json:"file,omitempty"`
	HasFile  bool                        `json:"has_file,omitempty"`
	Warnings []string                    `json:"warnings,omitempty"`
	Images   map[string]parserCacheImage `json:"images,omitempty"`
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
	kbID := globals.GlobalOrInput(ctx, inputs, "kb_id", "")
	configPayload, err := json.Marshal(parserCacheConfig{
		Version:       parserCacheSchemaVersion,
		Filename:      filename,
		RequestedType: string(requestedType),
		FileType:      string(fileType),
		TenantID:      tenantID,
		KBID:          kbID,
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

func parserCacheImageKey(cacheKey, digest string) string {
	if cacheKey == "" || digest == "" {
		return ""
	}
	return chunkcache.Key("parser-img", parserCacheSchemaVersion, cacheKey, digest)
}

// encodeParserCachePayload caches text/table/file metadata and moves image
// bytes into chunkcache keys owned by the same cache entry. The image keys are
// recorded in the task manifest by chunkcache.Set and expire with the same TTL,
// so no extra MinIO objects are created for parser-cache intermediates.
func parserCacheImageLimits() (int64, int64, int) {
	maxImage := defaultParserCacheMaxImageBytes
	if n := ragcommon.GetEnvInt("RAGFLOW_PARSER_CACHE_MAX_IMAGE_BYTES", 0); n > 0 {
		maxImage = int64(n)
	}
	maxTotal := defaultParserCacheMaxTotalImageBytes
	if n := ragcommon.GetEnvInt("RAGFLOW_PARSER_CACHE_MAX_TOTAL_IMAGE_BYTES", 0); n > 0 {
		maxTotal = int64(n)
	}
	maxImages := defaultParserCacheMaxImages
	if n := ragcommon.GetEnvInt("RAGFLOW_PARSER_CACHE_MAX_IMAGES", 0); n > 0 {
		maxImages = n
	}
	return maxImage, maxTotal, maxImages
}

type pendingParserCacheImage struct {
	data                 []byte
	digest, format, mime string
	size                 int64
}

// encodeParserCachePayload caches text/table/file metadata and moves image
// bytes into chunkcache keys owned by the same cache entry. The image keys are
// recorded in the task manifest by chunkcache.Set and expire with the same TTL,
// so no extra MinIO objects are created for parser-cache intermediates. Outputs
// whose images exceed the parser-cache image budget are not cached at all; the
// retry then reparses instead of storing an oversized cache value.
func encodeParserCachePayload(ctx context.Context, cacheStore chunkcache.Store, cacheKey string, fileType utility.FileType, out map[string]any, warnings []string) ([]byte, error) {
	fileTypeStr, _ := out["file_type"].(string)
	if fileTypeStr == "" {
		fileTypeStr = string(fileType)
	}
	payload := parserCachePayload{
		Version:  3,
		FileType: fileTypeStr,
		Warnings: append([]string(nil), warnings...),
	}
	if file, ok := out["file"].(map[string]any); ok && file != nil {
		payload.File = file
		payload.HasFile = true
	}
	maxImageBytes, maxTotalImageBytes, maxImages := parserCacheImageLimits()
	pending := make(map[string]pendingParserCacheImage)
	pendingOrder := make([]string, 0)
	var totalImageBytes int64
	items := parser.ItemsToMaps(parserOutputItems(out))
	encodedItems := make([]map[string]any, 0, len(items))
	for _, source := range items {
		if source == nil {
			continue
		}
		item := copyStringAnyMap(source)
		ref := entity.MediaRefFromAny(item["media_ref"])
		imagePayload, _ := item["image"].(string)
		if mediaRefPresent(item["media_ref"]) && ref == nil {
			return nil, fmt.Errorf("parser cache: malformed media_ref")
		}
		if ref != nil || imagePayload != "" {
			var (
				data                 []byte
				format, mime, digest string
			)
			if ref != nil {
				resolved, _, err := ResolveMediaRef(ctx, item)
				if err != nil {
					return nil, fmt.Errorf("parser cache: resolve media_ref: %w", err)
				}
				data = resolved
				format = ref.Format
				mime = ref.MIME
				digest = ref.SHA256
			} else {
				decoded, detectedMIME, err := decodeParserCacheImage(imagePayload)
				if err != nil {
					return nil, fmt.Errorf("parser cache: decode inline image: %w", err)
				}
				data = decoded
				mime = detectedMIME
				format = fileTypeStr
				digest = parserCacheImageDigest(data)
			}
			if len(data) == 0 {
				return nil, fmt.Errorf("parser cache: empty image bytes")
			}
			if actual := parserCacheImageDigest(data); actual != digest {
				digest = actual
			}
			if format == "" {
				format = fileTypeStr
			}
			if format == "" {
				format = "parser"
			}
			if mime == "" {
				mime = media.DetectImageMIME(data)
			}
			if mime == "" {
				mime = "application/octet-stream"
			}
			size := int64(len(data))
			if _, seen := pending[digest]; !seen {
				if len(pendingOrder) >= maxImages {
					return nil, fmt.Errorf("parser cache: image count exceeds limit %d", maxImages)
				}
				if size > maxImageBytes {
					return nil, fmt.Errorf("parser cache: image size %d exceeds limit %d", size, maxImageBytes)
				}
				if totalImageBytes+size > maxTotalImageBytes {
					return nil, fmt.Errorf("parser cache: total image bytes %d exceed limit %d", totalImageBytes+size, maxTotalImageBytes)
				}
				totalImageBytes += size
				pending[digest] = pendingParserCacheImage{data: data, digest: digest, format: format, mime: mime, size: size}
				pendingOrder = append(pendingOrder, digest)
			}
			delete(item, "image")
			delete(item, "media_ref")
			item[parserCacheImageMarker] = digest
		}
		encodedItems = append(encodedItems, item)
	}
	if len(pendingOrder) > 0 {
		if cacheStore == nil || cacheKey == "" {
			return nil, fmt.Errorf("parser cache: cache store is unavailable for images")
		}
		payload.Images = make(map[string]parserCacheImage, len(pendingOrder))
		for _, digest := range pendingOrder {
			image := pending[digest]
			key := parserCacheImageKey(cacheKey, digest)
			if key == "" {
				return nil, fmt.Errorf("parser cache: image cache key is empty")
			}
			chunkcache.Set(ctx, cacheStore, key, string(image.data))
			payload.Images[digest] = parserCacheImage{Key: key, Format: image.format, MIME: image.mime, Size: image.size}
		}
	}
	payload.JSON = encodedItems
	return json.Marshal(payload)
}

func parserCacheImageDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func copyStringAnyMap(input map[string]any) map[string]any {
	if input == nil {
		return nil
	}
	out := make(map[string]any, len(input))
	for key, value := range input {
		out[key] = value
	}
	return out
}

func decodeParserCacheImage(payload string) ([]byte, string, error) {
	payload = strings.TrimSpace(payload)
	if payload == "" {
		return nil, "", fmt.Errorf("empty image payload")
	}
	mime := ""
	encoded := payload
	if strings.HasPrefix(strings.ToLower(payload), "data:") {
		header, rest, ok := strings.Cut(payload, ",")
		if !ok {
			return nil, "", fmt.Errorf("malformed data URI image")
		}
		lowerHeader := strings.ToLower(header)
		idx := strings.Index(lowerHeader, ";base64")
		if idx < 0 {
			return nil, "", fmt.Errorf("unsupported image data URI encoding")
		}
		mime = strings.TrimSpace(header[len("data:"):idx])
		encoded = rest
	} else if idx := strings.Index(payload, ";base64,"); idx >= 0 {
		encoded = payload[idx+len(";base64,"):]
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		raw, rawErr := base64.RawStdEncoding.DecodeString(strings.TrimSpace(encoded))
		if rawErr != nil {
			return nil, "", fmt.Errorf("decode image payload: %w", err)
		}
		data = raw
	}
	if len(data) == 0 {
		return nil, "", fmt.Errorf("empty decoded image payload")
	}
	if mime == "" {
		mime = media.DetectImageMIME(data)
	}
	if mime == "" {
		mime = "application/octet-stream"
	}
	return data, mime, nil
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
	ctx context.Context,
	cacheStore chunkcache.Store,
	raw []byte,
	filename, lang, docID, bucket, path string,
) (map[string]any, []string, bool) {
	var payload parserCachePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, nil, false
	}
	if payload.Version != 3 || payload.FileType == "" || payload.JSON == nil {
		return nil, nil, false
	}
	items := make([]map[string]any, 0, len(payload.JSON))
	for _, source := range payload.JSON {
		if source == nil {
			continue
		}
		item := copyStringAnyMap(source)
		if digest, ok := item[parserCacheImageMarker].(string); ok {
			if digest == "" || cacheStore == nil {
				return nil, nil, false
			}
			image, exists := payload.Images[digest]
			if !exists || image.Key == "" {
				return nil, nil, false
			}
			value, hit := chunkcache.Get(ctx, cacheStore, image.Key)
			if !hit {
				return nil, nil, false
			}
			data := []byte(value)
			if parserCacheImageDigest(data) != digest {
				return nil, nil, false
			}
			if image.Size > 0 && int64(len(data)) != image.Size {
				return nil, nil, false
			}
			chunkcache.Record(ctx, cacheStore, image.Key)
			mime := image.MIME
			if mime == "" {
				mime = media.DetectImageMIME(data)
			}
			if mime == "" {
				mime = "application/octet-stream"
			}
			delete(item, parserCacheImageMarker)
			delete(item, "media_ref")
			item["image"] = encodeMediaDataURI(mime, data)
		}
		items = append(items, item)
	}
	out := map[string]any{
		"name":      filename,
		"file_type": payload.FileType,
		"json":      parserItemsFromCache(items),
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
