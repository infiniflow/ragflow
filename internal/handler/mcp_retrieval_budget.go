package handler

import (
	"encoding/json"
	"fmt"
	"maps"
	"sort"
	"unicode/utf8"

	"ragflow/internal/mcp"
	"ragflow/internal/utility"
)

// limitRetrieval measures the JSON text channel, including escaping, punctuation
// and pagination. The service's order and total hit count must not change.
func limitRetrieval(out *mcp.RetrievalOutput, req mcp.RetrievalRequest) error {
	if !req.Compact && req.MaxChars == 0 {
		return nil
	}
	chunks := out.Chunks
	truncated := false
	if req.Compact {
		for _, chunk := range chunks {
			text, _ := chunk["content"].(string)
			snippet := utility.TruncateRunes(text, 500)
			if snippet != text {
				truncated = true
				chunk["content"] = snippet
			}
		}
	}
	counts := func(n int, cut bool) {
		out.Pagination["returned_count"] = n
		out.Pagination["omitted_chunks"] = len(chunks) - n
		out.Pagination["truncated"] = cut || truncated || n < len(chunks)
	}
	counts(len(chunks), false)
	if req.MaxChars == 0 {
		return nil
	}

	// Charge the envelope separately to avoid re-encoding earlier chunks.
	out.Chunks = chunks[:0]
	envelopeSize := func(n int, cut bool) (int, error) {
		counts(n, cut)
		data, err := json.Marshal(out)
		return utf8.RuneCount(data), err
	}
	tooSmall := fmt.Errorf("max_chars=%d is too small for the result and its citations; increase max_chars or enable compact", req.MaxChars)
	// Pagination changes as chunks are admitted: a complete page serializes
	// "truncated":false, one character larger than the all-omitted envelope,
	// and the numeric counters can gain digits. Use the largest envelope of
	// these states for every budget decision so an earlier passage cannot
	// consume a character reserved for a later citation.
	conservative := 0
	for n := 0; n <= len(chunks); n++ {
		for _, cut := range []bool{false, true} {
			size, err := envelopeSize(n, cut)
			if err != nil {
				return err
			}
			conservative = max(conservative, size)
		}
	}
	counts(len(chunks), false)
	base := conservative
	if base > req.MaxChars {
		return tooSmall
	}
	// Reserve a readable prefix and citation for up to the first three
	// compact hits when the budget permits. Charge escaped JSON, including commas.
	var reserve [3]int
	if req.Compact && len(chunks) >= 2 {
		last := min(len(chunks), 3) - 1
		for j := last; j >= 0; j-- {
			preview := maps.Clone(chunks[j])
			text, _ := preview["content"].(string)
			preview["content"] = utility.TruncateRunes(text, 80)
			b, err := json.Marshal(preview)
			if err != nil {
				return err
			}
			reserve[j] = utf8.RuneCount(b)
			if j > 0 {
				reserve[j]++ // Comma before this preview.
			}
			if j < last {
				reserve[j] += reserve[j+1]
			}
		}
		if base+reserve[0] > req.MaxChars {
			reserve = [3]int{}
		}
	}
	used := 0
	for i, chunk := range chunks {
		limit := req.MaxChars
		if i < 2 {
			limit -= reserve[i+1]
		}
		env, err := envelopeSize(i+1, false)
		if err != nil {
			return err
		}
		base = max(env, conservative)
		if i > 0 {
			used++ // comma between chunks
		}
		data, err := json.Marshal(chunk)
		if err != nil {
			return err
		}
		size := utf8.RuneCount(data)
		if base+used+size <= limit {
			used += size
			continue
		}

		env, err = envelopeSize(i+1, true)
		if err != nil {
			return err
		}
		base = max(env, conservative)
		text, _ := chunk["content"].(string)
		encoded, _ := json.Marshal(text)
		available := limit - base - used - size + utf8.RuneCount(encoded)
		if available > 2 && text != "" {
			runes := []rune(text)
			// Always shorten the passage if the truncation flag saved a character.
			n := sort.Search(min(len(runes), available+1), func(n int) bool {
				prefix, _ := json.Marshal(string(runes[:n]))
				return utf8.RuneCount(prefix) > available
			}) - 1
			if n > 0 {
				chunk["content"] = string(runes[:n])
				if limit < req.MaxChars {
					truncated = true
					data, err = json.Marshal(chunk)
					if err != nil {
						return err
					}
					used += utf8.RuneCount(data)
					continue
				}
				out.Chunks = chunks[:i+1]
				return nil
			}
		}
		if i == 0 {
			return tooSmall
		}
		counts(i, true)
		out.Chunks = chunks[:i]
		return nil
	}
	out.Chunks = chunks
	return nil
}

// shareRetrievalSource moves the citation only if every passage has the
// same complete source. The budget must include the citation exactly once.
func shareRetrievalSource(out *mcp.RetrievalOutput) {
	if len(out.Chunks) < 2 {
		return
	}
	source := make(map[string]any, 4)
	for _, key := range []string{"dataset_id", "dataset_name", "document_id", "document_name"} {
		value, ok := out.Chunks[0][key].(string)
		if !ok || value == "" {
			return
		}
		for _, chunk := range out.Chunks[1:] {
			if chunk[key] != value {
				return
			}
		}
		source[key] = value
	}
	for _, chunk := range out.Chunks {
		for key := range source {
			delete(chunk, key)
		}
	}
	out.Source = source
}
