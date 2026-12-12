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

// SCOPE (honest) for hierarchy.go:
//
//   - Implements the HierarchyTitleChunker variant: builds a heading
//     tree from per-line levels, then walks the tree in DFS to emit
//     chunks that respect hierarchical scope (a sub-tree's body
//     chunks include the heading texts of all ancestor nodes).
//
//     tree-build pass is sequential; the subtree-to-chunk conversion
//     runs across 2 goroutines, then results are merged in DFS
//     traversal order (deterministic, plan §8 R8).
//
//   - buildTree performs a stack-tracked descent into a tree where each node has a
//     level, title indexes (only headings), body indexes (only the
//     body lines that fall under that heading), and child nodes.
//
// - DFS path emission honours
// `include_heading_content` and the leaf-only rule: when
//
//	  include_heading_content is false, only leaf nodes emit.
//
//	- No PDF-position / deepdoc awareness; structured chunk inputs
//	  use the same dfs over text records.
package chunker

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/ingestion/component/globals"
)

// chunkNode is the tree node:
type chunkNode struct {
	level        int
	titleIndexes []int
	bodyIndexes  []int
	children     []*chunkNode
}

func (n *chunkNode) addBodyIndex(idx int) {
	n.bodyIndexes = append(n.bodyIndexes, idx)
}

func (n *chunkNode) addChild(c *chunkNode) {
	n.children = append(n.children, c)
}

// buildTree descends into nested headings via a stack. Lines whose level exceeds
// `depth` are body lines on the topmost stack frame.
func buildTree(indexedLines []indexedLine, depth int) *chunkNode {
	root := &chunkNode{level: 0}
	stack := []*chunkNode{root}
	for _, il := range indexedLines {
		lvl, idx := il.level, il.index
		if lvl > depth {
			stack[len(stack)-1].addBodyIndex(idx)
			continue
		}
		// Pop until parent level is strictly less than lvl.
		for len(stack) > 1 && lvl <= stack[len(stack)-1].level {
			stack = stack[:len(stack)-1]
		}
		node := &chunkNode{level: lvl, titleIndexes: []int{idx}}
		stack[len(stack)-1].addChild(node)
		stack = append(stack, node)
	}
	return root
}

type indexedLine struct {
	level int
	index int
}

// getPaths returns one index-list per chunk, in DFS order. `path_titles` is
// updated as the recursion descends and used as the leading slice
// for each chunk path.
func (n *chunkNode) getPaths(paths *[][]int, titles []int, depth int, includeHeading bool) []int {
	if n.level == 0 && len(n.bodyIndexes) > 0 {
		combined := append(append([]int(nil), titles...), n.bodyIndexes...)
		*paths = append(*paths, combined)
	}

	var pathTitles []int
	if includeHeading {
		if n.level >= 1 && n.level <= depth {
			pathTitles = append(append([]int(nil), titles...), n.titleIndexes...)
		} else {
			pathTitles = titles
		}
		if len(n.bodyIndexes) > 0 && n.level >= 1 && n.level <= depth {
			combined := append(append([]int(nil), pathTitles...), n.bodyIndexes...)
			*paths = append(*paths, combined)
		} else if len(n.children) == 0 && n.level >= 1 && n.level <= depth {
			combined := append([]int(nil), pathTitles...)
			*paths = append(*paths, combined)
		}
	} else {
		if n.level >= 1 && n.level <= depth {
			pathTitles = append(append(append([]int(nil), titles...), n.titleIndexes...), n.bodyIndexes...)
		} else {
			pathTitles = titles
		}
		if len(n.children) == 0 && n.level >= 1 && n.level <= depth {
			combined := append([]int(nil), pathTitles...)
			*paths = append(*paths, combined)
		}
	}

	for _, child := range n.children {
		child.getPaths(paths, pathTitles, depth, includeHeading)
	}
	return pathTitles
}

// openHeadings returns the headings of a text run that are still open at
// its end: the last heading of each level, dropping any that a later
// heading of the same or a higher level closed. The returned records keep
// their text but drop their source positions: they are carried into later
// chunks as context only, and those chunks take their coordinates from
// their own content.
func openHeadings(run []lineRecord, levels []int) ([]lineRecord, []int) {
	var openRecs []lineRecord
	var openLevels []int
	for i, lvl := range levels {
		if lvl <= 0 || lvl >= bodyLevel {
			continue
		}
		n := len(openLevels)
		for n > 0 && openLevels[n-1] >= lvl {
			n--
		}
		rec := run[i]
		rec.pdfPositions = nil
		rec.positions = nil
		openRecs = append(openRecs[:n], rec)
		openLevels = append(openLevels[:n], lvl)
	}
	return openRecs, openLevels
}

// invokeHierarchy runs the HierarchyTitleChunker strategy.
func invokeHierarchy(parentCtx context.Context, db *gorm.DB, inputs map[string]any, p *titleChunkerParam) (map[string]any, error) {
	upstream, err := decodeChunkerFromUpstream(inputs)
	if err != nil {
		return inputErrorOutput(err), nil
	}
	records := extractLineRecords(upstream)
	common.Debug("chunker stage",
		zap.String("component", "Chunker"),
		zap.String("variant", "hierarchy"),
		zap.Int("records", len(records)),
	)
	if len(records) == 0 {
		return emptyOutputs(), nil
	}
	attachTitleMediaContext(records, p.TableContextSize, p.ImageContextSize)
	ctx := newLevelContext(records, outlineFromUpstream(upstream), p)
	levels := ctx.Levels()
	// Count heading level distribution for debugging.
	headingCounts := make(map[int]int)
	for _, lvl := range levels {
		if lvl < bodyLevel {
			headingCounts[lvl]++
		}
	}
	bodyCount := len(levels)
	for _, c := range headingCounts {
		bodyCount -= c
	}
	common.Debug("chunker stage",
		zap.String("component", "Chunker"),
		zap.String("variant", "hierarchy"),
		zap.Int("records", len(records)),
		zap.Int("body_level", bodyCount),
		zap.Any("heading_levels", headingCounts),
	)

	// Mirror HierarchyTitleChunker.build_chunks: accumulate
	// contiguous text records into a run; on each non-text record flush
	// the run (build the heading tree + emit its paths) and emit the
	// non-text record as its own single-record group. A final flush
	// handles the trailing run.
	//
	// The target level is resolved per run via
	// resolve_target_level(text_levels, hierarchy) — the exact call
	// makes inside flush_text_records (Gap H: the hierarchy
	// pointer is dereferenced defensively so a nil never panics).
	//
	// A media record does not close the section around it: the headings
	// still open when a run is flushed are carried as context into the
	// following runs. A run still builds its tree from its own records
	// only, so its target level and section boundaries do not depend on
	// the carried headings. Each emitted group is prefixed with the carried
	// headings that still govern it: those of a lower level than every
	// heading of the run up to the group's first record. A heading inside
	// a group that closes one of them splits the group there.
	//
	// recordGroups and groupPrefixes stay aligned: groupPrefixes[i] is the
	// leading segment (up to and including the last title, each line + "\n")
	// that chunk i starts with, empty for groups without headings.
	// enforceTitleTokenCap re-prepends it to every cap-split piece, so a
	// split does not strip the parent headings from the continuation pieces.
	var recordGroups [][]lineRecord
	var groupPrefixes []string
	var textRun []lineRecord
	var textLevels []int
	var carried []lineRecord
	var carriedLevels []int

	// appendGroup appends the group made of prefix followed by the run
	// records at idxs. lead is how many of those run records belong to
	// the group's leading segment, after the prefix.
	appendGroup := func(prefix []lineRecord, idxs []int, lead int) {
		grp := make([]lineRecord, 0, len(prefix)+len(idxs))
		grp = append(grp, prefix...)
		for _, idx := range idxs {
			grp = append(grp, textRun[idx])
		}
		var chain strings.Builder
		for _, rec := range grp[:len(prefix)+min(lead, len(idxs))] {
			chain.WriteString(removeTag(rec.text))
			chain.WriteByte('\n')
		}
		recordGroups = append(recordGroups, grp)
		groupPrefixes = append(groupPrefixes, chain.String())
	}

	// emit appends the groups for one path, prefixed with the carried
	// headings that are open below minLevel. titles is how many of the
	// path records belong to the leading segment. A heading inside the
	// path that closes part of that context starts a new group, which
	// carries only the context still open above it and leads with that
	// heading.
	emit := func(path []int, titles int, minLevel int) {
		n := 0
		for n < len(carriedLevels) && carriedLevels[n] < minLevel {
			n++
		}
		start := 0
		for k, idx := range path {
			lvl := textLevels[idx]
			if lvl <= 0 || lvl >= bodyLevel || n == 0 || carriedLevels[n-1] < lvl {
				continue
			}
			if k > start {
				appendGroup(carried[:n], path[start:k], titles)
			}
			for n > 0 && carriedLevels[n-1] >= lvl {
				n--
			}
			start, titles = k, 1
		}
		appendGroup(carried[:n], path[start:], titles)
	}

	flush := func() {
		if len(textRun) == 0 {
			return
		}
		h := 1
		if p.Hierarchy != nil {
			h = *p.Hierarchy
		}
		targetLevel := resolveTargetLevel(textLevels, h)
		if targetLevel == 0 {
			// resolve_target_level returned None (no heading levels in
			// the run): emit the whole run as a single group, exactly
			// like `record_groups.append(text_records.copy())`, behind
			// the carried headings that still govern it.
			path := make([]int, len(textRun))
			for j := range path {
				path[j] = j
			}
			emit(path, 0, bodyLevel)
		} else {
			indexed := make([]indexedLine, len(textRun))
			// minLevel[j] is the highest (numerically lowest) heading
			// level among textRun[:j+1]; it closes the carried headings
			// at or below it.
			minLevel := make([]int, len(textRun))
			lowest := bodyLevel
			for j := range textRun {
				indexed[j] = indexedLine{level: textLevels[j], index: j}
				if lvl := textLevels[j]; lvl > 0 && lvl < lowest {
					lowest = lvl
				}
				minLevel[j] = lowest
			}
			root := buildTree(indexed, targetLevel)
			var pathIndexes [][]int
			root.getPaths(&pathIndexes, nil, targetLevel, p.IncludeHeadingContent)
			for _, path := range pathIndexes {
				if len(path) == 0 {
					continue
				}
				// The re-attached chain is the chunk text's leading segment:
				// every path record up to and including the last title
				// (level <= targetLevel). Ancestor body text folded in by
				// getPaths sits between the titles, so a titles-only chain
				// would not be a text prefix. Position tags are stripped to
				// match the built chunk text.
				titles := 0
				for k, idx := range path {
					if textLevels[idx] <= targetLevel {
						titles = k + 1
					}
				}
				emit(path, titles, minLevel[path[0]])
			}
		}
		carried, carriedLevels = openHeadings(
			append(slices.Clone(carried), textRun...),
			append(slices.Clone(carriedLevels), textLevels...),
		)
		textRun = textRun[:0]
		textLevels = textLevels[:0]
	}

	for i, rec := range records {
		if rec.isText() {
			textRun = append(textRun, rec)
			textLevels = append(textLevels, levels[i])
			continue
		}
		flush()
		recordGroups = append(recordGroups, []lineRecord{rec})
		groupPrefixes = append(groupPrefixes, "")
	}
	flush()
	common.Debug("chunker stage",
		zap.String("component", "Chunker"),
		zap.String("variant", "hierarchy"),
		zap.Int("record_groups", len(recordGroups)),
	)

	docID := globals.GlobalOrInput(parentCtx, nil, "doc_id", upstream.DocID)
	chunks, prefixes := buildChunksFromRecordGroups(recordGroups, groupPrefixes, p, false, docID)
	// Enforce the title-family token ceiling (chunk_token_cap) right after
	// build_chunks and BEFORE the on-demand crop, mirroring
	// invoke() order (build -> cap -> set_chunks). prefixes re-attaches each
	// chunk's ancestor heading chain to every piece the cap splits off.
	if p.ChunkTokenCap > 0 {
		chunks = enforceTitleTokenCap(chunks, prefixes, p.ChunkTokenCap)
	}
	common.Debug("chunker stage",
		zap.String("component", "Chunker"),
		zap.String("variant", "hierarchy"),
		zap.Int("chunks", len(chunks)),
		zap.Bool("plain_text", false),
	)

	// On-demand PDF preview cropping for image/table/text chunks,
	// mirroring the TokenChunker JSON path (token.go:513). Best-effort:
	// a missing or unreadable PDF simply skips cropping.
	engine, eErr := newPDFEngineFromUpstream(parentCtx, db, upstream)
	if eErr != nil {
		common.Warn("HierarchyTitleChunker: could not open PDF for on-demand cropping", zap.Error(eErr))
	}
	if engine != nil {
		defer engine.Close()
		chunks = cropTitleChunks(parentCtx, engine, chunks)
	}

	if len(chunks) == 0 {
		return emptyOutputs(), nil
	}
	out := map[string]any{
		"chunks": chunks,
	}
	return out, nil
}

// HierarchyTitleChunkerComponent is the standalone variant entry point.
type HierarchyTitleChunkerComponent struct {
	name  string
	param titleChunkerParam
}

// NewHierarchyTitleChunker constructs the variant component with
// method pre-set to "hierarchy".
func NewHierarchyTitleChunker(params map[string]any) (runtime.Component, error) {
	conf := map[string]any{"method": "hierarchy"}
	for k, v := range params {
		conf[k] = v
	}
	p := defaultsTitle()
	if err := p.Update(conf); err != nil {
		return nil, fmt.Errorf("HierarchyTitleChunker: %w", err)
	}
	if err := p.TitleChunkerParam.Validate(); err != nil {
		return nil, fmt.Errorf("HierarchyTitleChunker: %w", err)
	}
	return &HierarchyTitleChunkerComponent{
		name:  ComponentNameHierarchyTitleChunker,
		param: p,
	}, nil
}

func (c *HierarchyTitleChunkerComponent) Inputs() map[string]string {
	return ChunkerInputs
}
func (c *HierarchyTitleChunkerComponent) Outputs() map[string]string {
	return ChunkerOutputs
}

func (c *HierarchyTitleChunkerComponent) Invoke(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	if inputs == nil {
		inputs = map[string]any{}
	}
	// `name` is read from the workflow-wide Globals bag (seeded at
	// pipeline start, published by the File component), not from the
	// upstream output map.
	name := globals.GlobalOrInput(ctx, inputs, "name", "")
	if name == "" {
		return map[string]any{
			"chunks": []map[string]any{},
			"_ERROR": "HierarchyTitleChunker: missing required upstream field \"name\"",
		}, nil
	}
	return invokeHierarchy(ctx, db, withName(inputs, name), &c.param)
}

// init registers HierarchyTitleChunker under CategoryIngestion.
func init() {
	MustRegisterChunker(ComponentNameHierarchyTitleChunker)
}
