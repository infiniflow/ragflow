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
	"time"

	"go.uber.org/zap"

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
	parserCacheSchemaVersion      = "parser-output-v4"
	parserCacheImageMarker        = "_parser_cache_image"
	parserCacheImagePrefix        = "parser-cache-images/"
	parserCacheMediaJobKeyPrefix  = "kc:parser-media-job:"
	parserCacheMediaJobsSetKey    = "kc:parser-media-jobs"
	parserCacheMediaTaskSetPrefix = "kc:parser-media-task:"
	parserCacheMediaJobTTL        = 30 * 24 * time.Hour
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
	Version      int                         `json:"version"`
	FileType     string                      `json:"file_type"`
	JSON         []map[string]any            `json:"json"`
	File         map[string]any              `json:"file,omitempty"`
	HasFile      bool                        `json:"has_file,omitempty"`
	Warnings     []string                    `json:"warnings,omitempty"`
	Images       map[string]parserCacheImage `json:"images,omitempty"`
	CleanupJobID string                      `json:"cleanup_job_id,omitempty"`
}

type parserCacheMediaJob struct {
	JobID      string   `json:"job_id"`
	CacheKey   string   `json:"cache_key"`
	DatasetID  string   `json:"dataset_id"`
	ObjectKeys []string `json:"object_keys"`
	ExpiresAt  int64    `json:"expires_at"`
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

type pendingParserCacheImage struct {
	data                 []byte
	digest, format, mime string
	size                 int64
}

func parserCacheMediaJobRecordKey(jobID string) string {
	return parserCacheMediaJobKeyPrefix + jobID
}

func parserCacheMediaTaskSetKey(taskID string) string {
	return parserCacheMediaTaskSetPrefix + taskID
}

func recordParserCacheMediaJobForTask(ctx context.Context, store chunkcache.Store, jobID string) {
	if store == nil || jobID == "" {
		return
	}
	taskID := globals.TaskID(ctx)
	if taskID == "" {
		return
	}
	key := parserCacheMediaTaskSetKey(taskID)
	if store.SAdd(ctx, key, jobID) {
		store.Expire(ctx, key, chunkcache.TTL)
	}
}

// encodeParserCachePayload caches text/table/file metadata and stores parser
// images in object storage under a per-write generation. A cleanup job records
// those object keys: task success removes them immediately, and abandoned jobs
// are removed by RetryParserCacheMediaCleanup after the parser-cache TTL.
func encodeParserCachePayload(ctx context.Context, cacheStore chunkcache.Store, cacheKey, kbID string, fileType utility.FileType, out map[string]any, warnings []string) ([]byte, error) {
	fileTypeStr, _ := out["file_type"].(string)
	if fileTypeStr == "" {
		fileTypeStr = string(fileType)
	}
	payload := parserCachePayload{
		Version:  4,
		FileType: fileTypeStr,
		Warnings: append([]string(nil), warnings...),
	}
	if file, ok := out["file"].(map[string]any); ok && file != nil {
		payload.File = file
		payload.HasFile = true
	}
	pending := make(map[string]pendingParserCacheImage)
	pendingOrder := make([]string, 0)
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
			if _, seen := pending[digest]; !seen {
				pending[digest] = pendingParserCacheImage{
					data: data, digest: digest, format: format, mime: mime, size: int64(len(data)),
				}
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
		if kbID == "" {
			return nil, fmt.Errorf("parser cache: kb_id is required to persist images")
		}
		objectStore := resolveStorage()
		if objectStore == nil {
			return nil, fmt.Errorf("parser cache: storage backend is unavailable")
		}
		generation := ragcommon.GenerateUUID()
		objectKeys := make([]string, 0, len(pendingOrder))
		payload.Images = make(map[string]parserCacheImage, len(pendingOrder))
		for _, digest := range pendingOrder {
			image := pending[digest]
			key := parserCacheImagePrefix + cacheKey + "/" + generation + "/" + digest
			objectKeys = append(objectKeys, key)
			payload.Images[digest] = parserCacheImage{Key: key, Format: image.format, MIME: image.mime, Size: image.size}
		}
		jobID := generation
		job := parserCacheMediaJob{
			JobID:      jobID,
			CacheKey:   cacheKey,
			DatasetID:  kbID,
			ObjectKeys: objectKeys,
			ExpiresAt:  time.Now().Add(chunkcache.TTL).Unix(),
		}
		jobRaw, err := json.Marshal(job)
		if err != nil {
			return nil, fmt.Errorf("parser cache: encode media cleanup job: %w", err)
		}
		recordKey := parserCacheMediaJobRecordKey(jobID)
		if !cacheStore.Set(ctx, recordKey, string(jobRaw), parserCacheMediaJobTTL) {
			cacheStore.Delete(ctx, recordKey)
			return nil, fmt.Errorf("parser cache: save media cleanup job")
		}
		if !cacheStore.SAdd(ctx, parserCacheMediaJobsSetKey, jobID) {
			cacheStore.Delete(ctx, recordKey)
			return nil, fmt.Errorf("parser cache: register media cleanup job")
		}
		cacheStore.Expire(ctx, parserCacheMediaJobsSetKey, parserCacheMediaJobTTL)
		recordParserCacheMediaJobForTask(ctx, cacheStore, jobID)
		uploaded := make([]string, 0, len(objectKeys))
		removeUploaded := func() {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			for _, key := range uploaded {
				_ = objectStore.Remove(cleanupCtx, kbID, key)
			}
		}
		for i, digest := range pendingOrder {
			image := pending[digest]
			key := objectKeys[i]
			if err := objectStore.Put(ctx, kbID, key, image.data); err != nil {
				removeUploaded()
				cacheStore.Delete(ctx, recordKey)
				cacheStore.SRem(ctx, parserCacheMediaJobsSetKey, jobID)
				return nil, fmt.Errorf("parser cache: persist image %s: %w", digest[:min(12, len(digest))], err)
			}
			uploaded = append(uploaded, key)
		}
		payload.CleanupJobID = jobID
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
	filename, lang, docID, bucket, path, kbID string,
) (map[string]any, []string, bool) {
	var payload parserCachePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, nil, false
	}
	if payload.Version != 4 || payload.FileType == "" || payload.JSON == nil {
		return nil, nil, false
	}
	items := make([]map[string]any, 0, len(payload.JSON))
	for _, source := range payload.JSON {
		if source == nil {
			continue
		}
		item := copyStringAnyMap(source)
		if digest, ok := item[parserCacheImageMarker].(string); ok {
			if digest == "" || kbID == "" {
				return nil, nil, false
			}
			image, exists := payload.Images[digest]
			if !exists || image.Key == "" {
				return nil, nil, false
			}
			objectStore := resolveStorage()
			if objectStore == nil {
				return nil, nil, false
			}
			data, err := objectStore.Get(ctx, kbID, image.Key)
			if err != nil {
				return nil, nil, false
			}
			if parserCacheImageDigest(data) != digest {
				return nil, nil, false
			}
			if image.Size > 0 && int64(len(data)) != image.Size {
				return nil, nil, false
			}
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
	if payload.CleanupJobID != "" {
		recordParserCacheMediaJobForTask(ctx, cacheStore, payload.CleanupJobID)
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

func finalizeParserCacheMediaJob(ctx context.Context, store chunkcache.Store, jobID string) error {
	recordKey := parserCacheMediaJobRecordKey(jobID)
	raw, err := store.Get(ctx, recordKey)
	if err != nil || strings.TrimSpace(raw) == "" {
		store.SRem(ctx, parserCacheMediaJobsSetKey, jobID)
		return nil
	}
	var job parserCacheMediaJob
	if err := json.Unmarshal([]byte(raw), &job); err != nil {
		store.Delete(ctx, recordKey)
		store.SRem(ctx, parserCacheMediaJobsSetKey, jobID)
		return nil
	}
	if job.DatasetID == "" || len(job.ObjectKeys) == 0 {
		store.Delete(ctx, recordKey)
		store.SRem(ctx, parserCacheMediaJobsSetKey, jobID)
		return nil
	}
	objectStore := resolveStorage()
	if objectStore == nil {
		return fmt.Errorf("parser cache media cleanup: storage backend is unavailable")
	}
	var firstErr error
	for _, key := range job.ObjectKeys {
		if key == "" {
			continue
		}
		if err := objectStore.Remove(ctx, job.DatasetID, key); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		return firstErr
	}
	store.Delete(ctx, recordKey)
	store.SRem(ctx, parserCacheMediaJobsSetKey, jobID)
	return nil
}

func markParserCacheMediaJobRetry(ctx context.Context, store chunkcache.Store, jobID string) {
	recordKey := parserCacheMediaJobRecordKey(jobID)
	raw, err := store.Get(ctx, recordKey)
	if err != nil || strings.TrimSpace(raw) == "" {
		return
	}
	var job parserCacheMediaJob
	if err := json.Unmarshal([]byte(raw), &job); err != nil {
		return
	}
	job.ExpiresAt = time.Now().Unix()
	updated, err := json.Marshal(job)
	if err != nil {
		return
	}
	if !store.Set(ctx, recordKey, string(updated), parserCacheMediaJobTTL) {
		return
	}
	if store.SAdd(ctx, parserCacheMediaJobsSetKey, jobID) {
		store.Expire(ctx, parserCacheMediaJobsSetKey, parserCacheMediaJobTTL)
	}
}

// PurgeParserCacheMedia removes the parser-cache image objects associated with
// one successful ingestion task. Failed removals stay in the global cleanup
// set with an immediate retry deadline so the reconciler finishes them.
func PurgeParserCacheMedia(ctx context.Context, store chunkcache.Store, taskID string) error {
	if store == nil || taskID == "" {
		return nil
	}
	taskSetKey := parserCacheMediaTaskSetKey(taskID)
	jobIDs, err := store.SMembers(ctx, taskSetKey)
	if err != nil {
		return fmt.Errorf("parser cache media cleanup: read task jobs: %w", err)
	}
	if len(jobIDs) == 0 {
		store.Delete(ctx, taskSetKey)
		return nil
	}
	var firstErr error
	for _, jobID := range jobIDs {
		if jobID == "" {
			continue
		}
		if err := finalizeParserCacheMediaJob(ctx, store, jobID); err != nil {
			markParserCacheMediaJobRetry(ctx, store, jobID)
			if firstErr == nil {
				firstErr = fmt.Errorf("parser cache media cleanup %s: %w", jobID, err)
			}
			continue
		}
		store.SRem(ctx, taskSetKey, jobID)
	}
	store.Delete(ctx, taskSetKey)
	return firstErr
}

// RetryParserCacheMediaCleanup removes parser-cache image objects whose parser
// cache TTL has elapsed, covering failed tasks that are never retried.
func RetryParserCacheMediaCleanup(ctx context.Context, store chunkcache.Store) {
	if store == nil {
		return
	}
	jobIDs, err := store.SMembers(ctx, parserCacheMediaJobsSetKey)
	if err != nil {
		ragcommon.Warn("parser cache media cleanup: read pending jobs failed", zap.Error(err))
		return
	}
	now := time.Now().Unix()
	for _, jobID := range jobIDs {
		if jobID == "" {
			continue
		}
		recordKey := parserCacheMediaJobRecordKey(jobID)
		raw, err := store.Get(ctx, recordKey)
		if err != nil || strings.TrimSpace(raw) == "" {
			store.SRem(ctx, parserCacheMediaJobsSetKey, jobID)
			continue
		}
		var job parserCacheMediaJob
		if err := json.Unmarshal([]byte(raw), &job); err != nil {
			store.Delete(ctx, recordKey)
			store.SRem(ctx, parserCacheMediaJobsSetKey, jobID)
			continue
		}
		if job.ExpiresAt > now {
			continue
		}
		if err := finalizeParserCacheMediaJob(ctx, store, jobID); err != nil {
			ragcommon.Warn("parser cache media cleanup: retry failed",
				zap.String("job_id", jobID), zap.Error(err))
		}
	}
}
