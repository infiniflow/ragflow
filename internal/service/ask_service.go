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

package service

import (
	"context"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/compliance"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/rag/prompts"

	"go.uber.org/zap"
)

// Defaults for the Ask pipeline.
const (
	DefaultAskPage                   = 1
	DefaultAskPageSize               = 12
	DefaultAskRerankCandidatesCount  = 100
	DefaultAskTopK                   = 1024
	DefaultAskSimilarityThreshold    = 0.1
	DefaultAskVectorSimilarityWeight = 0.3
	DefaultAskTokenBudget            = 4096
	DefaultAskStreamMinTokens        = 16
	// DefaultAskTemperature and DefaultAskTopP are the default LLM settings.
	DefaultAskTemperature = 0.1
	DefaultAskTopP        = 0.3
)

// AskDeltaKind classifies a streaming event emitted by AskService.
type AskDeltaKind int

const (
	AskDeltaAnswer AskDeltaKind = iota // visible answer text delta
	AskDeltaMarker                     // <think> or </think> boundary
	AskDeltaError                      // non-fatal error message / early stop
	AskDeltaFinal                      // final event with references
)

// AskDelta is a single streaming event from AskService.Stream.
type AskDelta struct {
	Kind    AskDeltaKind
	Value   string
	Message string
	Refs    interface{} // populated on AskDeltaFinal: {chunks, doc_aggs}
}

// AskStreamOptions carries optional retrieval settings supplied by saved
// search_config. Zero values keep the same defaults as Stream.
type AskStreamOptions struct {
	SearchID               string
	DocIDs                 []string
	TopK                   *int
	RerankCandidatesCount  *int
	CrossLanguages         []string
	Filter                 map[string]interface{}
	TenantRerankID         *string
	RerankID               *string
	Keyword                *bool
	SimilarityThreshold    *float64
	VectorSimilarityWeight *float64
	Temperature            *float64
	TopP                   *float64
}

// Retriever abstracts chunk retrieval for AskService.
type Retriever interface {
	RetrievalTest(ctx context.Context, req *RetrievalTestRequest) (*RetrievalTestResponse, error)
}

// StreamingLLM abstracts streaming chat for AskService. The first channel
// carries answer deltas; the second delivers the driver error when the stream
// terminates abnormally (nil when it completes cleanly). The trailing error is
// non-nil only for synchronous setup failures.
type StreamingLLM interface {
	ChatStream(ctx context.Context, messages []modelModule.Message, config *modelModule.ChatConfig) (<-chan string, <-chan error, error)
}

// llmErrorMessage converts a raw LLM driver error into a user-facing message,
// appending an API-Key hint when the provider rejects the credentials.
func llmErrorMessage(err error) string {
	if err == nil {
		return "LLM call failed"
	}
	msg := err.Error()
	if strings.Contains(msg, "invalid key") || strings.Contains(msg, "invalid api") {
		return msg + " Please set LLM API-Key in 'User Setting -> Model Providers -> API-Key'"
	}
	return msg
}

// AskService performs retrieval-augmented Q&A with streaming output.
// Embedder may be nil; if nil, citation insertion is skipped.
type AskService struct {
	retriever       Retriever
	embedder        Embedder
	tokenBudget     int
	minStreamTokens int
}

// NewAskService creates an AskService.
func NewAskService(retriever Retriever, embedder Embedder, tokenBudget, minStreamTokens int) *AskService {
	if tokenBudget <= 0 {
		tokenBudget = DefaultAskTokenBudget
	}
	if minStreamTokens <= 0 {
		minStreamTokens = DefaultAskStreamMinTokens
	}
	return &AskService{
		retriever:       retriever,
		embedder:        embedder,
		tokenBudget:     tokenBudget,
		minStreamTokens: minStreamTokens,
	}
}

// Stream runs the full ask pipeline.  llm must not be nil.  The returned
// channel is closed when the pipeline completes or ctx is cancelled.
func (s *AskService) Stream(ctx context.Context, llm StreamingLLM, question string, kbIDs []string) <-chan AskDelta {
	return s.StreamWithOptions(ctx, llm, question, kbIDs, AskStreamOptions{})
}

// StreamWithOptions runs Stream while allowing callers such as saved Search
// apps to pass search_config retrieval options through to RetrievalTest.
func (s *AskService) StreamWithOptions(ctx context.Context, llm StreamingLLM, question string, datasetIDs []string, opts AskStreamOptions) <-chan AskDelta {
	out := make(chan AskDelta, 32)
	ctx, err := compliance.WithOutputFilter(ctx)
	if err != nil {
		out <- AskDelta{Kind: AskDeltaError, Value: err.Error()}
		close(out)
		return logSearchCompletion(ctx, opts.SearchID, question, out)
	}
	go func() {
		defer close(out)
		s.run(ctx, llm, question, datasetIDs, opts, out)
	}()
	return logSearchCompletion(ctx, opts.SearchID, question, filterAskOutput(ctx, out))
}

func (s *AskService) run(ctx context.Context, llm StreamingLLM, question string, datasetIDs []string, opts AskStreamOptions, out chan<- AskDelta) {
	if err := compliance.ValidateQuestion(ctx, question); err != nil {
		s.sendOrCancel(out, AskDelta{Kind: AskDeltaFinal, Message: err.Error(), Refs: map[string]interface{}{"chunks": []map[string]interface{}{}, "doc_aggs": []map[string]interface{}{}}}, ctx)
		return
	}
	// Phase 1: Retrieval.
	topK := DefaultAskTopK
	if opts.TopK != nil {
		topK = *opts.TopK
	}
	similarityThreshold := DefaultAskSimilarityThreshold
	if opts.SimilarityThreshold != nil {
		similarityThreshold = *opts.SimilarityThreshold
	}
	vectorSimilarityWeight := DefaultAskVectorSimilarityWeight
	if opts.VectorSimilarityWeight != nil {
		vectorSimilarityWeight = *opts.VectorSimilarityWeight
	}
	rerankCandidatesCount := DefaultAskRerankCandidatesCount
	if opts.RerankCandidatesCount != nil {
		rerankCandidatesCount = *opts.RerankCandidatesCount
	}

	req := &RetrievalTestRequest{
		Datasets:               common.StringSlice(datasetIDs),
		Question:               question,
		DocIDs:                 opts.DocIDs,
		TopK:                   ptrInt(topK),
		RerankCandidatesCount:  ptrInt(rerankCandidatesCount),
		CrossLanguages:         opts.CrossLanguages,
		Filter:                 opts.Filter,
		TenantRerankID:         opts.TenantRerankID,
		RerankID:               opts.RerankID,
		Keyword:                opts.Keyword,
		SimilarityThreshold:    ptrFloat64(similarityThreshold),
		VectorSimilarityWeight: ptrFloat64(vectorSimilarityWeight),
	}
	if opts.SearchID != "" {
		req.SearchID = &opts.SearchID
	}
	page := DefaultAskPage
	ps := DefaultAskPageSize
	req.Page = &page
	req.Size = &ps

	result, err := s.retriever.RetrievalTest(ctx, req)
	if err != nil {
		common.Warn("AskService retrieval failed", zap.Error(err))
		s.sendOrCancel(out, AskDelta{Kind: AskDeltaError, Value: "retrieval failed"}, ctx)
		return
	}
	if result == nil || len(result.Chunks) == 0 {
		s.sendOrCancel(out, AskDelta{Kind: AskDeltaError, Value: "Sorry, no relevant information provided."}, ctx)
		return
	}

	chunks := NewSourcedChunks(result.Chunks)

	// Phase 2: Build system prompt.
	knowledge := KbPrompt(chunks, s.tokenBudget)
	prompt, err := (prompts.EmbeddedPromptLoader{}).Load("ask_summary")
	if err != nil {
		common.Warn("AskService failed to load prompt", zap.Error(err))
		s.sendOrCancel(out, AskDelta{Kind: AskDeltaError, Value: "prompt configuration error"}, ctx)
		return
	}
	sysPrompt := RenderPrompt(prompt, map[string]interface{}{"knowledge": knowledge})

	messages := []modelModule.Message{
		{Role: "system", Content: sysPrompt},
		{Role: "user", Content: question},
	}
	// Thinking is disabled: summarization does not need reasoning. With
	// thinking enabled, the reasoning (which drafts the summary) streams
	// first, then collapses into a hidden think block, and the provider may
	// emit only a fragment as the visible answer once the reasoning has
	// consumed the output budget.
	genConf := &modelModule.ChatConfig{Temperature: ptrFloat64(DefaultAskTemperature), Thinking: ptrBool(false)}
	if opts.Temperature != nil {
		genConf.Temperature = opts.Temperature
	}
	if opts.TopP != nil {
		genConf.TopP = opts.TopP
	}

	ch, llmErrs, err := llm.ChatStream(ctx, messages, genConf)
	if err != nil {
		common.Warn("AskService LLM stream failed", zap.Error(err))
		s.sendOrCancel(out, AskDelta{Kind: AskDeltaError, Value: llmErrorMessage(err)}, ctx)
		return
	}

	// Phase 3: Stream LLM output with think-tag processing.
	var visible string
	inThink, sawMarker := false, false
	for delta := range StreamThinkTagDelta(ctx, ch, s.minStreamTokens) {
		switch delta.Kind {
		case ThinkDeltaMarker:
			if delta.Value == thinkClose && !sawMarker {
				// The model omitted <think>, so the text so far was reasoning.
				visible = ""
			}
			sawMarker = true
			inThink = delta.Value == thinkOpen
			s.sendOrCancel(out, AskDelta{Kind: AskDeltaMarker, Value: delta.Value}, ctx)
		case ThinkDeltaText:
			if !inThink {
				visible += delta.Value
			}
			s.sendOrCancel(out, AskDelta{Kind: AskDeltaAnswer, Value: delta.Value}, ctx)
		}
	}

	// Surface the real driver error (e.g. a provider 400/401) instead of a
	// generic message when the stream terminated abnormally.
	var llmErr error
	select {
	case llmErr = <-llmErrs:
	case <-ctx.Done():
		return
	}
	if llmErr != nil {
		common.Warn("AskService LLM stream failed", zap.Error(llmErr))
		s.sendOrCancel(out, AskDelta{Kind: AskDeltaError, Value: llmErrorMessage(llmErr)}, ctx)
		return
	}

	// Phase 4: Finalize — citation insertion + reference formatting.
	if strings.TrimSpace(visible) == "" {
		common.Warn("AskService LLM stream completed without visible answer")
		s.sendOrCancel(out, AskDelta{Kind: AskDeltaError, Value: "LLM call failed"}, ctx)
		return
	}
	chunkRefs := ChunksFormat(chunks)

	// Attempt citation insertion if embedder is available.
	chunkVectors := ExtractChunkVectors(result.Chunks)
	if len(chunkVectors) > 0 && s.embedder != nil {
		if decorated, cited := InsertCitations(ctx, visible, chunks, s.embedder, chunkVectors); len(cited) > 0 {
			visible = decorated
		}
	}

	refs := map[string]interface{}{
		"chunks":   chunkRefs,
		"doc_aggs": result.DocAggs,
	}
	s.sendOrCancel(out, AskDelta{Kind: AskDeltaFinal, Value: visible, Message: "success", Refs: refs}, ctx)
}

func (s *AskService) sendOrCancel(out chan<- AskDelta, d AskDelta, ctx context.Context) {
	select {
	case out <- d:
	case <-ctx.Done():
	}
}

// ExtractChunkVectors extracts float64 vectors from retrieval result chunks.
// Returns nil for chunks that have no, empty, or all-zero vectors.
func ExtractChunkVectors(chunks []map[string]interface{}) [][]float64 {
	if len(chunks) == 0 {
		return nil
	}
	out := make([][]float64, 0, len(chunks))
	for _, ck := range chunks {
		v := toFloat64Slice(ck["vector"])
		if len(v) == 0 || common.IsZeroVector(v) {
			out = append(out, nil)
		} else {
			out = append(out, v)
		}
	}
	return out
}

func toFloat64Slice(v interface{}) []float64 {
	switch val := v.(type) {
	case []float64:
		out := make([]float64, len(val))
		copy(out, val)
		return out
	case []interface{}:
		out := make([]float64, len(val))
		for i, x := range val {
			if f, ok := x.(float64); ok {
				out[i] = f
			} else {
				return nil
			}
		}
		return out
	default:
		return nil
	}
}

func ptrInt(v int) *int             { return &v }
func ptrFloat64(v float64) *float64 { return &v }
func ptrBool(v bool) *bool          { return &v }
