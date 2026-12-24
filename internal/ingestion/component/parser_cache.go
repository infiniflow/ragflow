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

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/chunkcache"
	"ragflow/internal/ingestion/component/globals"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/media"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"
)

const (
	// parserCachePayloadVersion is the single source of truth for both the
	// payload version check and the schema version embedded in cache keys.
	parserCachePayloadVersion = 5
	parserCacheImageMarker    = "_parser_cache_image"
	// parserCacheImageRefPrefix marks an image the parser originally emitted
	// through the run media cache. Preserving that representation on a cache hit
	// keeps media-backed chunk identities and downstream cache keys stable.
	parserCacheImageRefPrefix = "ref:"
	// parserCacheImageRawPrefix marks a bare base64 inline image (no data: URI).
	parserCacheImageRawPrefix = "raw:"
)

var parserCacheSchemaVersion = fmt.Sprintf("parser-output-v%d", parserCachePayloadVersion)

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
func encodeParserCachePayload(ctx context.Context, cacheStore chunkcache.Store, cacheKey string, fileType utility.FileType, out map[string]any, warnings []string) ([]byte, error) {
	fileTypeStr, _ := out["file_type"].(string)
	if fileTypeStr == "" {
		fileTypeStr = string(fileType)
	}
	payload := parserCachePayload{
		Version:  parserCachePayloadVersion,
		FileType: fileTypeStr,
		Warnings: append([]string(nil), warnings...),
	}
	if file, ok := out["file"].(map[string]any); ok && file != nil {
		payload.File = file
		payload.HasFile = true
	}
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
				size                 int64
				markerValue          string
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
				size = ref.Size
				markerValue = parserCacheImageRefPrefix
			} else {
				decoded, detectedMIME, err := decodeParserCacheImage(imagePayload)
				if err != nil {
					return nil, fmt.Errorf("parser cache: decode inline image: %w", err)
				}
				data = decoded
				mime = detectedMIME
				format = fileTypeStr
				digest = parserCacheImageDigest(data)
				if isInlineDataURIPayload(imagePayload) {
					markerValue = ""
				} else {
					markerValue = parserCacheImageRawPrefix
				}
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
			if size <= 0 {
				size = int64(len(data))
			}
			if payload.Images == nil {
				payload.Images = map[string]parserCacheImage{}
			}
			if _, stored := payload.Images[digest]; !stored {
				if cacheStore == nil || cacheKey == "" {
					return nil, fmt.Errorf("parser cache: cache store is unavailable for images")
				}
				key := parserCacheImageKey(cacheKey, digest)
				if key == "" {
					return nil, fmt.Errorf("parser cache: image cache key is empty")
				}
				if !chunkcache.Set(ctx, cacheStore, key, string(data)) {
					return nil, fmt.Errorf("parser cache: persist image %s", digest[:min(12, len(digest))])
				}
				payload.Images[digest] = parserCacheImage{Key: key, Format: format, MIME: mime, Size: size}
			}
			delete(item, "image")
			delete(item, "media_ref")
			item[parserCacheImageMarker] = markerValue + digest
		}
		encodedItems = append(encodedItems, item)
	}
	payload.JSON = encodedItems
	return json.Marshal(payload)
}

func isInlineDataURIPayload(payload string) bool {
	payload = strings.TrimSpace(payload)
	return strings.HasPrefix(strings.ToLower(payload), "data:") ||
		strings.Contains(strings.ToLower(payload), ";base64,")
}

func parserCacheImageMarkerKind(marker string) (kind, digest string) {
	switch {
	case strings.HasPrefix(marker, parserCacheImageRefPrefix):
		return "ref", strings.TrimPrefix(marker, parserCacheImageRefPrefix)
	case strings.HasPrefix(marker, parserCacheImageRawPrefix):
		return "raw", strings.TrimPrefix(marker, parserCacheImageRawPrefix)
	default:
		return "inline", marker
	}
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
	if payload.Version != parserCachePayloadVersion || payload.FileType == "" || payload.JSON == nil {
		return nil, nil, false
	}
	type decodedImage struct {
		data         []byte
		mime, format string
	}
	type mediaRefOutcome struct {
		ref *entity.MediaRef
		ok  bool
	}
	loaded := make(map[string]decodedImage, len(payload.Images))
	loadImage := func(digest string) (decodedImage, bool) {
		if cached, ok := loaded[digest]; ok {
			return cached, true
		}
		image, exists := payload.Images[digest]
		if !exists || image.Key == "" {
			return decodedImage{}, false
		}
		value, hit := chunkcache.Get(ctx, cacheStore, image.Key)
		if !hit {
			return decodedImage{}, false
		}
		data := []byte(value)
		if parserCacheImageDigest(data) != digest {
			return decodedImage{}, false
		}
		if image.Size > 0 && int64(len(data)) != image.Size {
			return decodedImage{}, false
		}
		chunkcache.Record(ctx, cacheStore, image.Key)
		mime := image.MIME
		if mime == "" {
			mime = media.DetectImageMIME(data)
		}
		if mime == "" {
			mime = "application/octet-stream"
		}
		format := image.Format
		if format == "" {
			format = "parser"
		}
		decoded := decodedImage{data: data, mime: mime, format: format}
		loaded[digest] = decoded
		return decoded, true
	}
	refOutcomes := make(map[string]mediaRefOutcome, len(payload.Images))
	inlineText := make(map[string]string, len(payload.Images))
	items := make([]map[string]any, 0, len(payload.JSON))
	for _, source := range payload.JSON {
		if source == nil {
			continue
		}
		item := copyStringAnyMap(source)
		if marker, ok := item[parserCacheImageMarker].(string); ok {
			kind, digest := parserCacheImageMarkerKind(marker)
			if digest == "" || cacheStore == nil {
				return nil, nil, false
			}
			decoded, ok := loadImage(digest)
			if !ok {
				return nil, nil, false
			}
			delete(item, parserCacheImageMarker)
			delete(item, "image")
			delete(item, "media_ref")
			if kind == "ref" {
				outcome, computed := refOutcomes[digest]
				if !computed {
					cache := media.CacheFromContext(ctx)
					if cache == nil {
						return nil, nil, false
					}
					ref, err := cache.Put(ctx, decoded.format, decoded.mime, decoded.data)
					if err != nil {
						return nil, nil, false
					}
					outcome = mediaRefOutcome{ref: &ref, ok: true}
					refOutcomes[digest] = outcome
				}
				if !outcome.ok || outcome.ref == nil {
					return nil, nil, false
				}
				refCopy := *outcome.ref
				item["media_ref"] = &refCopy
				items = append(items, item)
				continue
			}
			textKey := kind + "\x00" + digest
			text, cached := inlineText[textKey]
			if !cached {
				if kind == "raw" {
					text = base64.StdEncoding.EncodeToString(decoded.data)
				} else {
					text = encodeMediaDataURI(decoded.mime, decoded.data)
				}
				inlineText[textKey] = text
			}
			item["image"] = text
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
