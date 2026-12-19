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
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/tokenizer"
)

// fakeChat records the last request and returns scripted responses.
type fakeChat struct {
	calls   int
	lastReq common.ChatRequest
	// responses[i] is returned on the i-th call; nil entry means an error.
	responses []*common.ChatResponse
	errs      []error
}

func (f *fakeChat) Chat(_ context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	f.lastReq = req
	i := f.calls
	f.calls++
	if i < len(f.errs) && f.errs[i] != nil {
		return nil, f.errs[i]
	}
	if i < len(f.responses) {
		return f.responses[i], nil
	}
	return &common.ChatResponse{Content: "ok"}, nil
}

func depsWithChat(c common.ChatInvoker) common.Deps {
	return common.Deps{Chat: c, Embed: nil, TenantID: "t"}
}

func TestSummarizeTextsStripsThinkPreamble(t *testing.T) {
	f := &fakeChat{responses: []*common.ChatResponse{{Content: "<think>let me think...\n\n</think>Final summary title\nbody"}}}
	got, err := summarizeTexts(context.Background(), depsWithChat(f), "llm", "sys", "user", 512)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if strings.Contains(got, "<think>") || strings.Contains(got, "</think>") {
		t.Fatalf("think preamble not stripped: %q", got)
	}
	if !strings.Contains(got, "Final summary title") {
		t.Fatalf("body lost: %q", got)
	}
}

func TestSummarizeTextsStripsVendorThinkCloseFallback(t *testing.T) {
	// The </think:6124c78e> fallback only runs when no standard </think>
	// is present (else-if semantics). Both forms strip the preamble.
	tests := []struct {
		name    string
		content string
	}{
		{"vendor_close", "<think:6124c78e>reasoning</think:6124c78e>Vendor summary"},
		{"standard_close", "<think>reasoning</think>Standard summary"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeChat{responses: []*common.ChatResponse{{Content: tt.content}}}
			got, err := summarizeTexts(context.Background(), depsWithChat(f), "llm", "sys", "user", 512)
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if strings.Contains(got, "</think") {
				t.Fatalf("think close tag not stripped: %q", got)
			}
		})
	}
}

func TestSummarizeTextsStripsTruncationMarker(t *testing.T) {
	marker := strings.Repeat("·", 6) + "\n由于长度的原因，回答被截断了，要继续吗？"
	f := &fakeChat{responses: []*common.ChatResponse{{Content: "title\nbody " + marker}}}
	got, err := summarizeTexts(context.Background(), depsWithChat(f), "llm", "sys", "user", 512)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if strings.Contains(got, "回答被截断了") {
		t.Fatalf("truncation marker not stripped: %q", got)
	}
}

func TestSummarizeTextsRetriesOnErrorMarker(t *testing.T) {
	f := &fakeChat{
		responses: []*common.ChatResponse{
			{Content: "**ERROR** something broke"},
			{Content: "title\nclean summary"},
		},
	}
	got, err := summarizeTexts(context.Background(), depsWithChat(f), "llm", "sys", "user", 512)
	if err != nil {
		t.Fatalf("unexpected err after retry: %v", err)
	}
	if got != "title\nclean summary" {
		t.Fatalf("expected clean summary after retry, got %q", got)
	}
	if f.calls != 2 {
		t.Fatalf("expected 2 calls (1 retry), got %d", f.calls)
	}
}

func TestSummarizeTextsFailsAfterMaxRetries(t *testing.T) {
	f := &fakeChat{responses: []*common.ChatResponse{
		{Content: "**ERROR** 1"}, {Content: "**ERROR** 2"}, {Content: "**ERROR** 3"},
	}}
	if _, err := summarizeTexts(common.WithRetryDelay(context.Background(), time.Millisecond), depsWithChat(f), "llm", "sys", "user", 512); err == nil {
		t.Fatal("expected error after exhausting retries")
	}
	if f.calls != raptorMaxRetries {
		t.Fatalf("expected %d attempts, got %d", raptorMaxRetries, f.calls)
	}
}

func TestSummarizeTextsUsesSoftMaxTokenGuidance(t *testing.T) {
	f := &fakeChat{responses: []*common.ChatResponse{{Content: "title\nbody"}}}
	if _, err := summarizeTexts(context.Background(), depsWithChat(f), "llm", "sys", "user", 1024); err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if f.lastReq.MaxTokens != nil {
		t.Fatalf("summary should not set a provider max_tokens cap: %v", *f.lastReq.MaxTokens)
	}
	wantPrompt := "user Keep the summary concise and target approximately 1024 tokens."
	if f.lastReq.UserPrompt != wantPrompt {
		t.Fatalf("soft length guidance not added to prompt: got %q, want %q", f.lastReq.UserPrompt, wantPrompt)
	}
}

func TestBuildClusterContentJoinsWithSingleNewline(t *testing.T) {
	// delimiter must be "\n" to match Python's "\n".join, not "\n\n".
	out := buildClusterContent([]string{"a", "b", "c"}, []int{0, 1, 2}, common.DefaultLLMContextLength, 512)
	if out != "a\nb\nc" {
		t.Fatalf("expected single-newline join, got %q", out)
	}
}

func TestBuildClusterContentTruncatesPerChunk(t *testing.T) {
	// A long text must be truncated to the per-chunk token budget so the
	// cluster fits the LLM context window (Python len_per_chunk).
	long := strings.Repeat("hello world ", 200)
	out := buildClusterContent([]string{long}, []int{0}, common.DefaultLLMContextLength, 512)
	per := (common.DefaultLLMContextLength - 512) / 1
	if tokenizer.NumTokensFromString(out) > per {
		t.Fatalf("output exceeded per-chunk budget: %d > %d", tokenizer.NumTokensFromString(out), per)
	}
}

// TestBuildTreeNoPanicWhenAllSummariesFail guards the divide-by-zero that
// occurred when every deepest cluster failed: buildClusterContent divides by
// len(idxs), and the root synthesis built a cluster from allIndices(0) when
// topLevelTexts was empty. The root is now skipped and the partial tree is
// returned without error.
func TestBuildTreeNoPanicWhenAllSummariesFail(t *testing.T) {
	errs := make([]error, 16)
	for i := range errs {
		errs[i] = context.DeadlineExceeded
	}
	f := &fakeChat{errs: errs}
	deps := common.Deps{Chat: f, Embed: nil, TenantID: "t"}
	// Pre-computed vectors so the tree never needs to call the embedder.
	chunks := []common.Chunk{
		{Text: "alpha", Vector: []float32{1, 0, 0, 0}},
		{Text: "beta", Vector: []float32{0, 1, 0, 0}},
	}
	var products []common.Product
	if err := buildTree(common.WithRetryDelay(context.Background(), time.Millisecond), deps, "llm", "t", "d", chunks, 4, "", common.Param{}, &products, nil); err != nil {
		t.Fatalf("buildTree returned unexpected error: %v", err)
	}
	if len(products) != 0 {
		t.Fatalf("expected no products when every summary fails, got %d", len(products))
	}
}

// TestDefaultRaptorPromptMatchesTreeYAML locks the default summary prompt to the
// production tree.yaml template. It must equal the Python tree compilation
// template prompt.
func TestDefaultRaptorPromptMatchesTreeYAML(t *testing.T) {
	want := "Please summarize the following paragraphs. Be careful with the numbers, do not make things up. Paragraphs as following:\n      {cluster_content}\nThe above is the content you need to summarize."
	if defaultRaptorPrompt != want {
		t.Fatalf("defaultRaptorPrompt drifted from tree.yaml:\n got: %q\nwant: %q", defaultRaptorPrompt, want)
	}
	if !strings.Contains(defaultRaptorPrompt, "\n      {cluster_content}") {
		t.Errorf("defaultRaptorPrompt missing the 6-space indent before {cluster_content}: %q", defaultRaptorPrompt)
	}
}

type concurrentWaveChat struct {
	inRunBatches  *atomic.Int32
	inFlight      atomic.Int32
	maxConcurrent atomic.Int32
	barrierOnce   sync.Once
	barrier       chan struct{}
	seq           atomic.Int64
}

func (c *concurrentWaveChat) Chat(ctx context.Context, _ common.ChatRequest) (*common.ChatResponse, error) {
	if c.inRunBatches != nil && c.inRunBatches.Load() > 0 {
		cur := c.inFlight.Add(1)
		defer c.inFlight.Add(-1)
		for {
			prev := c.maxConcurrent.Load()
			if cur <= prev || c.maxConcurrent.CompareAndSwap(prev, cur) {
				break
			}
		}
		if cur >= 2 {
			c.barrierOnce.Do(func() { close(c.barrier) })
		} else {
			select {
			case <-c.barrier:
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(2 * time.Second):
			}
		}
	}
	n := c.seq.Add(1)
	return &common.ChatResponse{Content: fmt.Sprintf("Title %d\nBody %d", n, n)}, nil
}

type waveTrackingEmbedder struct {
	inRunBatches     *atomic.Int32
	nestedCalls      atomic.Int32
	mu               sync.Mutex
	batchSizes       []int
	overrideReturnFn func(texts []string) ([][]float32, error)
}

func (e *waveTrackingEmbedder) Dimensions() int { return 4 }

func (e *waveTrackingEmbedder) Encode(_ context.Context, texts []string) ([][]float32, error) {
	if e.inRunBatches != nil && e.inRunBatches.Load() > 0 {
		e.nestedCalls.Add(1)
	}
	e.mu.Lock()
	e.batchSizes = append(e.batchSizes, len(texts))
	e.mu.Unlock()
	if e.overrideReturnFn != nil {
		return e.overrideReturnFn(texts)
	}
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = []float32{1, 0, 0, 0}
	}
	return out, nil
}

func runJobsConcurrently(inRunBatches *atomic.Int32, submitCalls, submittedJobs *atomic.Int32) func(context.Context, []func() error) error {
	return func(_ context.Context, jobs []func() error) error {
		if submitCalls != nil {
			submitCalls.Add(1)
		}
		if submittedJobs != nil {
			submittedJobs.Add(int32(len(jobs)))
		}
		if inRunBatches != nil {
			inRunBatches.Add(1)
			defer inRunBatches.Add(-1)
		}
		var (
			wg       sync.WaitGroup
			errMu    sync.Mutex
			firstErr error
		)
		wg.Add(len(jobs))
		for _, job := range jobs {
			job := job
			go func() {
				defer wg.Done()
				if err := job(); err != nil {
					errMu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					errMu.Unlock()
				}
			}()
		}
		wg.Wait()
		return firstErr
	}
}

func TestBuildTreeWaveConcurrencyAndBatchedEmbedding(t *testing.T) {
	previous := batchSubmitter
	defer SetBatchSubmitter(previous)

	var inRunBatches, submitCalls, submittedJobs atomic.Int32
	SetBatchSubmitter(runJobsConcurrently(&inRunBatches, &submitCalls, &submittedJobs))

	chat := &concurrentWaveChat{
		inRunBatches: &inRunBatches,
		barrier:      make(chan struct{}),
	}
	embed := &waveTrackingEmbedder{inRunBatches: &inRunBatches}
	deps := common.Deps{Chat: chat, Embed: embed, TenantID: "t"}

	// With treeOrder=2 (50th percentile), adjacent cosines [1, 0, 1, 0, 1] have
	// threshold 1.0, splitting these 6 chunks into exactly 3 level-0 clusters.
	chunks := []common.Chunk{
		{ID: "c1", Text: "alpha-1", Vector: []float32{1, 0, 0, 0}},
		{ID: "c2", Text: "alpha-2", Vector: []float32{1, 0, 0, 0}},
		{ID: "c3", Text: "beta-1", Vector: []float32{0, 1, 0, 0}},
		{ID: "c4", Text: "beta-2", Vector: []float32{0, 1, 0, 0}},
		{ID: "c5", Text: "gamma-1", Vector: []float32{0, 0, 1, 0}},
		{ID: "c6", Text: "gamma-2", Vector: []float32{0, 0, 1, 0}},
	}
	param := common.Param{Extra: map[string]any{"extract_claims": false}}

	var products []common.Product
	if err := buildTree(context.Background(), deps, "llm", "t", "d", chunks, 2, defaultRaptorPrompt, param, &products, nil); err != nil {
		t.Fatalf("buildTree failed: %v", err)
	}
	if submitCalls.Load() != 1 || submittedJobs.Load() != 3 {
		t.Fatalf("expected 1 batch submission of 3 jobs, got calls=%d jobs=%d", submitCalls.Load(), submittedJobs.Load())
	}
	if chat.maxConcurrent.Load() < 2 {
		t.Fatalf("expected concurrent summarization within wave, maxConcurrent=%d", chat.maxConcurrent.Load())
	}
	if embed.nestedCalls.Load() != 0 {
		t.Fatalf("Embed.Encode must never be called inside runBatches, got %d nested calls", embed.nestedCalls.Load())
	}
	// Expect exactly 1 batched embed call for all 3 level-0 summaries, followed
	// by 1 embed call for the root synthesis.
	if len(embed.batchSizes) != 2 || embed.batchSizes[0] != 3 || embed.batchSizes[1] != 1 {
		t.Fatalf("unexpected embed batch sizes: got %v, want [3 1]", embed.batchSizes)
	}
	if len(products) != 4 {
		t.Fatalf("expected 4 products (3 level-0 + 1 root), got %d", len(products))
	}
	wantChunkIDs := [][]string{{"c1", "c2"}, {"c3", "c4"}, {"c5", "c6"}}
	for i, want := range wantChunkIDs {
		got, _ := products[i].Meta["source_chunk_ids"].([]string)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("product[%d] source_chunk_ids = %v, want %v (deterministic order)", i, got, want)
		}
	}
}

type maxErrorsCancelChat struct {
	slowStartedOnce sync.Once
	slowStarted     chan struct{}
	canceledSlow    atomic.Int32
	completedSlow   atomic.Int32
}

func (c *maxErrorsCancelChat) Chat(ctx context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	if strings.Contains(req.SystemPrompt, "slow-") {
		c.slowStartedOnce.Do(func() { close(c.slowStarted) })
		select {
		case <-ctx.Done():
			c.canceledSlow.Add(1)
			return nil, ctx.Err()
		case <-time.After(5 * time.Second):
			c.completedSlow.Add(1)
			return &common.ChatResponse{Content: "slow title\nslow body"}, nil
		}
	}
	select {
	case <-c.slowStarted:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(2 * time.Second):
	}
	return nil, errors.New("boom")
}

func TestBuildTreeMaxErrorsAbortsAndCancelsWave(t *testing.T) {
	previous := batchSubmitter
	defer SetBatchSubmitter(previous)

	SetBatchSubmitter(runJobsConcurrently(nil, nil, nil))

	chat := &maxErrorsCancelChat{slowStarted: make(chan struct{})}
	embed := &waveTrackingEmbedder{}
	deps := common.Deps{Chat: chat, Embed: embed, TenantID: "t"}

	// With treeOrder=2, adjacent cosines [1, 0, 1, 0, 1, 0, 1] split into
	// exactly 4 level-0 clusters: 2 fast-failing and 2 slow-cancellable.
	chunks := []common.Chunk{
		{ID: "c1", Text: "fail-a-1", Vector: []float32{1, 0, 0, 0}},
		{ID: "c2", Text: "fail-a-2", Vector: []float32{1, 0, 0, 0}},
		{ID: "c3", Text: "fail-b-1", Vector: []float32{0, 1, 0, 0}},
		{ID: "c4", Text: "fail-b-2", Vector: []float32{0, 1, 0, 0}},
		{ID: "c5", Text: "slow-c-1", Vector: []float32{0, 0, 1, 0}},
		{ID: "c6", Text: "slow-c-2", Vector: []float32{0, 0, 1, 0}},
		{ID: "c7", Text: "slow-d-1", Vector: []float32{0, 0, 0, 1}},
		{ID: "c8", Text: "slow-d-2", Vector: []float32{0, 0, 0, 1}},
	}
	param := common.Param{Extra: map[string]any{
		"extract_claims": false,
		"max_errors":     2,
	}}

	var products []common.Product
	ctx := common.WithRetryDelay(context.Background(), time.Millisecond)
	err := buildTree(ctx, deps, "llm", "t", "d", chunks, 2, defaultRaptorPrompt, param, &products, nil)
	if err == nil {
		t.Fatal("expected buildTree to abort after reaching max_errors")
	}
	if !strings.Contains(err.Error(), "tree: aborted after 2 summarization errors:") {
		t.Fatalf("unexpected error format: %v", err)
	}
	if chat.canceledSlow.Load() < 1 {
		t.Fatalf("expected remaining in-flight wave jobs to observe waveCtx cancellation, canceledSlow=%d", chat.canceledSlow.Load())
	}
	if chat.completedSlow.Load() != 0 {
		t.Fatalf("expected slow wave jobs not to complete after abort, completedSlow=%d", chat.completedSlow.Load())
	}
	if len(embed.batchSizes) != 0 {
		t.Fatalf("expected no Embed.Encode calls after aborted wave, got %v", embed.batchSizes)
	}
}

func TestBuildTreeEmbedCountMismatchReturnsError(t *testing.T) {
	chat := &concurrentWaveChat{}
	embed := &waveTrackingEmbedder{
		overrideReturnFn: func(texts []string) ([][]float32, error) {
			return [][]float32{{1, 0, 0, 0}}, nil // fewer vectors than len(texts)
		},
	}
	deps := common.Deps{Chat: chat, Embed: embed, TenantID: "t"}
	chunks := []common.Chunk{
		{ID: "c1", Text: "alpha", Vector: []float32{1, 0, 0, 0}},
		{ID: "c2", Text: "beta", Vector: []float32{0, 1, 0, 0}},
	}
	param := common.Param{Extra: map[string]any{"extract_claims": false}}

	var products []common.Product
	err := buildTree(context.Background(), deps, "llm", "t", "d", chunks, 2, defaultRaptorPrompt, param, &products, nil)
	if err == nil || !strings.Contains(err.Error(), "embedding count mismatch") {
		t.Fatalf("expected embedding count mismatch error, got %v", err)
	}
}
