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

// memory_entity_resolver.go — entity resolution for the ingest pass.
//
// A mention is not an entity: "Acme", "ACME Inc." and "acme" are one company,
// and an entity network that stores three rows for it answers "who works at
// Acme" with a third of the mentions. The extraction template only knows the
// spelling it saw, so the writer resolves each mention against the entities the
// memory already holds before it writes a row:
//
//  1. load the memory's existing entity names (content + meta.aliases) once
//     per batch, bounded so the cost stays fixed;
//  2. score each mention against them — an exact normalised match wins, else
//     the closest name above a similarity threshold;
//  3. anything unmatched becomes a new entity under its normalised key.
//
// The decision is deliberately local (no LLM call): the ambiguity that matters
// here is spelling, not identity. "Is this the same company" is what the
// consolidation pass's semantic merge is for.
package service

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
)

const (
	// memoryEntityCandidateScan bounds the entity names one batch resolves
	// against. The entities a conversation mentions live in its recent window;
	// a memory with a huge network keeps resolving the newest rows.
	memoryEntityCandidateScan = 200
	// memoryEntityAutoMergeScore is the similarity at or above which a mention
	// joins an existing entity without asking. It is set high on purpose: a
	// wrong merge is invisible to the user, a missed merge is not.
	memoryEntityAutoMergeScore = 0.92
)

// memoryEntityCandidate is one entity the memory already holds.
type memoryEntityCandidate struct {
	Key     string
	Name    string
	Aliases []string
	// normalized is the name and its aliases in comparison form, so a mention
	// is scored against the spellings the row was built from.
	normalized []string
}

// memoryEntityResolver answers "which entity row does this mention belong to"
// for one ingest batch. A nil resolver is the degradation path: every mention
// keeps its plain normalised key.
type memoryEntityResolver struct {
	candidates []memoryEntityCandidate
	resolved   map[string]string
	aliases    map[string][]string
}

// resolveMemoryEntities loads the memory's entity candidates and returns the
// resolver for this batch. A store that cannot be read degrades to the plain
// canonical key: entity rows are an index over the facts, so losing the smarter
// match must never lose the extraction.
func (s *MemoryMessageService) resolveMemoryEntities(ctx context.Context, mem *CreateMemoryResponse, names []string, now string) *memoryEntityResolver {
	resolver := &memoryEntityResolver{
		resolved: make(map[string]string, len(names)),
		aliases:  make(map[string][]string, len(names)),
	}
	if s == nil || s.memories == nil || mem == nil || len(names) == 0 {
		return resolver
	}
	resolver.candidates = s.loadMemoryEntityCandidates(ctx, mem)
	for _, name := range names {
		mention := strings.TrimSpace(name)
		key := entityKey(mention)
		if key == "" {
			continue
		}
		canonical, score := resolver.resolve(key)
		resolver.resolved[key] = canonical
		if canonical != key && mention != "" {
			resolver.aliases[canonical] = appendUnique(resolver.aliases[canonical], mention)
		}
		if score > 0 && score < memoryEntityAutoMergeScore {
			common.Info(fmt.Sprintf("memory: entity %q kept its own row for %s (closest candidate scored %.2f)", mention, mem.ID, score))
		}
	}
	return resolver
}

// loadMemoryEntityCandidates reads the entity rows the memory already holds.
func (s *MemoryMessageService) loadMemoryEntityCandidates(ctx context.Context, mem *CreateMemoryResponse) []memoryEntityCandidate {
	if s.memories.docEngine == nil {
		return nil
	}
	result, err := s.memories.docEngine.Search(ctx, &enginetypes.SearchRequest{
		IndexNames:   memoryRowIndexNames(mem, s.memories.docEngine),
		Limit:        memoryEntityCandidateScan,
		SelectFields: []string{"id", "content", "meta"},
		Filter: map[string]interface{}{
			"memory_id":    []string{mem.ID},
			"message_type": []string{memoryEntityMessageType},
			"status":       1,
		},
		OrderBy: (&enginetypes.OrderByExpr{}).Desc("valid_at"),
	})
	if err != nil {
		common.Warn(fmt.Sprintf("memory: could not read entity candidates for %s, falling back to canonical keys: %v", mem.ID, err))
		return nil
	}
	if result == nil || len(result.Chunks) == 0 {
		return nil
	}
	candidates := make([]memoryEntityCandidate, 0, len(result.Chunks))
	for _, chunk := range result.Chunks {
		name := strings.TrimSpace(memoryStringParam(chunk["content"]))
		if name == "" {
			continue
		}
		meta := decodeMemoryRowMeta(chunk["meta"])
		candidate := memoryEntityCandidate{
			Key:     entityKey(name),
			Name:    name,
			Aliases: meta.Aliases,
		}
		if candidate.Key == "" {
			continue
		}
		for _, spelling := range append([]string{name}, meta.Aliases...) {
			if normalized := entityKeyNormalized(spelling); normalized != "" {
				candidate.normalized = appendUnique(candidate.normalized, normalized)
			}
		}
		candidates = append(candidates, candidate)
	}
	return candidates
}

// resolve returns the canonical key a mention joins and the score that decided
// it. A miss returns the mention's own key with score 0.
func (r *memoryEntityResolver) resolve(mentionKey string) (string, float64) {
	if r == nil {
		return mentionKey, 0
	}
	mention := entityKeyNormalized(mentionKey)
	if mention == "" {
		return mentionKey, 0
	}
	bestKey, bestScore := mentionKey, 0.0
	for _, candidate := range r.candidates {
		for _, spelling := range candidate.normalized {
			if spelling == mention {
				return candidate.Key, 1
			}
			score := jaroWinkler(mention, spelling)
			if score > bestScore {
				bestKey, bestScore = candidate.Key, score
			}
		}
	}
	if bestScore >= memoryEntityAutoMergeScore {
		return bestKey, bestScore
	}
	return mentionKey, bestScore
}

// key is the canonical key a mention is stored under. It is the plain
// normalised key when the batch has no resolver.
func (r *memoryEntityResolver) key(name string) string {
	mentionKey := entityKey(name)
	if mentionKey == "" {
		return ""
	}
	if r == nil {
		return mentionKey
	}
	if key, ok := r.resolved[mentionKey]; ok && key != "" {
		return key
	}
	key, _ := r.resolve(mentionKey)
	return key
}

// aliasesFor returns the additional spellings the batch saw for one entity.
func (r *memoryEntityResolver) aliasesFor(key string) []string {
	if r == nil {
		return nil
	}
	return r.aliases[key]
}

// entityNamesOf collects the mention spellings of one extraction, which is what
// the resolver is asked about before the rows are written.
func entityNamesOf(items []extractedMemory) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		for _, name := range item.Meta.Entities {
			if strings.TrimSpace(name) != "" {
				out = append(out, name)
			}
		}
	}
	return out
}

// entityKeyNormalized strips the punctuation that separates spellings of the
// same name ("Acme, Inc." / "Acme Inc") without touching the words. It runs
// before the similarity comparison, never as the stored key: the stored key is
// normalizeFactText, which every other memory subsystem already shares.
func entityKeyNormalized(name string) string {
	var builder strings.Builder
	builder.Grow(len(name))
	previousSpace := true
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r):
			builder.WriteRune(r)
			previousSpace = false
		case r == '\'' || r == '’':
			// "O'Reilly" and "OReilly" are one name.
			continue
		default:
			if !previousSpace {
				builder.WriteRune(' ')
				previousSpace = true
			}
		}
	}
	return strings.TrimSpace(builder.String())
}

// jaroWinkler scores two normalised names in [0,1]. It is the standard
// Jaro-Winkler with a 0.1 prefix bonus (max four characters), which is what
// makes "acme" and "acme inc" score high while "acme" and "acme labs" do not.
func jaroWinkler(a, b string) float64 {
	jaro := jaroSimilarity(a, b)
	if jaro <= 0 {
		return jaro
	}
	prefix := 0
	ar, br := []rune(a), []rune(b)
	for prefix < len(ar) && prefix < len(br) && prefix < 4 && ar[prefix] == br[prefix] {
		prefix++
	}
	return jaro + float64(prefix)*0.1*(1-jaro)
}

// jaroSimilarity is the Jaro score of two strings.
func jaroSimilarity(a, b string) float64 {
	ar, br := []rune(a), []rune(b)
	if len(ar) == 0 && len(br) == 0 {
		return 1
	}
	if len(ar) == 0 || len(br) == 0 {
		return 0
	}
	if a == b {
		return 1
	}
	window := max(len(ar), len(br))/2 - 1
	if window < 0 {
		window = 0
	}
	matchedA := make([]bool, len(ar))
	matchedB := make([]bool, len(br))
	matches := 0
	for i, r := range ar {
		start := max(0, i-window)
		end := min(len(br)-1, i+window)
		for j := start; j <= end; j++ {
			if matchedB[j] || br[j] != r {
				continue
			}
			matchedA[i] = true
			matchedB[j] = true
			matches++
			break
		}
	}
	if matches == 0 {
		return 0
	}
	transpositions := 0
	j := 0
	for i, r := range ar {
		if !matchedA[i] {
			continue
		}
		for !matchedB[j] {
			j++
		}
		if br[j] != r {
			transpositions++
		}
		j++
	}
	m := float64(matches)
	return (m/float64(len(ar)) + m/float64(len(br)) + (m-float64(transpositions)/2)/m) / 3
}

// appendUnique appends value when the list does not carry it yet.
func appendUnique(list []string, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return list
	}
	for _, existing := range list {
		if strings.EqualFold(strings.TrimSpace(existing), value) {
			return list
		}
	}
	if !utf8.ValidString(value) {
		return list
	}
	return append(list, value)
}

// memoryRowIndexNames is the index a memory's rows live in. It mirrors what the
// search path uses: the shared index on Elasticsearch, a per-memory table on
// Infinity. Reading rows through the shared name on Infinity returns nothing,
// which silently disabled every read-side memory pass.
func memoryRowIndexNames(mem *CreateMemoryResponse, docEngine engine.DocEngine) []string {
	if mem == nil {
		return nil
	}
	return memorySearchIndexNames([]*entity.Memory{&mem.Memory}, docEngine)
}
