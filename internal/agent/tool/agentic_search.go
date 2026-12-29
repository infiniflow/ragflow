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

package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/dao"
)

// Agentic search retrieval tool names.
//
// Only the three retrieval modes are canvas tools; web search is handled
// through dedicated provider tools (tavily / duckduckgo / …).
const (
	toolHybridSearch = "hybrid_search"
	toolVectorSearch = "vector_search"
	toolBM25Search   = "bm25_search"
)

// hybridSearchArgs is the shared JSON schema for the three retrieval tools.
type hybridSearchArgs struct {
	Query    string   `json:"query" doc:"The search query." required:"true"`
	KbIDs    []string `json:"kb_ids,omitempty" doc:"Optional dataset ids to restrict to."`
	TopN     int      `json:"top_n,omitempty" doc:"Number of passages to return (default 12)."`
	DocScope []string `json:"doc_scope,omitempty" doc:"Optional doc ids to restrict to."`
	Keywords string   `json:"keywords,omitempty" doc:"Comma-separated keywords to narrow results."`
}

type agenticSearchResult struct {
	Chunks  []map[string]interface{} `json:"chunks"`
	DocAggs []map[string]interface{} `json:"doc_aggs,omitempty"`
}

// AgenticSearchTool is the hybrid/vector/bm25 retrieval tool. The search mode
// selects the keyword share of the fusion weight used by the underlying
// retrieval service (RetrievalRequest.KeywordsSimilarityWeight; the vector
// share is its complement):
//
//	hybrid: 0.7 (hybrid of keyword + vector)
//	vector: 0.0 (vector-only)
//	bm25:   1.0 (keyword-only)
//
// It backs onto GetRetrievalService() (the same singleton the agent Retrieval
// tool uses), so DocScope and KB scoping carry through automatically.
type AgenticSearchTool struct {
	mode     string // hybrid_search | vector_search | bm25_search
	weight   float64
	defaults hybridSearchArgs
}

// NewAgenticSearchTool returns the retrieval tool for the given mode.
func NewAgenticSearchTool(mode string) *AgenticSearchTool {
	weight := 0.7
	switch mode {
	case toolVectorSearch:
		weight = 0.0
	case toolBM25Search:
		weight = 1.0
	}
	return &AgenticSearchTool{mode: mode, weight: weight, defaults: hybridSearchArgs{TopN: 12}}
}

func (a *AgenticSearchTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return BuildToolInfo(a.mode, fmt.Sprintf("Search the bound knowledge base(s) for the query (mode=%s). Returns relevant passages.", a.mode), hybridSearchArgs{})
}

// InvokableRun executes the retrieval. It returns JSON with "chunks" (array of
// chunk maps). Retrieval failures are returned so the caller can distinguish
// an unavailable backend from a successful search with no matches.
func (a *AgenticSearchTool) InvokableRun(ctx context.Context, argumentsInJSON string, _ ...einotool.Option) (string, error) {
	var args hybridSearchArgs
	if err := json.Unmarshal([]byte(argumentsInJSON), &args); err != nil {
		return "", fmt.Errorf("%s: parse arguments: %w", a.mode, err)
	}
	if args.TopN <= 0 {
		args.TopN = a.defaults.TopN
	}

	svc := GetRetrievalService()
	tenantID := canvasTenantID(ctx)
	// Route through canvasDatasetIDs so a trusted WithScope injection (when
	// present) intersects the model-supplied kb_ids, preventing escalation
	// outside the conversation's KBs. In the canvas runtime (no injection)
	// explicit kb_ids remain authoritative, preserving prior behavior.
	datasetIDs := canvasDatasetIDs(ctx, args.KbIDs)
	if svc == nil || tenantID == "" || len(datasetIDs) == 0 {
		return jsonChunksEmpty(), nil
	}

	weight := a.weight
	similarityThreshold := 0.2
	req := RetrievalRequest{
		Query:                    strings.TrimSpace(args.Query + " " + args.Keywords),
		DatasetIDs:               datasetIDs,
		TopN:                     args.TopN,
		TopK:                     args.TopN * 4,
		SimilarityThreshold:      &similarityThreshold,
		AllowDenseFallback:       new(false),
		KeywordsSimilarityWeight: &weight,
		DocScope:                 args.DocScope,
		TenantID:                 tenantID,
		ExcludeCompiled:          true,
	}
	chunks, err := svc.Search(ctx, dao.DB, req)
	if err != nil {
		return "", fmt.Errorf("%s: retrieval: %w", a.mode, err)
	}

	// Narrow chunks to keyword-bearing sentences.
	chunks, originals := narrowByKeywords(chunks, args.Keywords)
	result, err := marshalSearchResult(chunks)
	if err != nil {
		return jsonChunksEmpty(), nil
	}
	// Ground only the passages that survived keyword filtering and serialization.
	if evidence, _ := ctx.Value(searchEvidenceKey{}).(*SearchEvidence); evidence != nil {
		evidence.add(chunks, originals)
	}
	return string(result), nil
}

type searchEvidenceKey struct{}

// SearchEvidence collects candidates from parallel search calls in one Agent
// invocation. Only cited passages belong in the shared canvas references.
type SearchEvidence struct {
	mu     sync.Mutex
	chunks []RetrievalChunk
	byID   map[string]*searchHit
}

type searchHit struct {
	index    int
	original string
	excerpts []string
}

// WithSearchEvidence binds the current Agent's collector. A nil collector
// prevents a nested Agent from contributing to its caller's candidates.
func WithSearchEvidence(ctx context.Context, evidence *SearchEvidence) context.Context {
	return context.WithValue(ctx, searchEvidenceKey{}, evidence)
}

func (e *SearchEvidence) add(chunks []RetrievalChunk, originals []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.byID == nil {
		e.byID = make(map[string]*searchHit)
	}
	for i, c := range chunks {
		c.ID = strings.TrimSpace(c.ID)
		c.Content += c.ImageEvidence
		if c.ID == "" || strings.TrimSpace(c.Content) == "" {
			continue
		}
		original := c.Content
		if originals != nil {
			original = originals[i]
		}
		if hit, ok := e.byID[c.ID]; ok {
			if len(c.ImageRefs) > 0 {
				// The first hit's image slice may still be held by a caller of Chunks.
				first := &e.chunks[hit.index]
				first.ImageRefs = runtime.MergeImageRefs(slices.Clone(first.ImageRefs), c.ImageRefs)
			}
			// Compare before highlighting. Image descriptions can differ
			// between queries even when the chunk ID is identical.
			if hit.original == c.Content {
				hit.excerpts = []string{c.Content}
			} else if !slices.Contains(hit.excerpts, original) && !slices.Contains(hit.excerpts, c.Content) {
				hit.excerpts = append(hit.excerpts, c.Content)
				if hit.original != original {
					hit.original = ""
				}
			}
			continue
		}
		e.byID[c.ID] = &searchHit{index: len(e.chunks), original: original, excerpts: []string{c.Content}}
		e.chunks = append(e.chunks, c)
	}
}

// Chunks returns the passages in first-hit order.
func (e *SearchEvidence) Chunks() []RetrievalChunk {
	e.mu.Lock()
	defer e.mu.Unlock()
	chunks := slices.Clone(e.chunks)
	for i, c := range chunks {
		chunks[i].Content = strings.Join(e.byID[c.ID].excerpts, "\n")
	}
	return chunks
}

// Publish records just the selected chunks and derives document counts from them.
func (e *SearchEvidence) Publish(state *runtime.CanvasState, cited map[string]bool) {
	var selected []RetrievalChunk
	excerpts := make(map[string][]string)
	e.mu.Lock()
	for _, c := range e.chunks {
		if cited[c.ID] {
			excerpts[c.ID] = slices.Clone(e.byID[c.ID].excerpts)
			c.Content = strings.Join(excerpts[c.ID], "\n")
			selected = append(selected, c)
		}
	}
	e.mu.Unlock()
	if len(selected) > 0 {
		state.SetAgenticSearchReferences(referenceChunksFromRetrieval(selected), referenceDocAggsFromRetrieval(selected), excerpts)
	}
}

// narrowByKeywords narrows each chunk to keyword-bearing sentences (+/-1
// neighbour) and drops keyword-less chunks. When narrowing, keep the matching
// original text for deduplication only. It is never added to the tool output.
func narrowByKeywords(chunks []RetrievalChunk, keywords string) ([]RetrievalChunk, []string) {
	kwds := splitKeywords(keywords)
	if len(kwds) == 0 {
		return chunks, nil
	}
	seen := map[string]struct{}{}
	out := make([]RetrievalChunk, 0, len(chunks))
	var originals []string
	for _, c := range chunks {
		original := c.Content + c.ImageEvidence
		nc, ok := narrowContent(original, kwds)
		if !ok {
			continue
		}
		hash := md5Hex(nc)
		if _, dup := seen[hash]; dup {
			continue
		}
		seen[hash] = struct{}{}
		originals = append(originals, original)
		c.Content = nc
		c.ImageEvidence = ""
		out = append(out, c)
	}
	return out, originals
}

// isKeywordDelimiter accepts the CJK list punctuation models emit for Chinese
// keywords even though the schema asks for commas.
func isKeywordDelimiter(r rune) bool {
	switch r {
	case ',', '，', ';', '；', '、', '\r', '\n':
		return true
	}
	return false
}

// splitKeywords keeps delimiter-separated terms intact and uses bigrams for free text.
func splitKeywords(keywords string) []string {
	keywords = strings.TrimSpace(keywords)
	if keywords == "" {
		return nil
	}
	kwds := make([]string, 0, 8)
	for k := range strings.FieldsFuncSeq(keywords, isKeywordDelimiter) {
		if k = strings.TrimSpace(k); k != "" {
			kwds = append(kwds, strings.ToLower(k))
		}
	}
	if !strings.ContainsFunc(keywords, isKeywordDelimiter) {
		words := make([]string, 0, 8)
		for w := range strings.SplitSeq(keywords, " ") {
			if w = strings.TrimSpace(w); w != "" {
				words = append(words, strings.ToLower(w))
			}
		}
		bigrams := make([]string, 0, len(words))
		for i := 0; i+1 < len(words); i++ {
			bigrams = append(bigrams, words[i]+" "+words[i+1])
		}
		if len(bigrams) > 0 {
			return bigrams
		}
	}
	return kwds
}

var sentEnd = regexp.MustCompile(`[。！？；!?;]+|\.`)

// splitSentences splits text into sentences, keeping each terminator attached.
// A period next to a digit is not a terminator ("3.14" / "v1.2"); RE2 has no
// lookaround, so that guard is applied here.
func splitSentences(content string) []string {
	var sents []string
	start := 0
	for _, m := range sentEnd.FindAllStringIndex(content, -1) {
		if content[m[0]] == '.' && (m[0] > 0 && isASCIIDigit(content[m[0]-1]) || m[1] < len(content) && isASCIIDigit(content[m[1]])) {
			continue
		}
		if seg := content[start:m[1]]; strings.TrimSpace(seg) != "" {
			sents = append(sents, seg)
		}
		start = m[1]
	}
	if tail := content[start:]; strings.TrimSpace(tail) != "" {
		sents = append(sents, tail)
	}
	return sents
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

// narrowContent returns the keyword-bearing sentences (+/-1 neighbour) with the
// keyword highlighted, or (_, false) if no keyword occurs.
func narrowContent(content string, kwds []string) (string, bool) {
	if strings.TrimSpace(content) == "" {
		return "", false
	}
	sents := splitSentences(content)
	if len(sents) == 0 {
		return "", false
	}
	keep := map[int]bool{}
	matched := false
	for i, s := range sents {
		low := strings.ToLower(s)
		for _, kw := range kwds {
			if kw != "" && strings.Contains(low, kw) {
				matched = true
				if i > 0 {
					keep[i-1] = true
				}
				keep[i] = true
				if i+1 < len(sents) {
					keep[i+1] = true
				}
				break
			}
		}
	}
	if !matched {
		return "", false
	}
	var b strings.Builder
	for i := 0; i < len(sents); i++ {
		if keep[i] {
			b.WriteString(sents[i])
		}
	}
	return "..." + highlightKeywords(b.String(), kwds) + "...", true
}

// highlightKeywords wraps keyword occurrences in `*term*` markers — NOT an
// XML tag, distinguishing narrowed snippets from the search engine's `<em>`
// highlight markup.
func highlightKeywords(text string, kwds []string) string {
	if len(kwds) == 0 {
		return text
	}
	// Sort by length desc so longer terms match first.
	terms := make([]string, len(kwds))
	copy(terms, kwds)
	for i := 1; i < len(terms); i++ {
		for j := i; j > 0 && len(terms[j]) > len(terms[j-1]); j-- {
			terms[j], terms[j-1] = terms[j-1], terms[j]
		}
	}
	pattern := "("
	for i, t := range terms {
		if t == "" {
			continue
		}
		if i > 0 {
			pattern += "|"
		}
		pattern += regexp.QuoteMeta(t)
	}
	pattern += ")"
	re := regexp.MustCompile(`(?i)` + pattern)
	return re.ReplaceAllString(text, "*${1}*")
}

func md5Hex(s string) string {
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return fmt.Sprintf("%08x", h)
}

func jsonChunksEmpty() string {
	return `{"chunks":[]}`
}

func marshalSearchResult(chunks []RetrievalChunk) ([]byte, error) {
	type outChunk struct {
		ID         string  `json:"id"`
		Content    string  `json:"content"`
		DocumentID string  `json:"doc_id"`
		DocName    string  `json:"docnm_kwd"`
		Score      float64 `json:"similarity"`
	}
	out := make([]outChunk, 0, len(chunks))
	for _, c := range chunks {
		out = append(out, outChunk{
			ID: c.ID, Content: c.Content + c.ImageEvidence, DocumentID: c.DocumentID,
			DocName: c.DocumentName, Score: c.Score,
		})
	}
	return json.Marshal(map[string]interface{}{"chunks": out})
}
