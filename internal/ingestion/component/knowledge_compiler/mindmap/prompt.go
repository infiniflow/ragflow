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
		fields := common.RenderTypeGuidance(common.TemplateFields(spec), language)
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

// Keep the existing batch cap and reserve room for the template and JSON response.
func batchBudget(deps common.Deps, guidance string) (int, error) {
	const defaultWindow, reserve = 4096, 512
	const maxBatch = defaultWindow - reserve
	if guidance == "" {
		return maxBatch, nil
	}
	overhead := numTokens(deps.Tokenizer, renderPrompt("", guidance)+userMessage)
	window := deps.ModelContextLen
	if window <= 0 {
		window = defaultWindow
	} else if overhead >= window {
		return 0, fmt.Errorf("mindmap: template prompt needs about %d tokens, leaving no room for source text in the %d-token context window", overhead, window)
	}
	return max(1, min(maxBatch, window-overhead-reserve)), nil
}

type mindmapBatch struct {
	text string
	ids  []string
}

func packMindmapBatches(chunks []common.Chunk, tok common.Tokenizer, budget int) []mindmapBatch {
	var batches []mindmapBatch
	var sections []string
	var ids []string
	cnt := 0
	flush := func() {
		if len(sections) == 0 {
			return
		}
		batches = append(batches, mindmapBatch{
			text: strings.Join(sections, "\n\n"),
			ids:  append([]string(nil), ids...),
		})
		sections = nil
		ids = nil
		cnt = 0
	}
	for i, chunk := range chunks {
		text := common.FirstNonEmpty(chunk.Text, chunk.Content)
		if strings.TrimSpace(text) == "" {
			continue
		}
		id := strings.TrimSpace(chunk.ID)
		if id == "" {
			id = "chunk-" + fmt.Sprint(i+1)
		}
		section := "[CHUNK_ID: " + id + "]\n" + text + "\n[END_CHUNK]"
		sectionTokens := numTokens(tok, section)
		if cnt+sectionTokens >= budget && len(sections) > 0 {
			flush()
		}
		sections = append(sections, section)
		ids = append(ids, id)
		cnt += sectionTokens
	}
	flush()
	return batches
}

func numTokens(tok common.Tokenizer, s string) int {
	if tok != nil {
		return tok.NumTokens(s)
	}
	return common.EstimateTokens(s)
}
