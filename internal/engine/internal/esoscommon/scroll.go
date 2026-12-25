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

package esoscommon

import (
	"context"
	"errors"

	"ragflow/internal/engine/types"
)

// ScrollPage is one response of a scroll walk, already shimmed to the row shape
// the rest of the engine returns. An empty page ends the walk.
type ScrollPage struct {
	Rows     []map[string]interface{}
	ScrollID string
}

// ScrollPaginate drives a scroll walk to its end, one page at a time, and
// guarantees cursor cleanup on normal completion, visitor errors, ErrStopWalk,
// and context cancellation.
func ScrollPaginate(
	ctx context.Context,
	fetch func(context.Context, string) (ScrollPage, error),
	closeScroll func(context.Context, string),
	visit func([]map[string]interface{}) error,
) error {
	var scrollID string
	for {
		page, err := fetch(ctx, scrollID)
		if err != nil {
			CloseScrollOnExit(ctx, closeScroll, scrollID)
			return err
		}
		if page.ScrollID != "" {
			scrollID = page.ScrollID
		}
		if len(page.Rows) == 0 {
			break
		}
		if err := visit(page.Rows); err != nil {
			CloseScrollOnExit(ctx, closeScroll, scrollID)
			if errors.Is(err, types.ErrStopWalk) {
				return nil
			}
			return err
		}
	}
	CloseScrollOnExit(ctx, closeScroll, scrollID)
	return nil
}

// CloseScrollOnExit clears the cursor even when the walk was abandoned, so a
// cancelled or failed request does not leave the search engine holding it
// until the keep-alive expires.
func CloseScrollOnExit(ctx context.Context, closeScroll func(context.Context, string), scrollID string) {
	if scrollID == "" || closeScroll == nil {
		return
	}
	closeScroll(context.WithoutCancel(ctx), scrollID)
}

// MergeHitFields copies values returned only under a hit's `fields` map into
// the chunk row without overwriting values already present in `_source`.
func MergeHitFields(chunk, fields map[string]interface{}) {
	for k, v := range fields {
		if _, exists := chunk[k]; exists {
			continue
		}
		if arr, ok := v.([]interface{}); ok && len(arr) == 1 {
			chunk[k] = arr[0]
			continue
		}
		chunk[k] = v
	}
}
