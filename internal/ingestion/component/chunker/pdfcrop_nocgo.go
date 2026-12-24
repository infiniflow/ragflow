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

//go:build !cgo

// Package chunker — no-CGO fallback for on-demand PDF section cropping.
//
// Without the native PDF backend, chunks pass through unchanged.
package chunker

import (
	"context"

	"ragflow/internal/ingestion/component/schema"

	"gorm.io/gorm"
)

func cropPDFPreviews(_ context.Context, _ *gorm.DB, _ schema.ChunkerFromUpstream, chunks []schema.ChunkDoc, _ string) []schema.ChunkDoc {
	return chunks
}

// Keep the inline image fallback when PDF rendering is unavailable.
func hasCropRegion(_ schema.ChunkDoc) bool { return false }
