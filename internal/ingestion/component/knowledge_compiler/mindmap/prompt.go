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

package mindmap

import (
	"fmt"
	"strings"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

const defaultInstructions = `- Step of task:
  1. Generate a title for user's 'TEXT'。
  2. Classify the 'TEXT' into sections of a mind map.
  3. If the subject matter is really complex, split them into sub-sections and sub-subsections.
  4. Add a shot content summary of the bottom level section.

- Output requirement:
  - Generate at least 4 levels.
  - Always try to maximize the number of sub-sections.
  - In language of 'Text'`

const mindMapExtractionPrompt = `
- Role: You're a talent text processor to summarize a piece of text into a mind map.

%s
  - Return JSON only, with this shape:
    {"id":"node title","source_chunk_ids":["chunk id",...],"children":[{"id":"child title","source_chunk_ids":["chunk id",...],"children":[]}]}
  - Every node MUST include source_chunk_ids containing only the IDs of source chunks that support that node.
  - Each source chunk is enclosed by [CHUNK_ID: ...] and [END_CHUNK].

-TEXT-
%s

`

const userMessage = "Output:"

func templateGuidance(cfg map[string]any, language string) string {
	var sections []string
	if rules := strings.TrimSpace(common.LocalizeGuidance(common.Get(cfg, "global_rules"), language)); rules != "" {
		sections = append(sections, rules)
	}
	for _, section := range []struct{ key, heading string }{
		{"entity", "Node types"},
		{"relation", "Relationships"},
	} {
		spec := common.GetMap(cfg, section.key)
		description := common.LocalizeGuidance(common.Get(spec, "description"), language)
		fields := common.RenderTypeGuidance(common.TemplateFields(spec), language, common.LocalizeGuidance)
		if body := strings.TrimSpace(description + "\n" + fields); body != "" {
			sections = append(sections, section.heading+":\n"+body)
		}
	}
	return strings.Join(sections, "\n\n")
}

func renderPrompt(text, guidance string) string {
	instructions := defaultInstructions
	if guidance != "" {
		instructions = fmt.Sprintf(`- Use the following template to select and name topics and group them under their parents.
  Use the language of the source text unless the template specifies otherwise.

%s

- Output requirement:
  - Express the hierarchy through children only. Do not emit cross-links or extra fields.`, guidance)
	}
	return fmt.Sprintf(mindMapExtractionPrompt, instructions, text)
}

type mindmapBatch struct {
	prompt string
	ids    []string
}

// Keep each source chunk intact. The packing target limits grouping, while
// the model window limits the complete request, even for a single chunk.
func packMindmapBatches(chunks []common.Chunk, deps common.Deps, param common.Param) ([]mindmapBatch, error) {
	const defaultWindow, defaultReserve = 4096, 512
	window := deps.ModelContextLen
	if window <= 0 {
		window = defaultWindow
	}
	reserve := defaultReserve
	if limit := param.ChatSettings.MaxTokens; limit != nil && *limit > 0 {
		reserve = *limit
	}
	guidance := templateGuidance(param.TemplateConfig, param.Language)
	tok := deps.Tokenizer
	userTokens := numTokens(tok, userMessage)
	overhead := numTokens(tok, renderPrompt("", guidance)) + userTokens
	budget := min(defaultWindow-defaultReserve, window-reserve-overhead)

	var batches []mindmapBatch
	var sections []string
	var ids []string
	nextOffset := 0
	flush := func() error {
		if len(sections) == 0 {
			return nil
		}
		prompt := renderPrompt(strings.Join(sections, "\n\n"), guidance)
		if tokens := numTokens(tok, prompt) + userTokens; tokens > window-reserve {
			return fmt.Errorf("mindmap: batch %d exceeds the %d-token context window (about %d input tokens, %d reserved for output). Reduce the chunk size or shorten the template", len(batches)+1, window, tokens, reserve)
		}
		batches = append(batches, mindmapBatch{prompt: prompt, ids: ids})
		sections = nil
		ids = nil
		nextOffset = 0
		return nil
	}
	separatorTokens := numTokens(tok, "\n\n")
	for i, chunk := range chunks {
		text := common.FirstNonEmpty(chunk.Text, chunk.Content)
		if strings.TrimSpace(text) == "" {
			continue
		}
		if budget <= 0 {
			return nil, fmt.Errorf("mindmap: no room for source text in the %d-token context window (about %d prompt tokens, %d reserved for output)", window, overhead, reserve)
		}
		id := strings.TrimSpace(chunk.ID)
		if id == "" {
			id = "chunk-" + fmt.Sprint(i+1)
		}
		section := "[CHUNK_ID: " + id + "]\n" + text + "\n[END_CHUNK]"
		sectionTokens := numTokens(tok, section)
		if len(sections) > 0 && nextOffset+sectionTokens > budget {
			if err := flush(); err != nil {
				return nil, err
			}
		}
		sections = append(sections, section)
		ids = append(ids, id)
		nextOffset += sectionTokens + separatorTokens
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return batches, nil
}

func numTokens(tok common.Tokenizer, s string) int {
	if tok != nil {
		return tok.NumTokens(s)
	}
	return common.EstimateTokens(s)
}
