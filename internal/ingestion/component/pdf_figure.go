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
	"fmt"
	"maps"
	"strings"

	"ragflow/internal/deepdoc/parser/pdf/util"
	"ragflow/internal/entity"
	"ragflow/internal/parser/media"
	"ragflow/internal/parser/parser"
)

// Cache source images and captioned figures first. A bare region may acquire
// a description or surrounding text later, but should not displace either.
func cachePDFFigures(ctx context.Context, source []byte, result *parser.ParseResult) error {
	sink := media.NewSink(ctx, "pdf", media.NewBudget())
	var crops pdfFigureCropper
	defer crops.close()
	var ready, pending []int
	for i, item := range result.JSON {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, ok := item.(parser.TextItem); ok {
			continue
		}
		m := item.ToMap()
		if m[parser.DocTypeKey] != parser.DocTypeImage {
			continue
		}
		text, _ := m["text"].(string)
		payload, _ := m["image"].(string)
		if payload == "" && !mediaRefPresent(m["media_ref"]) && strings.TrimSpace(text) == "" {
			pending = append(pending, i)
		} else {
			ready = append(ready, i)
		}
	}
	for _, i := range append(ready, pending...) {
		if err := ctx.Err(); err != nil {
			return err
		}
		m := maps.Clone(result.JSON[i].ToMap())
		var ref *entity.MediaRef
		var err error
		payload, _ := m["image"].(string)
		switch {
		case mediaRefPresent(m["media_ref"]):
			ref = entity.MediaRefFromAny(m["media_ref"])
			if ref == nil || ref.Kind != entity.MediaKindKV {
				return fmt.Errorf("PDF figure %d: invalid media reference", i)
			}
			if payload == "" {
				continue
			}
		case payload != "":
			ref, err = cachePDFInline(sink, payload, result, i)
		default:
			positions, ok := pdfSourcePositions(m)
			if !ok {
				continue
			}
			key := fmt.Sprint(positions)
			ref, err = sink.Resolve(key, media.UnknownSize, func() (string, []byte, bool) {
				data, cropErr := crops.crop(ctx, source, util.LimitCropPositions(positions, util.MaxPreviewPages))
				if cropErr != nil {
					result.Warnings = append(result.Warnings, fmt.Sprintf("PDF figure %d: %v", i, cropErr))
				}
				return "image/png", data, cropErr == nil
			})
			if ref != nil {
				m["media_preview"] = true
			}
		}
		if err != nil {
			return fmt.Errorf("PDF figure %d: %w", i, err)
		}
		delete(m, "image")
		if ref != nil {
			delete(m, "media_omitted")
			m["media_ref"] = ref
		} else {
			m["media_omitted"] = true
		}
		result.JSON[i] = parser.DocItemFromMap(m)
	}
	result.Warnings = append(result.Warnings, sink.Warnings()...)
	return ctx.Err()
}

func cachePDFInline(sink *media.Sink, payload string, result *parser.ParseResult, i int) (*entity.MediaRef, error) {
	encoded, mime, size, ok := media.InlineImagePayload(payload)
	if !ok {
		result.Warnings = append(result.Warnings, fmt.Sprintf("PDF figure %d: invalid inline image", i))
		return nil, nil
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(encoded)))
	return sink.Resolve(digest, media.Size(size), func() (string, []byte, bool) {
		data, decodeErr := base64.StdEncoding.DecodeString(encoded)
		if decodeErr != nil {
			return "", nil, false
		}
		if mime == "" {
			mime = media.DetectImageMIME(data)
			if mime == "" {
				// WMF/EMF bytes are cached under their metafile type so the
				// sink can hand them to the registered transcoder.
				mime = media.MetafileMIME(data)
			}
			if mime == "" {
				result.Warnings = append(result.Warnings, fmt.Sprintf("PDF figure %d: unsupported inline image", i))
				return "", nil, false
			}
		}
		return mime, data, true
	})
}
