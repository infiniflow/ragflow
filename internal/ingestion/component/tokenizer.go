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
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/ingestion/chunkcache"
	"ragflow/internal/ingestion/component/globals"
	"ragflow/internal/ingestion/component/progress"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/tokenizer"
)

const ComponentNameTokenizer = schema.ComponentNameTokenizer

// titleExtRE strips a trailing file-extension (e.g. ".pdf") from the
// upstream document name before tokenizing it. It mirrors the
// `re.sub(r"\.[a-zA-Z]+$", "", name)` extension strip performed by the
// upstream tokenizer.
var titleExtRE = regexp.MustCompile(`\.[a-zA-Z]+$`)

// esKeywordMaxTermBytes is the upper bound for a single term stored in an
// Elasticsearch keyword field.
const esKeywordMaxTermBytes = 32766

// sanitizeKeywordTerm returns a keyword that fits into an Elasticsearch keyword
// field. Small terms are returned unchanged; oversized terms are truncated at a
// UTF-8 character boundary and trailing whitespace is stripped.
func sanitizeKeywordTerm(term string) string {
	term = strings.TrimSpace(term)
	if term == "" {
		return ""
	}
	if len(term) <= esKeywordMaxTermBytes {
		return term
	}
	length := 0
	end := 0
	for _, r := range term {
		size := utf8.RuneLen(r)
		if length+size > esKeywordMaxTermBytes {
			break
		}
		length += size
		end += size
	}
	return strings.TrimRightFunc(term[:end], unicode.IsSpace)
}

// EmbeddingResult holds the vector and token usage for one model input.
type EmbeddingResult struct {
	Vector     []float64
	TokenCount int
}

// Embedder is the testability seam for the embedding branch.
type Embedder interface {
	MaxTokens() int
	BatchSize() int
	Encode(ctx context.Context, texts []string) ([]EmbeddingResult, error)
}

// EmbedderTrimmer is an OPTIONAL extension of Embedder, implemented by embedders
// that can count with the embedding model's own tokenizer (or a calibrated upper
// bound of it) instead of cl100k_base. When present the component uses it for
// every truncation, because cl100k and a model's own tokenizer disagree by up to
// ~2% and the sign of the disagreement depends on the content: a chunk that
// cl100k scores just under the limit can be over it in the model's tokenizer,
// which the provider answers with a 400 and, before this, the loss of the whole
// document. See internal/tokenizer/embedding_token_limits.md.
type EmbedderTrimmer interface {
	Trim(text string) (trimmed string, tokens int)
}

// EmbedderMaxResolver is the optional counterpart that exposes the input window
// to honour: the model's declared value, then the provider catalog's
// context_length. Without it the component has to guess, and guessing 8192
// overshoots the window of every model with a smaller one.
type EmbedderMaxResolver interface {
	ResolveMaxTokens() int
}

// trimForEmbedding trims `text` the best way the embedder allows.
func trimForEmbedding(embedder Embedder, text string) string {
	if trimmer, ok := embedder.(EmbedderTrimmer); ok {
		trimmed, _ := trimmer.Trim(text)
		return trimmed
	}
	return truncateForEmbedding(text, resolveEmbedderMaxTokens(embedder))
}

// resolveEmbedderMaxTokens is the window the embedder will actually honour.
func resolveEmbedderMaxTokens(embedder Embedder) int {
	if resolver, ok := embedder.(EmbedderMaxResolver); ok {
		return resolver.ResolveMaxTokens()
	}
	return embedder.MaxTokens()
}

// tableStructureTagRe mirrors the tokenizer's cleaned_txt step: table-structure tags are replaced
// with a space before the emptiness check and before the text is embedded,
// so a chunk that is nothing but an empty table carries no embeddable
// content. The attribute group is deliberately bounded to 12 non-tag
// characters, exactly like the pattern: a tag with longer attributes
// survives the strip. Do not "fix" the bound — it is parity, not a bug.
var tableStructureTagRe = regexp.MustCompile(`</?(table|td|caption|tr|th)( [^<>]{0,12})?>`)

// cleanEmbedText applies the table-structure strip and trims, mirroring
// cleaned_txt. The stripped text is both the emptiness check and
// what gets embedded — appends cleaned_txt to the embedding batch, not the raw chunk
func cleanEmbedText(raw string) string {
	if strings.Contains(raw, "<") {
		raw = tableStructureTagRe.ReplaceAllString(raw, " ")
	}
	return strings.TrimSpace(raw)
}

// EmbedderResolver resolves the embedder and its dataset-bound embedding-model
// id for one tokenizer invocation. The resolver derives the model exclusively
// from the knowledgebase's configured embd_id (see internal/ingestion/task/
// embedder.go); it never reads any embedding identifier from the DSL. The
// returned embdID is the stable string the tokenizer keys its per-chunk
// embedding cache on, so a KB whose embedding model changes yields a different
// key and never serves a stale vector.
type EmbedderResolver func(ctx context.Context, tenantID, kbID string) (Embedder, string, error)

// DefaultEmbedderResolver is injected by the ingestion task package so the
// component can use the dataset's model without importing the service layer.
var DefaultEmbedderResolver EmbedderResolver

// TokenizerComponent tokenizes upstream chunks and optionally embeds them
// using the dataset's model. By default, vectors are returned in q_<n>_vec
// fields. A terminal tokenizer can send them to VectorSink instead.
type TokenizerComponent struct {
	VectorSink VectorSink
	param      schema.TokenizerParam
	resolver   EmbedderResolver
}

// VectorSink receives final, weighted vectors instead of exporting them inline.
type VectorSink interface {
	Begin(rows int) error
	Put(ctx context.Context, row int, vector []float64) error
	Flush(ctx context.Context) error
	Has(row int) bool
}

// NewTokenizerComponent constructs a production TokenizerComponent from DSL
// params. Mirrors `TokenizerParam` defaults (search_method =
// ["full_text","embedding"], filename_embd_weight=0.1, fields=["text"]). The
// embedding branch resolves its embedder via the injected
// DefaultEmbedderResolver (wired by the ingestion task package).
func NewTokenizerComponent(params map[string]any) (runtime.Component, error) {
	return newTokenizerComponent(params, nil)
}

// NewTokenizerComponentWithResolver is TEST-ONLY. It injects an explicit
// embedder resolver so unit/integration tests can stub the embedding backend
// without touching the model provider. Production code MUST use
// NewTokenizerComponent and rely on DefaultEmbedderResolver instead.
func NewTokenizerComponentWithResolver(params map[string]any, resolver EmbedderResolver) (runtime.Component, error) {
	return newTokenizerComponent(params, resolver)
}

func newTokenizerComponent(params map[string]any, resolver EmbedderResolver) (runtime.Component, error) {
	p := schema.TokenizerParam{}.Defaults()
	if params != nil {
		if v, ok := params["search_method"]; ok {
			// Replace (not append) so a caller-supplied
			// search_method = ["full_text"] correctly disables
			// embedding. TokenizerParam similarly treats
			// caller-supplied values as the full set.
			p.SearchMethod = nil
			switch t := v.(type) {
			case []any:
				for _, x := range t {
					if s, ok := x.(string); ok {
						p.SearchMethod = append(p.SearchMethod, s)
					}
				}
			case []string:
				p.SearchMethod = append(p.SearchMethod, t...)
			}
		}
		if v, ok := params["filename_embd_weight"]; ok {
			switch t := v.(type) {
			case float64:
				p.FilenameEmbdWeight = t
			case int:
				p.FilenameEmbdWeight = float64(t)
			}
		}
		if v, ok := params["fields"]; ok {
			// Replace (not append) so fields = ["summary"] does not
			// silently embed the default "text" as well. Blank names
			// are dropped: an empty selection keeps the default
			// instead of selecting no text at all.
			var fields []string
			add := func(s string) {
				if s = strings.TrimSpace(s); s != "" {
					fields = append(fields, s)
				}
			}
			switch t := v.(type) {
			case string:
				add(t)
			case []any:
				for _, x := range t {
					if s, ok := x.(string); ok {
						add(s)
					}
				}
			case []string:
				for _, s := range t {
					add(s)
				}
			}
			if len(fields) > 0 {
				p.Fields = fields
			}
		}
	}
	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("tokenizer: param check: %w", err)
	}
	return &TokenizerComponent{param: p, resolver: resolver}, nil
}

// Inputs returns the parameter metadata.
func (c *TokenizerComponent) Inputs() map[string]string {
	return map[string]string{
		"tenant_id": "Tenant identifier used to resolve the embedding model (mirrors python self._canvas._tenant_id).",
		"kb_id":     "Knowledgebase identifier used to resolve the bound embedding model (kb.embd_id). The embedding model is taken exclusively from the dataset; the DSL must not configure it.",
		"chunks":    "Upstream chunker-produced chunk list.",
		"json":      "Structured parser payload; used when chunks is absent.",
		"name":      "Upstream document name (used for title_tks and the title-blended embedding).",
	}
}

// Outputs returns the parameter metadata. Mirrors set_output
// contract for Tokenizer.
func (c *TokenizerComponent) Outputs() map[string]string {
	return map[string]string{
		"chunks":                      "Tokenized chunk list (each entry gains content_ltks / content_sm_ltks / title_tks and, when embedding is requested, q_<n>_vec).",
		"embedding_token_consumption": "Non-negative token count consumed by the embedding call. Omitted when no embedding ran.",
		"_created_time":               "RFC3339Nano creation timestamp (TrackElapsed).",
		"_elapsed_time":               "Wall-clock seconds (TrackElapsed).",
	}
}

// Invoke computes full-text tokens and embeddings for the selected search
// methods. Chunks with no embeddable text still retain their full-text fields.
func (c *TokenizerComponent) Invoke(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	// Run-level metadata lives in the workflow-wide CanvasState.Globals
	// bag (seeded at pipeline start, published by the File component),
	// not in the upstream output map — see GlobalOrInput.
	name := globals.GlobalOrInput(ctx, inputs, "name", "")
	tenantID := globals.GlobalOrInput(ctx, inputs, "tenant_id", "")
	kbID := globals.GlobalOrInput(ctx, inputs, "kb_id", "")

	// decodeTokenizerFromUpstream validates `name`; carry the resolved
	// name into the decode input so both a Globals-backed run and a
	// headless run (no Globals attached) satisfy it.
	decInputs := inputs
	if name != "" {
		decInputs = cloneInputs(inputs)
		decInputs["name"] = name
	}
	upstream, err := decodeTokenizerFromUpstream(decInputs)
	if err != nil {
		return nil, err
	}
	chunks := chunksFromTokenizerUpstream(upstream)
	common.Debug("tokenizer stage",
		zap.String("component", "Tokenizer"),
		zap.Int("input_chunks", len(chunks)),
	)
	titleStem := titleExtRE.ReplaceAllString(name, "")
	if toks := declaredTitleTokens(chunks); len(toks) > 0 {
		titleStem = strings.TrimSpace(titleStem + " " + strings.Join(toks, " "))
	}

	// chunk_order_int is the position of the chunk in the (post-filter) reading
	// sequence. It is set unconditionally on every surviving chunk so that all
	// retrievable chunks carry a stable reading-order index on every path, not
	// just chunks+full_text. Because it enumerates the slice after filtering,
	// the values are contiguous and 0-based within Go.
	for i := range chunks {
		ck := &chunks[i]
		ck.ChunkOrderInt = intPtr(i)
		// The Tokenizer owns the *_tks fields: drop inherited ones so they
		// never outlive the terms they were built from.
		delete(ck.Extra, "question_tks")
		delete(ck.Extra, "important_tks")
		ck.Questions = cleanTerms(ck.Questions, strings.TrimSpace)
		ck.Keywords = cleanTerms(ck.Keywords, sanitizeKeywordTerm)
	}

	language := globals.GlobalOrInput(ctx, inputs, "lang", "English")

	if slices.Contains(c.param.SearchMethod, "full_text") {
		if err := tokenizeChunks(chunks, titleStem, language); err != nil {
			return nil, err
		}
	}

	out := map[string]any{}
	copyPipelineControlValues(out, inputs)

	if shouldHaveEmbedding(c.param.SearchMethod, kbID) {
		embedded, tokenCount, err := c.embedChunks(ctx, tenantID, kbID, name, chunks, chunkcache.Client())
		if err != nil {
			return nil, err
		}
		chunks = embedded
		out["embedding_token_consumption"] = tokenCount
	}
	rows, err := exportAndClearTokenizerChunks(chunks, c.param.SearchMethod, c.param.Fields, kbID, c.VectorSink)
	if err != nil {
		return nil, err
	}
	out["chunks"] = rows

	common.Debug("tokenizer stage",
		zap.String("component", "Tokenizer"),
		zap.Int("output_chunks", len(rows)),
	)
	return out, nil
}

func copyPipelineControlValues(output, input map[string]any) {
	for _, key := range []string{"wiki_active_map_states"} {
		if value, exists := input[key]; exists {
			output[key] = value
		}
	}
}

func (c *TokenizerComponent) embedChunks(ctx context.Context, tenantID, kbID, name string, chunks []schema.ChunkDoc, store chunkcache.Store) ([]schema.ChunkDoc, int, error) {
	if len(chunks) == 0 {
		return chunks, 0, nil
	}
	// An explicit (test-only) resolver wins; production wiring leaves it nil
	// and falls back to the injected DefaultEmbedderResolver.
	resolver := c.resolver
	if resolver == nil {
		resolver = DefaultEmbedderResolver
	}
	if resolver == nil {
		return nil, 0, fmt.Errorf("tokenizer: embedding requested but no embedder resolver configured")
	}
	embedder, embdID, err := resolver(ctx, tenantID, kbID)
	if err != nil {
		return nil, 0, fmt.Errorf("tokenizer: resolve embedder: %w", err)
	}
	if embedder == nil {
		return nil, 0, fmt.Errorf("tokenizer: embedding requested but encoder resolution returned nil")
	}

	job := embeddingJob{
		model:       embedder,
		modelID:     embdID,
		store:       store,
		chunks:      chunks,
		sink:        c.VectorSink,
		titleWeight: c.param.FilenameEmbdWeight,
	}
	if job.sink == nil {
		job.inline = make([]*contentEmbedding, len(chunks))
	}
	texts, rows, cacheHits := job.prepare(ctx, c.param.Fields)
	if len(texts)+cacheHits == 0 { // No content: do not charge for a title.
		return chunks, 0, nil
	}
	job.title, err = encodeTitle(ctx, embedder, name)
	if err != nil {
		return nil, 0, err
	}
	batchSize := embedder.BatchSize()
	if batchSize <= 0 {
		return nil, 0, fmt.Errorf("tokenizer: embedder reported non-positive batch size %d", batchSize)
	}
	job.input, err = json.Marshal(enginetypes.ChunkEmbeddingInput{Title: name, Fields: c.param.Fields, TitleWeight: job.titleWeight})
	if err != nil {
		return nil, 0, fmt.Errorf("tokenizer: encode chunk embedding input: %w", err)
	}
	if job.sink != nil {
		// The title is now available, so even an all-hit run can publish
		// each merged vector immediately instead of retaining all cache hits.
		cacheHits, err = job.stageCacheHits(ctx, texts, rows)
		if err != nil {
			return nil, 0, err
		}
		texts, rows = texts[:len(texts)-cacheHits], rows[:len(rows)-cacheHits]
	}
	tokens, err := job.encode(ctx, texts, rows, cacheHits, batchSize)
	if err != nil {
		return nil, 0, err
	}
	// Inline runs publish and backfill only after all Encode calls succeed.
	for i, content := range job.inline {
		if content == nil {
			continue
		}
		job.inline[i] = nil
		if err := job.publish(ctx, i, *content); err != nil {
			return nil, 0, err
		}
	}
	return chunks, tokens, nil
}

// Content cache entries never include filename weighting. Only fresh results
// carry the exact (field-selected and truncated) text for cache backfill.
type contentEmbedding struct {
	vector       []float64
	backfillText string
}

type embeddingJob struct {
	model       Embedder
	modelID     string
	store       chunkcache.Store
	chunks      []schema.ChunkDoc
	title       *EmbeddingResult
	titleWeight float64
	input       json.RawMessage
	sink        VectorSink
	inline      []*contentEmbedding // nil when vectors are staged batch by batch
}

// A chunk ID can stay the same when field selection or truncation changes.
// Key by the model and the exact text sent to Encode so a retry cannot reuse
// a stale vector. Filename weighting is applied after the cache lookup.
func (j *embeddingJob) cacheKey(row int, text string) string {
	if j.store == nil || j.modelID == "" {
		return ""
	}
	id, _ := j.chunks[row].GetExtraString("id")
	return chunkcache.Key("emb", j.modelID, id, text)
}

func (j *embeddingJob) cachedVector(ctx context.Context, row int, text string) []float64 {
	cached, hit := chunkcache.Get(ctx, j.store, j.cacheKey(row, text))
	var vec []float64
	if hit && json.Unmarshal([]byte(cached), &vec) == nil && len(vec) > 0 {
		return vec
	}
	return nil
}

func (j *embeddingJob) prepare(ctx context.Context, fields []string) (texts []string, rows []int, cacheHits int) {
	texts = make([]string, 0, len(j.chunks))
	rows = make([]int, 0, len(j.chunks))
	missing, emptyAfterTrim := 0, 0
	for i, ck := range j.chunks {
		raw := concatFields(ck, fields)
		text := cleanEmbedText(raw)
		if text == "" {
			// Whitespace and table tags are valid empty rows. Only a field
			// selection that produced nothing at all warrants a warning.
			if raw == "" {
				missing++
			}
			continue
		}
		trunc := trimForEmbedding(j.model, text)
		if strings.TrimSpace(trunc) == "" {
			// vLLM rejects the whole batch with HTTP 400 for one empty input.
			// Export requires a vector based on the pre-trim text, so use that
			// text and let the embedder retry with a shorter input if needed.
			emptyAfterTrim++
			trunc = text
		}
		if j.inline != nil {
			if vec := j.cachedVector(ctx, i, trunc); vec != nil {
				j.inline[i] = &contentEmbedding{vector: vec}
				cacheHits++
				continue
			}
		}
		texts = append(texts, trunc)
		rows = append(rows, i)
	}
	if missing > 0 {
		common.Warn("Tokenizer: configured fields produced no text for some chunks; they were skipped",
			zap.Strings("fields", fields), zap.Int("chunks", missing), zap.Int("total_chunks", len(j.chunks)))
	}
	if emptyAfterTrim > 0 {
		common.Warn("Tokenizer: embedder returned no text after trimming; embedded the untrimmed text instead",
			zap.Int("chunks", emptyAfterTrim), zap.Int("total_chunks", len(j.chunks)))
	}
	return texts, rows, cacheHits
}

func encodeTitle(ctx context.Context, model Embedder, name string) (*EmbeddingResult, error) {
	// go_intentional (A3): embedding a blank title would bias every chunk.
	// Check for whitespace here but send a nonblank filename verbatim.
	if strings.TrimSpace(name) == "" {
		common.Warn("Tokenizer: empty name provided from upstream, embedding will skip title weighting")
		return nil, nil
	}
	finish := runtime.TrackIO(ctx, "Tokenizer", "Embedding title", "chunks=1")
	results, err := model.Encode(ctx, []string{name})
	finish()
	if err != nil {
		return nil, fmt.Errorf("tokenizer: encode title: %w", err)
	}
	if len(results) != 1 {
		return nil, fmt.Errorf("tokenizer: encode title returned %d vectors for 1 chunk", len(results))
	}
	return &results[0], nil
}

// stageCacheHits compacts misses in place, preserving model input order and batches.
func (j *embeddingJob) stageCacheHits(ctx context.Context, texts []string, rows []int) (int, error) {
	if err := j.sink.Begin(len(j.chunks)); err != nil {
		return 0, err
	}
	misses := 0
	for i, row := range rows {
		if vec := j.cachedVector(ctx, row, texts[i]); vec != nil {
			if err := j.publish(ctx, row, contentEmbedding{vector: vec}); err != nil {
				return 0, err
			}
			continue
		}
		texts[misses], rows[misses] = texts[i], row
		misses++
	}
	return len(rows) - misses, j.sink.Flush(ctx)
}

func (j *embeddingJob) encode(ctx context.Context, texts []string, rows []int, cacheHits, batchSize int) (int, error) {
	tokens := 0
	if j.title != nil {
		tokens = j.title.TokenCount
	}
	total := cacheHits + len(texts)
	counter := progress.NewCounter(ctx, progress.UnitChunkEmbed, uint32(total), progress.Window{Span: 1})
	batchTotal := (len(texts) + batchSize - 1) / batchSize
	for start := 0; start < len(texts); start += batchSize {
		end := min(start+batchSize, len(texts))
		detail := fmt.Sprintf("batch=%d/%d chunks=%d", start/batchSize+1, batchTotal, end-start)
		finish := runtime.TrackIO(ctx, "Tokenizer", "Embedding chunks", detail)
		results, err := j.model.Encode(ctx, texts[start:end])
		finish()
		if err != nil {
			return 0, fmt.Errorf("tokenizer: encode: %w", err)
		}
		if len(results) != end-start {
			return 0, fmt.Errorf("tokenizer: encode returned %d vectors for %d chunks", len(results), end-start)
		}
		for offset, result := range results {
			i := start + offset
			content := contentEmbedding{vector: result.Vector, backfillText: texts[i]}
			if j.inline != nil {
				j.inline[rows[i]] = &content
			} else if err := j.publish(ctx, rows[i], content); err != nil {
				return 0, err
			}
			tokens += result.TokenCount
		}
		if j.sink != nil {
			if err := j.sink.Flush(ctx); err != nil {
				return 0, err
			}
		}
		counter.Report(uint32(cacheHits+end), uint32(total))
	}
	counter.Finish()
	return tokens, nil
}

func (j *embeddingJob) publish(ctx context.Context, row int, content contentEmbedding) error {
	merged := content.vector
	if j.title != nil {
		var err error
		merged, err = mergeEmbeddingVectors(j.title.Vector, content.vector, j.titleWeight)
		if err != nil {
			return fmt.Errorf("tokenizer: merge vectors: %w", err)
		}
	}
	chunk := &j.chunks[row]
	if j.sink != nil {
		if err := j.sink.Put(ctx, row, merged); err != nil {
			return err
		}
	} else if err := chunk.SetExtraValue(common.VectorColumnName(len(merged)), merged); err != nil {
		return fmt.Errorf("tokenizer: vector marshal: %w", err)
	}
	extra, err := enginetypes.MergeChunkEmbeddingInput(chunk.Extra["extra"], j.input)
	if err != nil {
		return fmt.Errorf("tokenizer: merge chunk embedding input: %w", err)
	}
	if err := chunk.SetExtraValue("extra", extra); err != nil {
		return fmt.Errorf("tokenizer: store chunk embedding input: %w", err)
	}
	// Cache only fresh, unweighted content so changing the filename or its
	// weight does not require embedding the same content again.
	if content.backfillText == "" {
		return nil
	}
	if key := j.cacheKey(row, content.backfillText); key != "" {
		if b, err := json.Marshal(content.vector); err == nil {
			chunkcache.Set(ctx, j.store, key, string(b))
		}
	}
	return nil
}

// defaultEmbeddingTokenLimit is the safe fallback used when an embedder reports
// no token limit at all. It is deliberately conservative: overshooting a model's
// window is a rejected request, while undershooting only truncates.
const defaultEmbeddingTokenLimit = tokenizer.EmbeddingTokenLimitDefault

// truncateForEmbedding keeps the first `limit` cl100k tokens of text so it fits
// the embedding model's limit.
//
// This is the LEGACY path: it is used only when the embedder cannot trim for
// itself (i.e. it does not implement EmbedderTrimmer), such as a test stub. The
// production embedder counts with the model's own tokenizer instead, because
// cl100k alone is not the model's tokenizer and the difference is
// content-dependent.
//
// Two changes from the original implementation, both fixing the same incident:
//
//   - the margin is proportional (tokenizer.EmbeddingTokenLimit) instead of a
//     flat 10 tokens, which was 0.12% of an 8192-token window — an order of
//     magnitude smaller than the disagreement between two tokenizers;
//   - the fallback limit is the resolved window (declared value, then the
//     catalog's context_length, then a conservative default) rather than a
//     hard-coded 8192, which overshoots the window of every smaller model.
func truncateForEmbedding(text string, maxTokens int) string {
	declared := tokenizer.ResolveEmbeddingMaxTokens(maxTokens, 0)
	limit := tokenizer.EmbeddingTokenLimit(declared)
	return tokenizer.TrimContentToTokenLimit(text, limit)
}

func mergeEmbeddingVectors(titleVec, contentVec []float64, titleWeight float64) ([]float64, error) {
	if len(titleVec) == 0 || len(contentVec) == 0 {
		return nil, fmt.Errorf("empty embedding vector")
	}
	if len(titleVec) != len(contentVec) {
		return nil, fmt.Errorf("unexpected embedding dimensions")
	}
	merged := make([]float64, len(titleVec))
	for i := range titleVec {
		merged[i] = titleWeight*titleVec[i] + (1-titleWeight)*contentVec[i]
	}
	return merged, nil
}

func decodeTokenizerFromUpstream(inputs map[string]any) (schema.TokenizerFromUpstream, error) {
	var out schema.TokenizerFromUpstream
	if inputs == nil {
		return out, fmt.Errorf("tokenizer: inputs map is nil")
	}
	if err := out.DecodeInputs(inputs); err != nil {
		return out, fmt.Errorf("tokenizer: decode inputs: %w", err)
	}
	if err := out.Validate(); err != nil {
		return out, fmt.Errorf("tokenizer: input error: %w", err)
	}
	return out, nil
}

// chunksFromTokenizerUpstream takes ownership of the selected Chunks or JSONResult
// slice from a decoded input. It compacts that slice in place and clears its tail.
// Callers must use the returned slice for subsequent reads.
func chunksFromTokenizerUpstream(in schema.TokenizerFromUpstream) []schema.ChunkDoc {
	raw := schema.PickChunks(in.Chunks, in.JSONResult)
	// Keep only chunks that have retrievable content: a chunk is dropped only
	// when canonical text and both media-context fields are empty.
	// Context-bearing media chunks may intentionally have no display text, but
	// their surrounding prose is still searchable and must survive to the
	// tokenizer.
	filtered := raw[:0]
	for _, ck := range raw {
		if strings.TrimSpace(ck.Text) == "" &&
			strings.TrimSpace(ck.ContextAbove) == "" && strings.TrimSpace(ck.ContextBelow) == "" {
			continue
		}
		filtered = append(filtered, ck)
	}
	clear(raw[len(filtered):])
	return filtered
}

// declaredTitleTokens returns the tokens of the title a document declares about itself, when its
// header block carries one ("title: Pragyan Ojha", "name: Lesley Manyathela", "fullname: ...").
//
// Why it exists: a corpus whose files are named by id ("93372.md") otherwise leaves title_tks
// holding nothing but the id, while the retriever weights title_tks on a par with content_ltks -
// so the declared title is a ranking signal that costs nothing to index. Label words, the word
// "wikipedia", English stopwords and pure numbers are dropped: they are noise that would match
// unrelated queries once the field is weighted.
//
// Only the first non-empty chunk is inspected, because the header block (when present at all)
// belongs to the head of the document.
//
// The extraction is script-agnostic. A word that is not pure ASCII — Chinese, Japanese, Korean,
// Cyrillic, Arabic, Greek, Hebrew, Thai, or Latin carrying diacritics — is kept whole and handed
// to the analyzer downstream, which is what segments it. Splitting such a word here, on ASCII
// boundaries, is the older behaviour and it dissolved the whole title into nothing.
// Tokens that ARE pure ASCII keep the older treatment: englishStopwords are dropped (the
// tokenizer keeps function words such as "the", "for" and "and" as-is — verified via the ES
// _analyze API on title_tks and via tokenizer.Tokenize — so they have to be filtered here), and
// so are the label words and pure numbers. The stopword list stays English-only on purpose: a
// multilingual one would have to be invented, and getting a language wrong silently deletes real
// content words from that language's titles.
// This replaced an earlier length heuristic (keep only tokens >= 5 chars) which also removed real
// content words such as "icc", "cup", "john", "star", "bros".
var englishStopwords = map[string]bool{
	"a": true, "an": true, "and": true, "are": true, "as": true, "at": true, "be": true, "been": true,
	"but": true, "by": true, "d": true, "for": true, "from": true, "had": true, "has": true, "have": true,
	"he": true, "her": true, "him": true, "his": true, "i": true, "if": true, "in": true, "into": true,
	"is": true, "it": true, "its": true, "ll": true, "m": true, "me": true, "my": true, "no": true,
	"not": true, "of": true, "on": true, "or": true, "our": true, "re": true, "s": true, "she": true,
	"so": true, "t": true, "that": true, "the": true, "their": true, "them": true, "then": true,
	"there": true, "these": true, "they": true, "this": true, "to": true, "too": true, "up": true,
	"us": true, "ve": true, "was": true, "we": true, "were": true, "what": true, "when": true,
	"where": true, "which": true, "who": true, "will": true, "with": true, "y": true,
	"you": true, "your": true,
}

// asciiOnly reports whether s is made of ASCII bytes alone. A pure-ASCII string is the only thing
// ASCII decoding produces, so a byte scan decides it.
func asciiOnly(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// allDigits reports whether s is non-empty and made only of decimal digits, in any script.
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// trimWordEdges drops leading and trailing runes that are neither letters nor digits, so the
// punctuation a title tends to carry — 《三国演义》, «Война и мир», (1917), a trailing comma — does
// not reach the token stream.
func trimWordEdges(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

func declaredTitleTokens(chunks []schema.ChunkDoc) []string {
	const (
		headerLines = 20
		maxTokens   = 20
	)
	var values []string
	for i := range chunks {
		head := chunks[i].Text
		if head == "" {
			continue
		}
		lines := strings.Split(head, "\n")
		if len(lines) > headerLines {
			lines = lines[:headerLines]
		}
		for _, line := range lines {
			l := strings.ToLower(strings.TrimSpace(line))
			for _, key := range []string{"title:", "name:", "fullname:"} {
				if strings.HasPrefix(l, key) {
					values = append(values, l[len(key):])
				}
			}
		}
		break
	}
	if len(values) == 0 {
		return nil
	}
	skip := map[string]bool{"title": true, "name": true, "fullname": true, "wikipedia": true}
	seen := map[string]bool{}
	var out []string
	// keep records one accepted token and reports whether the cap is now reached.
	keep := func(token string) bool {
		if seen[token] {
			return false
		}
		seen[token] = true
		out = append(out, token)
		return len(out) >= maxTokens
	}
	for _, v := range values {
		// Split on whitespace, NOT on ASCII boundaries. A word in another script is a word, and
		// the analyzer downstream segments it (RAGFlow's tokenizer handles CJK); the
		// ASCII-boundary splitter dissolved such a word into fragments of length zero.
		for _, word := range strings.Fields(v) {
			word = trimWordEdges(word)
			if word == "" {
				continue
			}
			if !asciiOnly(word) {
				// Pure numbers stay out of the title channel whichever script writes them: the
				// corpus file stem is numeric, so a numeric title token matches every document.
				if !allDigits(word) && keep(word) {
					return out
				}
				continue
			}
			for _, w := range strings.FieldsFunc(word, func(r rune) bool {
				return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9')
			}) {
				// Pure numbers stay out (years, ids, and the corpus file stem are all numeric
				// noise for the title channel); everything else is kept unless it is an English
				// stopword, a label or a duplicate.
				if englishStopwords[w] || skip[w] || allDigits(w) {
					continue
				}
				if keep(w) {
					return out
				}
			}
		}
	}
	return out
}

// cleanTerms applies clean to every term and drops the ones that end up empty.
func cleanTerms(terms []string, clean func(string) string) []string {
	var out []string
	for _, term := range terms {
		if term = clean(term); term != "" {
			out = append(out, term)
		}
	}
	return out
}

// exportTerms is the single exit of the extracted terms: it writes them under
// their index field names, replacing whatever the chunk carried, and clears the
// pipeline-internal fields so only the index form leaves the Tokenizer.
func exportTerms(ck *schema.ChunkDoc) error {
	for _, f := range []struct {
		terms *[]string
		key   string
	}{
		{&ck.Questions, "question_kwd"},
		{&ck.Keywords, "important_kwd"},
	} {
		delete(ck.Extra, f.key)
		if len(*f.terms) > 0 {
			if err := ck.SetExtraValue(f.key, *f.terms); err != nil {
				return fmt.Errorf("%s marshal: %w", f.key, err)
			}
		}
		*f.terms = nil
	}
	return nil
}

// tokenizeChunks annotates each chunk with title_tks, content_ltks,
// and (when applicable) question_tks / important_tks / summary fields,
// matching the upstream tokenize_chunks() step.
//
// language selects the analyzer language (Snowball stemmer, or diacritics
// folding without stemming for Slovak/Czech), matching
// rag_tokenizer.tokenizer.set_language(language) call inside tokenize().
func tokenizeChunks(chunks []schema.ChunkDoc, titleStem string, language string) error {
	if len(chunks) == 0 {
		return nil
	}
	tok := tokenizer.New(language)
	titleTk, err := tok.Tokenize(titleStem)
	if err != nil {
		return fmt.Errorf("tokenizer: title tokenize: %w", err)
	}
	titleSmTk, err := tok.FineGrainedTokenize(titleTk)
	if err != nil {
		return fmt.Errorf("tokenizer: title fine-grain: %w", err)
	}
	for i := range chunks {
		ck := &chunks[i]
		ck.TitleTks = titleTk
		ck.TitleSmTks = titleSmTk

		if q := strings.Join(ck.Questions, "\n"); q != "" {
			qt, err := tok.Tokenize(q)
			if err != nil {
				return fmt.Errorf("tokenizer: question tokenize: %w", err)
			}
			if err = ck.SetExtraValue("question_tks", qt); err != nil {
				return fmt.Errorf("tokenizer: question tokens marshal: %w", err)
			}
		}
		if kw := strings.Join(ck.Keywords, ","); kw != "" {
			it, err := tok.Tokenize(kw)
			if err != nil {
				return fmt.Errorf("tokenizer: keyword tokenize: %w", err)
			}
			if err = ck.SetExtraValue("important_tks", it); err != nil {
				return fmt.Errorf("tokenizer: keyword tokens marshal: %w", err)
			}
		}
		// Keep Go: skip whitespace-only summaries so they don't shadow
		// the real Text. truthy check treats
		// "   " as present and blanks out content_ltks; Go is more sensible.
		if s := strings.TrimSpace(ck.Summary); s != "" {
			st, err := tok.Tokenize(s)
			if err != nil {
				return fmt.Errorf("tokenizer: summary tokenize: %w", err)
			}
			if st == "" {
				st = s
			}
			ck.ContentLtks = st
			smt, err := tok.FineGrainedTokenize(st)
			if err != nil {
				return fmt.Errorf("tokenizer: summary fine-grain: %w", err)
			}
			if smt == "" {
				smt = st
			}
			ck.ContentSmLtks = smt
		} else if t := schema.ContextualText(*ck); strings.TrimSpace(t) != "" {
			tt, err := tok.Tokenize(t)
			if err != nil {
				return fmt.Errorf("tokenizer: text tokenize: %w", err)
			}
			if tt == "" {
				tt = t
			}
			ck.ContentLtks = tt
			smt, err := tok.FineGrainedTokenize(tt)
			if err != nil {
				return fmt.Errorf("tokenizer: text fine-grain: %w", err)
			}
			if smt == "" {
				smt = tt
			}
			ck.ContentSmLtks = smt
		}
	}
	return nil
}

// concatFields concatenates the configured fields of a chunk into
// a single string. It concatenates `param.fields` (string or
// list-of-strings per chunk).
func concatFields(ck schema.ChunkDoc, fields []string) string {
	if len(fields) == 1 && fields[0] == "text" {
		return schema.ContextualText(ck)
	}
	var b strings.Builder
	for _, f := range fields {
		switch f {
		case "text":
			b.WriteString(schema.ContextualText(ck))
		case "questions":
			b.WriteString(strings.Join(ck.Questions, "\n"))
		case "keywords":
			b.WriteString(strings.Join(ck.Keywords, ","))
		case "summary":
			b.WriteString(ck.Summary)
		default:
			if s, ok := ck.GetExtraString(f); ok {
				b.WriteString(s)
				continue
			}
			if values, ok := ck.GetExtraStringSlice(f); ok {
				b.WriteString(strings.Join(values, "\n"))
			}
		}
	}
	return b.String()
}

// shouldHaveEmbedding reports whether this run needs embedding vectors.
func shouldHaveEmbedding(searchMethods []string, kbID string) bool {
	return slices.Contains(searchMethods, "embedding") && embeddingEnabledForRun(kbID)
}

// exportAndClearTokenizerChunks takes ownership of chunks and returns their index rows.
// It clears each chunk after export. Callers must discard the input even on error,
// since earlier chunks may already have been cleared.
func exportAndClearTokenizerChunks(
	chunks []schema.ChunkDoc,
	searchMethods, fields []string,
	kbID string,
	sink VectorSink,
) ([]map[string]any, error) {
	needFullText := slices.Contains(searchMethods, "full_text")
	needEmbedding := shouldHaveEmbedding(searchMethods, kbID)
	rows := make([]map[string]any, len(chunks))
	for i := range chunks {
		ck := &chunks[i]
		if needFullText && requiresFullTextTokens(*ck) {
			if strings.TrimSpace(ck.ContentLtks) == "" || strings.TrimSpace(ck.ContentSmLtks) == "" {
				return nil, fmt.Errorf("tokenizer: chunk[%d] missing full_text tokens", i)
			}
		}
		// Questions and keywords may be embedding inputs. Check before exportTerms moves them.
		wantVector := needEmbedding && requiresEmbeddingVector(*ck, fields)
		if err := exportTerms(ck); err != nil {
			return nil, fmt.Errorf("tokenizer: chunk[%d] terms: %w", i, err)
		}
		rows[i] = ck.ToMap()
		if wantVector && (sink == nil || !sink.Has(i)) && !hasEmbeddingVector(rows[i]) {
			return nil, fmt.Errorf("tokenizer: chunk[%d] missing embedding vector", i)
		}
		*ck = schema.ChunkDoc{}
	}
	return rows, nil
}

func requiresFullTextTokens(ck schema.ChunkDoc) bool {
	return strings.TrimSpace(ck.Summary) != "" || strings.TrimSpace(schema.ContextualText(ck)) != ""
}

// requiresEmbeddingVector uses the same cleaning as the embed path
// (cleanEmbedText): a chunk whose cleaned text is empty was skipped from the
// embedding batch and therefore legitimately carries no vector.
func requiresEmbeddingVector(ck schema.ChunkDoc, fields []string) bool {
	return cleanEmbedText(concatFields(ck, fields)) != ""
}

func hasEmbeddingVector(row map[string]any) bool {
	for key, value := range row {
		if vec, ok := value.([]float64); ok && len(vec) > 0 && common.IsVectorColumn(key) {
			return true
		}
	}
	return false
}

func getStringOr(m map[string]any, key, def string) string {
	if v, ok := m[key].(string); ok && v != "" {
		return v
	}
	return def
}

// cloneInputs returns a shallow copy of m with room for one extra key.
// Used to inject the Globals-resolved `name` into the decode input without
// mutating the caller's input snapshot.
func cloneInputs(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	cp := make(map[string]any, len(m)+1)
	for k, v := range m {
		cp[k] = v
	}
	return cp
}

func intPtr(v int) *int { return &v }

// init registers Tokenizer under CategoryIngestion (plan §4
// Phase 2.4). The metadata drives Phase 4's GET /api/v1/components
// listing.
func init() {
	c := &TokenizerComponent{}
	runtime.MustRegister(ComponentNameTokenizer, runtime.CategoryIngestion,
		func(_ string, params map[string]any) (runtime.Component, error) {
			return NewTokenizerComponent(params)
		},
		runtime.Metadata{
			Version: "1.0.0",
			Inputs:  c.Inputs(),
			Outputs: c.Outputs(),
		})
}
