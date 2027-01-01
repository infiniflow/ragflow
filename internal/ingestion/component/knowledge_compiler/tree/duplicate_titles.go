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

package tree

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"

	"go.uber.org/zap"

	rfcommon "ragflow/internal/common"
	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// rewriteDuplicateTreeNames rewrites duplicate summary titles whose
// descriptions differ: the graph projection uses titles as entity names and
// relation endpoints, so two nodes sharing a title render as one ambiguous
// node.
//
// Two passes:
//  1. LLM pass — group summary/root products by title; for a group with ≥2
//     members and ≥2 distinct descriptions, ask the LLM for a concise distinct
//     title per node (best-effort: a failed group keeps its titles). Multiple
//     qualifying groups fan out concurrently via runBatches.
//  2. Deterministic pass — walk every product in slice order and suffix any
//     repeated title with " (n)", enforcing the distinctness contract even
//     when the LLM output collides or the call failed.
//
// A rewrite updates both Meta["title"] and the first line of Content (the
// title IS the first line by construction, see titleOf), keeping the two in
// sync for downstream indexing.
func rewriteDuplicateTreeNames(ctx context.Context, deps common.Deps, llmID string, products []common.Product) {
	if deps.Chat == nil || len(products) == 0 {
		return
	}

	// ---- LLM pass ----
	groups := map[string][]int{}
	for i := range products {
		if !isTreeSummaryProduct(products[i]) {
			continue
		}
		title := productTitle(products[i])
		if title == "" {
			continue
		}
		groups[title] = append(groups[title], i)
	}
	titles := make([]string, 0, len(groups))
	for t := range groups {
		titles = append(titles, t)
	}
	sort.Strings(titles)
	type titleGroup struct {
		title        string
		idxs         []int
		descriptions []string
	}
	var work []titleGroup
	for _, title := range titles {
		idxs := groups[title]
		if len(idxs) < 2 {
			continue
		}
		descSet := map[string]struct{}{}
		descriptions := make([]string, len(idxs))
		for pos, i := range idxs {
			desc := products[i].Content
			descSet[desc] = struct{}{}
			descriptions[pos] = desc
		}
		if len(descSet) < 2 {
			continue
		}
		work = append(work, titleGroup{title: title, idxs: idxs, descriptions: descriptions})
	}

	if len(work) > 0 && ctx.Err() == nil {
		var groupRewrites [][]string
		if len(work) == 1 {
			rewrites, err := fetchTitleGroupRewrites(ctx, deps, llmID, work[0].title, work[0].descriptions)
			if err != nil {
				rfcommon.Warn("tree: duplicate title rewrite failed, keeping titles", zap.String("title", work[0].title), zap.Error(err))
			} else {
				groupRewrites = [][]string{rewrites}
			}
		} else {
			// WorkerPoolFuture.Wait returns immediately on cancellation without
			// waiting for in-flight workers. Keep workers isolated to copied
			// descriptions and gate result publication behind mu/abandoned.
			var (
				mu        sync.Mutex
				abandoned bool
			)
			pending := make([][]string, len(work))
			jobs := make([]func() error, len(work))
			for g := range work {
				g := g
				title := work[g].title
				descriptions := work[g].descriptions
				jobs[g] = func() error {
					if ctx.Err() != nil {
						return nil
					}
					rewrites, err := fetchTitleGroupRewrites(ctx, deps, llmID, title, descriptions)
					if err != nil {
						rfcommon.Warn("tree: duplicate title rewrite failed, keeping titles", zap.String("title", title), zap.Error(err))
						return nil
					}
					mu.Lock()
					if !abandoned {
						pending[g] = rewrites
					}
					mu.Unlock()
					return nil
				}
			}
			_ = runBatches(ctx, jobs)
			mu.Lock()
			abandoned = true
			groupRewrites = pending
			mu.Unlock()
		}

		// Apply rewrites on the caller goroutine in deterministic group order.
		for g, group := range work {
			if g >= len(groupRewrites) {
				break
			}
			for pos, newTitle := range groupRewrites[g] {
				if newTitle == "" {
					continue
				}
				setProductTitle(&products[group.idxs[pos]], newTitle)
			}
		}
	}

	// ---- Deterministic uniqueness pass (always) ----
	used := map[string]int{}
	for i := range products {
		if !isTreeSummaryProduct(products[i]) {
			continue
		}
		title := productTitle(products[i])
		if title == "" {
			continue
		}
		used[title]++
		if occurrence := used[title]; occurrence > 1 {
			setProductTitle(&products[i], fmt.Sprintf("%s (%d)", title, occurrence))
		}
	}
}

// isTreeSummaryProduct reports whether p is a tree node whose title matters
// (cluster summaries and the synthetic root).
func isTreeSummaryProduct(p common.Product) bool {
	switch p.Meta["kind"] {
	case "summary", "root":
		return true
	}
	return false
}

func productTitle(p common.Product) string {
	t, _ := p.Meta["title"].(string)
	return strings.TrimSpace(t)
}

// setProductTitle rewrites the title in Meta and replaces the first line of
// Content so titleOf(content) stays consistent with the meta title.
func setProductTitle(p *common.Product, title string) {
	p.Meta["title"] = title
	if idx := strings.IndexByte(p.Content, '\n'); idx >= 0 {
		p.Content = title + p.Content[idx:]
	} else {
		p.Content = title
	}
}

// renameOut is one LLM rename instruction.
type renameOut struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// fetchTitleGroupRewrites asks the LLM for one distinct title per member of a
// duplicate-title group and returns a slice aligned with descriptions (empty
// entries keep the existing title).
func fetchTitleGroupRewrites(ctx context.Context, deps common.Deps, llmID, title string, descriptions []string) ([]string, error) {
	type renameItem struct {
		ID          string `json:"id"`
		Description string `json:"description"`
	}

	items := make([]renameItem, 0, len(descriptions))
	for pos, desc := range descriptions {
		items = append(items, renameItem{ID: strconv.Itoa(pos), Description: desc})
	}
	itemsJSON, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	prompt := "The following tree nodes currently have the same title but describe different content. " +
		"Give each node a concise, distinct human-readable title. Preserve the original language, " +
		"do not add numbering unless necessary, and return only a JSON array of objects with the " +
		"same ids and a name field.\n\n" +
		"Current title: " + title + "\n" +
		"Nodes: " + string(itemsJSON)

	temp := 0.0
	// The reply is a top-level array, so JSON object mode would ask the model
	// for a shape this parser rejects.
	req := common.ChatRequest{
		LLMID:        llmID,
		SystemPrompt: "You rename duplicate tree node titles for display.",
		UserPrompt:   prompt,
		Temperature:  &temp,
	}
	resp, err := deps.Chat.Chat(ctx, req)
	if err != nil {
		return nil, err
	}
	if resp == nil || strings.TrimSpace(resp.Content) == "" {
		return nil, fmt.Errorf("empty rename response")
	}

	var rewrites []renameOut
	if err := unmarshalRenames(resp.Content, &rewrites); err != nil {
		return nil, err
	}
	resolved := make([]string, len(descriptions))
	for _, r := range rewrites {
		newTitle := strings.TrimSpace(r.Name)
		if newTitle == "" {
			continue
		}
		pos, convErr := strconv.Atoi(strings.TrimSpace(r.ID))
		if convErr != nil || pos < 0 || pos >= len(descriptions) {
			// A hallucinated id must not touch an unrelated product.
			continue
		}
		resolved[pos] = newTitle
	}
	return resolved, nil
}

// unmarshalRenames parses the LLM rename array, tolerating code fences.
func unmarshalRenames(raw string, out *[]renameOut) error {
	s, err := common.RepairJSONText(raw)
	if err != nil {
		return fmt.Errorf("invalid rename response: %w", err)
	}
	if err := json.Unmarshal([]byte(s), out); err != nil {
		return fmt.Errorf("rename response is not a JSON array: %w", err)
	}
	return nil
}
