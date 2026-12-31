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

// The Tokenizer computes full-text tokens and embeds chunks in provider-sized
// batches. Document indexing can defer title weighting until the index write.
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

// EmbeddingResult carries one vector and its model-reported token usage.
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

// DefaultMemoryEmbedderResolver is the production embedder resolver for memory
// pipelines. A memory has its own embedding model, exactly like a knowledgebase,
// but no kb_id: the Tokenizer hands it the memory id instead. Same contract and
// wiring point as DefaultEmbedderResolver.
var DefaultMemoryEmbedderResolver EmbedderResolver

// DefaultEmbedderResolver is the production embedder resolver. It is nil in
// this leaf package — which must not import internal/service (see the
// EMBEDDING MODEL RESOLUTION note above) — and is injected by the composition
// root: the ingestion task package wires a resolver backed by the model
// provider in its init(). NewTokenizerComponent falls back to this resolver
// when no explicit (test-only) resolver is supplied.
var DefaultEmbedderResolver EmbedderResolver

// TokenizerComponent computes full-text tokens, embeddings and token usage.
// A terminal document run can defer vector materialization to the index writer.
// Other consumers receive the q_<dimension>_vec fields directly.
type TokenizerComponent struct {
	param    schema.TokenizerParam
	resolver EmbedderResolver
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

// Invoke skips empty embedding inputs while preserving their full-text fields.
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
		delete(ck.Fields, "question_tks")
		delete(ck.Fields, "important_tks")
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

	// Embedding requires an embedding-model owner: it is the knowledgebase for a
	// document pipeline and the memory for a memory pipeline, which has no kb_id
	// at all. A canvas-debug (dry-run) run has neither, so embedding is skipped
	// there — debug only exercises parse+chunk and must stay side-effect free.
	memoryID := globals.GlobalOrInput(ctx, inputs, "memory_id", "")
	embedTargetID, embedTargetIsMemory := kbID, false
	if embedTargetID == "" && strings.TrimSpace(memoryID) != "" {
		embedTargetID, embedTargetIsMemory = strings.TrimSpace(memoryID), true
	}

	if shouldHaveEmbedding(c.param.SearchMethod, embedTargetID) {
		embedded, tokenCount, err := c.embedChunks(ctx, tenantID, embedTargetID, embedTargetIsMemory, name, chunks, chunkcache.Client())
		if err != nil {
			return nil, err
		}
		chunks = embedded
		out["embedding_token_consumption"] = tokenCount
	}
	// Upstream's exportAndClearTokenizerChunks validates and exports in one pass;
	// it decides embeddability on the owner it is given, so it takes the resolved
	// target — the knowledgebase for a document pipeline, the memory for a memory
	// pipeline, which has no kb_id at all.
	rows, err := exportAndClearTokenizerChunks(chunks, c.param.SearchMethod, c.param.Fields, embedTargetID, indexEmbeddings(ctx))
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

func (c *TokenizerComponent) embedChunks(ctx context.Context, tenantID, targetID string, targetIsMemory bool, name string, chunks []schema.ChunkDoc, store chunkcache.Store) ([]schema.ChunkDoc, int, error) {
	if len(chunks) == 0 {
		return chunks, 0, nil
	}
	// An explicit (test-only) resolver wins; production wiring leaves it nil
	// and falls back to the injected resolver for the target family.
	resolver := c.resolver
	if resolver == nil {
		if targetIsMemory {
			resolver = DefaultMemoryEmbedderResolver
		} else {
			resolver = DefaultEmbedderResolver
		}
	}
	if resolver == nil {
		return nil, 0, fmt.Errorf("tokenizer: embedding requested but no embedder resolver configured")
	}
	embedder, embdID, err := resolver(ctx, tenantID, targetID)
	if err != nil {
		return nil, 0, fmt.Errorf("tokenizer: resolve embedder: %w", err)
	}
	if embedder == nil {
		return nil, 0, fmt.Errorf("tokenizer: embedding requested but encoder resolution returned nil")
	}

	refs := indexEmbeddings(ctx)
	run := chunkEmbeddingRun{embedder: embedder, chunks: chunks, store: store, refs: refs, weight: c.param.FilenameEmbdWeight}
	total := uint32(len(chunks))
	var counter *progress.Counter
	var batchSize, tokenCount, fieldsResolvedNoText, emptyAfterTrim int
	// Cache probes are independent of the model's input limit. Pack misses
	// across probes to keep provider requests full on partially cached runs.
	const probeSize = 32
	inputs := make([]embeddingInput, 0, probeSize)
	var pending []embeddingInput
	for next := 0; next < len(chunks); {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		inputs = inputs[:0]
		for next < len(chunks) && len(inputs) < probeSize {
			i := next
			next++
			raw := concatFields(chunks[i], c.param.Fields)
			if raw == "" {
				fieldsResolvedNoText++
			} else if text := cleanEmbedText(raw); text != "" {
				inputs = append(inputs, embeddingInput{index: i, text: text})
			}
		}
		if len(inputs) == 0 && len(pending) == 0 {
			break
		}
		// Skip the title request entirely when no chunk needs a vector.
		if counter == nil {
			batchSize = embedder.BatchSize()
			if batchSize <= 0 {
				return nil, 0, fmt.Errorf("tokenizer: embedder reported non-positive batch size %d", batchSize)
			}
			tokenCount, err = run.initTitle(ctx, name)
			if err != nil {
				return nil, 0, err
			}
			counter = progress.NewCounter(ctx, progress.UnitChunkEmbed, total, progress.Window{Span: 1})
			pending = make([]embeddingInput, 0, min(batchSize, len(chunks))+probeSize)
			if refs != nil {
				refs.inputs = make([]embeddingInput, len(chunks))
				refs.embedder, refs.batchSize = embedder, batchSize
				refs.title, refs.weight = run.title, run.weight
			}
		}
		// Previous model calls can adjust the limit for this window.
		for i := range inputs {
			input := &inputs[i]
			trimmed := trimForEmbedding(embedder, input.text)
			if strings.TrimSpace(trimmed) == "" {
				emptyAfterTrim++
			} else {
				input.text = trimmed
			}
			if refs != nil || store != nil {
				input.key = chunkcache.Key("emb:v2", embdID, chunks[input.index].ID, input.text)
			}
			if refs != nil && input.key != "" {
				refs.inputs[input.index] = *input
			}
		}
		misses, err := run.lookup(ctx, embdID, inputs)
		if err != nil {
			return nil, 0, err
		}
		pending = append(pending, misses...)
		// Skipped rows and cache hits are complete. Only model inputs remain.
		completed := uint32(next - len(pending))
		processed := 0
		for batch := range slices.Chunk(pending, batchSize) {
			if len(batch) < batchSize && next < len(chunks) {
				break
			}
			tokens, err := run.encode(ctx, batch)
			if err != nil {
				return nil, 0, err
			}
			tokenCount += tokens
			completed += uint32(len(batch))
			counter.Report(completed, total)
			processed += len(batch)
		}
		pending = slices.Delete(pending, 0, processed)
		if processed == 0 {
			counter.Report(completed, total)
		}
	}
	if fieldsResolvedNoText > 0 {
		common.Warn("Tokenizer: configured fields produced no text for some chunks; they were skipped",
			zap.Strings("fields", c.param.Fields), zap.Int("chunks", fieldsResolvedNoText), zap.Int("total_chunks", len(chunks)))
	}
	if emptyAfterTrim > 0 {
		common.Warn("Tokenizer: embedder returned no text after trimming; embedded the untrimmed text instead",
			zap.Int("chunks", emptyAfterTrim), zap.Int("total_chunks", len(chunks)))
	}
	if counter != nil {
		counter.Finish()
	}
	return chunks, tokenCount, nil
}

type embeddingInput struct {
	index int
	text  string
	key   string
}

type chunkEmbeddingRun struct {
	embedder Embedder
	chunks   []schema.ChunkDoc
	store    chunkcache.Store
	refs     *IndexEmbeddings
	title    []float64
	weight   float64
}

func (r *chunkEmbeddingRun) initTitle(ctx context.Context, name string) (int, error) {
	if strings.TrimSpace(name) == "" {
		common.Warn("Tokenizer: empty name provided from upstream, embedding will skip title weighting")
		return 0, nil
	}
	if r.weight == 0 {
		return 0, nil
	}
	// Only the blank check trims whitespace. Encode the original title.
	finish := runtime.TrackIO(ctx, "Tokenizer", "Embedding title", "chunks=1")
	results, err := r.embedder.Encode(ctx, []string{name})
	finish()
	if err != nil {
		return 0, fmt.Errorf("tokenizer: encode title: %w", err)
	}
	if len(results) != 1 {
		return 0, fmt.Errorf("tokenizer: encode title returned %d vectors for 1 chunk", len(results))
	}
	r.title = results[0].Vector
	if err := validateEmbedding(r.title); err != nil {
		return 0, fmt.Errorf("tokenizer: merge vectors: %w", err)
	}
	return results[0].TokenCount, nil
}

// lookup compacts this window in place, checking chunkcache and valid
// compiler-precomputed vectors and returning only inputs for the model.
func (r *chunkEmbeddingRun) lookup(ctx context.Context, embdID string, inputs []embeddingInput) ([]embeddingInput, error) {
	var (
		misses []embeddingInput
		err    error
	)
	if r.refs != nil {
		misses, err = r.refs.probe(ctx, inputs)
		if err != nil {
			return nil, err
		}
	} else {
		misses, err = r.lookupCache(ctx, inputs)
		if err != nil {
			return nil, err
		}
	}
	return r.reusePrecomputed(ctx, embdID, misses)
}

func (r *chunkEmbeddingRun) lookupCache(ctx context.Context, inputs []embeddingInput) ([]embeddingInput, error) {
	misses := inputs[:0]
	for _, input := range inputs {
		raw, hit := chunkcache.Get(ctx, r.store, input.key)
		if !hit {
			misses = append(misses, input)
			continue
		}
		vector, err := decodeEmbedding(raw, len(r.title))
		if err != nil {
			misses = append(misses, input)
			continue
		}
		if err := attachEmbedding(&r.chunks[input.index], vector, r.title, r.weight); err != nil {
			return nil, err
		}
	}
	return misses, nil
}

func encodeEmbeddingBatch(ctx context.Context, embedder Embedder, inputs []embeddingInput, title []float64) ([]EmbeddingResult, int, error) {
	texts := make([]string, len(inputs))
	for i, input := range inputs {
		texts[i] = input.text
	}
	finish := runtime.TrackIO(ctx, "Tokenizer", "Embedding chunks", fmt.Sprintf("chunks=%d", len(texts)))
	results, err := embedder.Encode(ctx, texts)
	finish()
	if err != nil {
		return nil, 0, fmt.Errorf("tokenizer: encode: %w", err)
	}
	if len(results) != len(inputs) {
		return nil, 0, fmt.Errorf("tokenizer: encode returned %d vectors for %d chunks", len(results), len(inputs))
	}
	tokens := 0
	for _, result := range results {
		if err := validateEmbedding(result.Vector); err != nil {
			return nil, 0, fmt.Errorf("tokenizer: %w", err)
		}
		if title != nil && len(title) != len(result.Vector) {
			return nil, 0, fmt.Errorf("tokenizer: merge vectors: unexpected embedding dimensions")
		}
		tokens += result.TokenCount
	}
	return results, tokens, nil
}

func (r *chunkEmbeddingRun) encode(ctx context.Context, inputs []embeddingInput) (int, error) {
	results, tokens, err := encodeEmbeddingBatch(ctx, r.embedder, inputs, r.title)
	if err != nil {
		return 0, err
	}
	if r.refs != nil {
		if err := r.refs.save(ctx, inputs, results); err != nil {
			return 0, err
		}
	}
	for j, input := range inputs {
		if r.refs.has(input.index) {
			continue
		}
		vector := results[j].Vector
		if input.key != "" {
			chunkcache.Set(ctx, r.store, input.key, string(encodeEmbedding(vector)))
		}
		if err := attachEmbedding(&r.chunks[input.index], vector, r.title, r.weight); err != nil {
			return 0, err
		}
	}
	return tokens, nil
}

// reusePrecomputed consumes valid compiler-provided content vectors from
// cache misses before they are queued for the model, preserving batch packing
// and deferred-indexing memory bounds.
func (r *chunkEmbeddingRun) reusePrecomputed(ctx context.Context, embdID string, misses []embeddingInput) ([]embeddingInput, error) {
	remaining := misses[:0]
	var deferredInputs []embeddingInput
	var deferredResults []EmbeddingResult
	for _, input := range misses {
		vec, ok := precomputedContentVector(r.chunks[input.index], embdID, input.text)
		if !ok || (r.title != nil && len(vec) != len(r.title)) {
			if r.refs.has(input.index) {
				clearVectorFields(&r.chunks[input.index])
			}
			remaining = append(remaining, input)
			continue
		}
		if r.refs.has(input.index) {
			deferredInputs = append(deferredInputs, input)
			deferredResults = append(deferredResults, EmbeddingResult{Vector: vec})
			clearVectorFields(&r.chunks[input.index])
			continue
		}
		if input.key != "" {
			chunkcache.Set(ctx, r.store, input.key, string(encodeEmbedding(vec)))
		}
		if err := attachEmbedding(&r.chunks[input.index], vec, r.title, r.weight); err != nil {
			return nil, err
		}
	}
	if len(deferredInputs) > 0 {
		if err := r.refs.save(ctx, deferredInputs, deferredResults); err != nil {
			return nil, err
		}
	}
	return remaining, nil
}

func clearVectorFields(chunk *schema.ChunkDoc) {
	for key := range chunk.Fields {
		if common.IsVectorColumn(key) {
			delete(chunk.Fields, key)
		}
	}
}

func attachEmbedding(chunk *schema.ChunkDoc, vector, title []float64, weight float64) error {
	if title != nil {
		var err error
		vector, err = mergeEmbeddingVectors(title, vector, weight)
		if err != nil {
			return fmt.Errorf("tokenizer: merge vectors: %w", err)
		}
	}
	clearVectorFields(chunk)
	chunk.SetField(common.VectorColumnName(len(vector)), vector)
	return nil
}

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
	merged := slices.Clone(contentVec)
	if err := weightEmbedding(merged, titleVec, titleWeight); err != nil {
		return nil, err
	}
	return merged, nil
}

func weightEmbedding(content, title []float64, weight float64) error {
	if len(title) == 0 || len(content) == 0 {
		return fmt.Errorf("empty embedding vector")
	}
	if len(title) != len(content) {
		return fmt.Errorf("unexpected embedding dimensions")
	}
	for i := range title {
		content[i] = weight*title[i] + (1-weight)*content[i]
	}
	return nil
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
func exportTerms(ck *schema.ChunkDoc) {
	for _, f := range []struct {
		terms *[]string
		key   string
	}{
		{&ck.Questions, "question_kwd"},
		{&ck.Keywords, "important_kwd"},
	} {
		delete(ck.Fields, f.key)
		if len(*f.terms) > 0 {
			ck.SetField(f.key, *f.terms)
		}
		*f.terms = nil
	}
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
			ck.SetField("question_tks", qt)
		}
		if kw := strings.Join(ck.Keywords, ","); kw != "" {
			it, err := tok.Tokenize(kw)
			if err != nil {
				return fmt.Errorf("tokenizer: keyword tokenize: %w", err)
			}
			ck.SetField("important_tks", it)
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
			bodyTok := tok
			if lang, ok := ck.StringField(schema.BodyLanguageKey); ok {
				bodyTok = tokenizer.New(lang)
			}
			tt, err := bodyTok.Tokenize(t)
			if err != nil {
				return fmt.Errorf("tokenizer: text tokenize: %w", err)
			}
			if tt == "" {
				tt = t
			}
			ck.ContentLtks = tt
			smt, err := bodyTok.FineGrainedTokenize(tt)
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
			if s, ok := ck.StringField(f); ok {
				b.WriteString(s)
				continue
			}
			if values, ok := ck.StringsField(f); ok {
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
func exportAndClearTokenizerChunks(chunks []schema.ChunkDoc, searchMethods, fields []string, kbID string, refs *IndexEmbeddings) ([]map[string]any, error) {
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
		deferred := refs.has(i)
		wantVector := needEmbedding && !deferred && (hasEmbeddingVector(ck.Fields) || requiresEmbeddingVector(*ck, fields))
		exportTerms(ck)
		schema.StripChunkDocPrecomputedVectorProvenance(ck)
		rows[i] = ck.ToMap()
		if deferred {
			// The batch loader supplies the vector computed from the current fields.
			for field := range rows[i] {
				if common.IsVectorColumn(field) {
					delete(rows[i], field)
				}
			}
		} else if wantVector && !hasEmbeddingVector(rows[i]) {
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

// precomputedContentVector returns a chunk's pre-computed content vector only
// when its transient provenance proves the exact same embedding model and exact
// post-cleaning, post-trimming input text produced it. Any missing provenance,
// model/text mismatch, non-finite element, or ambiguous vector column fails
// closed so Tokenizer falls back to encoding normally.
func precomputedContentVector(ck schema.ChunkDoc, embdID, trunc string) ([]float64, bool) {
	trimmedEmbdID := strings.TrimSpace(embdID)
	if trimmedEmbdID == "" || strings.HasPrefix(trimmedEmbdID, common.GroupModelRefPrefix) || trunc == "" || len(ck.Fields) == 0 {
		return nil, false
	}
	provModel, okM := ck.StringField(schema.PrecomputedVectorModelKey)
	provText, okT := ck.StringField(schema.PrecomputedVectorTextKey)
	if !okM || !okT || strings.TrimSpace(provModel) != trimmedEmbdID || provText != trunc {
		return nil, false
	}
	foundKey, rawVec, ok := singleVectorField(ck.Fields)
	if !ok {
		return nil, false
	}
	vec, ok := decodePrecomputedVector(rawVec)
	if !ok || common.VectorColumnName(len(vec)) != foundKey || validateEmbedding(vec) != nil {
		return nil, false
	}
	return vec, true
}

func singleVectorField(fields map[string]any) (string, any, bool) {
	var foundKey string
	var rawVec any
	for key, raw := range fields {
		if !common.IsVectorColumn(key) {
			continue
		}
		if foundKey != "" {
			return "", nil, false
		}
		foundKey = key
		rawVec = raw
	}
	return foundKey, rawVec, foundKey != ""
}

func decodePrecomputedVector(raw any) ([]float64, bool) {
	switch v := raw.(type) {
	case []float64:
		if len(v) == 0 {
			return nil, false
		}
		return slices.Clone(v), true
	case []float32:
		if len(v) == 0 {
			return nil, false
		}
		out := make([]float64, len(v))
		for i, x := range v {
			out[i] = float64(x)
		}
		return out, true
	case []any:
		return decodeAnyFloatSlice(v)
	case json.RawMessage:
		var out []float64
		if err := json.Unmarshal(v, &out); err != nil || len(out) == 0 {
			return nil, false
		}
		return out, true
	default:
		return nil, false
	}
}

func decodeAnyFloatSlice(v []any) ([]float64, bool) {
	if len(v) == 0 {
		return nil, false
	}
	out := make([]float64, len(v))
	for i, item := range v {
		switch n := item.(type) {
		case float64:
			out[i] = n
		case float32:
			out[i] = float64(n)
		case json.Number:
			f, err := n.Float64()
			if err != nil {
				return nil, false
			}
			out[i] = f
		default:
			return nil, false
		}
	}
	return out, true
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

// init registers Tokenizer under CategoryIngestion. The metadata drives the
// GET /api/v1/components listing.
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
