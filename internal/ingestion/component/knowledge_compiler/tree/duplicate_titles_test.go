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
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// renameChat replies with a canned rename JSON for any prompt.
type renameChat struct {
	response  string
	prompts   []string
	jsonModes []bool
}

func (f *renameChat) Chat(_ context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	f.prompts = append(f.prompts, req.UserPrompt)
	f.jsonModes = append(f.jsonModes, req.JSONMode)
	return &common.ChatResponse{Content: f.response}, nil
}

func summaryProduct(title, body string) common.Product {
	content := title
	if body != "" {
		content = title + "\n" + body
	}
	return common.Product{
		ID:      "node-" + title,
		Content: content,
		Meta:    map[string]any{"title": title, "kind": "summary", "level": 0},
	}
}

// Group with two members and two distinct descriptions: LLM renames both.
func TestRewriteDuplicatesLLMRenames(t *testing.T) {
	chat := &renameChat{response: `[{"id":"0","name":"Alpha Plan"},{"id":"1","name":"Alpha Report"}]`}
	products := []common.Product{
		summaryProduct("Alpha", "quarterly planning notes"),
		summaryProduct("Beta", "unrelated"),
		summaryProduct("Alpha", "financial report summary"),
	}
	rewriteDuplicateTreeNames(context.Background(), common.Deps{Chat: chat}, "llm-1", products)

	if len(chat.prompts) != 1 {
		t.Fatalf("LLM calls = %d, want 1 (only the Alpha group qualifies)", len(chat.prompts))
	}
	// The prompt asks for a bare array; object mode would demand the opposite
	// shape and break every provider that enforces it.
	if chat.jsonModes[0] {
		t.Error("rename request enabled JSON object mode, but the reply is an array")
	}
	if got := products[0].Meta["title"]; got != "Alpha Plan" {
		t.Errorf("products[0] title = %v, want Alpha Plan", got)
	}
	if got := products[2].Meta["title"]; got != "Alpha Report" {
		t.Errorf("products[2] title = %v, want Alpha Report", got)
	}
	// Content first line must track the meta title.
	if !strings.HasPrefix(products[0].Content, "Alpha Plan\n") {
		t.Errorf("products[0] content = %q, want first line replaced", products[0].Content)
	}
	if products[1].Meta["title"] != "Beta" {
		t.Errorf("untouched product title changed: %v", products[1].Meta["title"])
	}
}

// Same title but identical descriptions: no LLM call, deterministic suffix only.
func TestRewriteDuplicatesIdenticalDescriptionsNoLLM(t *testing.T) {
	chat := &renameChat{response: `[]`}
	products := []common.Product{
		summaryProduct("Alpha", "same body"),
		summaryProduct("Alpha", "same body"),
	}
	rewriteDuplicateTreeNames(context.Background(), common.Deps{Chat: chat}, "llm-1", products)

	if len(chat.prompts) != 0 {
		t.Fatalf("LLM calls = %d, want 0 (descriptions identical)", len(chat.prompts))
	}
	if got := products[0].Meta["title"]; got != "Alpha" {
		t.Errorf("first occurrence title = %v, want Alpha", got)
	}
	if got := products[1].Meta["title"]; got != "Alpha (2)" {
		t.Errorf("second occurrence title = %v, want Alpha (2)", got)
	}
}

// LLM returns colliding names: the deterministic pass must still make them unique.
func TestRewriteDuplicatesDeterministicSuffixAfterCollision(t *testing.T) {
	chat := &renameChat{response: `[{"id":"0","name":"Gamma"},{"id":"1","name":"Gamma"}]`}
	products := []common.Product{
		summaryProduct("Alpha", "body one"),
		summaryProduct("Alpha", "body two"),
	}
	rewriteDuplicateTreeNames(context.Background(), common.Deps{Chat: chat}, "llm-1", products)

	titles := map[string]bool{}
	for _, p := range products {
		titles[p.Meta["title"].(string)] = true
	}
	if len(titles) != 2 {
		t.Errorf("titles after rewrite = %v, want 2 distinct", titles)
	}
}

// LLM failure: titles survive via the deterministic suffix, no error escapes.
func TestRewriteDuplicatesLLMFailureBestEffort(t *testing.T) {
	chat := &failingRenameChat{}
	products := []common.Product{
		summaryProduct("Alpha", "body one"),
		summaryProduct("Alpha", "body two"),
	}
	rewriteDuplicateTreeNames(context.Background(), common.Deps{Chat: chat}, "llm-1", products)

	if products[0].Meta["title"] != "Alpha" || products[1].Meta["title"] != "Alpha (2)" {
		t.Errorf("titles after failure = %v / %v, want Alpha / Alpha (2)",
			products[0].Meta["title"], products[1].Meta["title"])
	}
}

type failingRenameChat struct{}

func (f *failingRenameChat) Chat(_ context.Context, _ common.ChatRequest) (*common.ChatResponse, error) {
	return nil, fmt.Errorf("llm down")
}

// Fenced JSON and a hallucinated id are tolerated.
func TestRewriteDuplicatesFencedJSONAndBadID(t *testing.T) {
	chat := &renameChat{response: "```json\n[{\"id\":\"1\",\"name\":\"Alpha Two\"},{\"id\":\"99\",\"name\":\"Hijack\"}]\n```"}
	products := []common.Product{
		summaryProduct("Alpha", "body one"),
		summaryProduct("Alpha", "body two"),
	}
	rewriteDuplicateTreeNames(context.Background(), common.Deps{Chat: chat}, "llm-1", products)

	if products[1].Meta["title"] != "Alpha Two" {
		t.Errorf("fenced rename not applied: %v", products[1].Meta["title"])
	}
	if products[0].Meta["title"] != "Alpha" {
		t.Errorf("first product should keep its title (bad id): %v", products[0].Meta["title"])
	}
}

// No duplicates at all: no LLM call, no changes.
func TestRewriteDuplicatesNoop(t *testing.T) {
	chat := &renameChat{response: `[]`}
	products := []common.Product{
		summaryProduct("Alpha", "one"),
		summaryProduct("Beta", "two"),
	}
	rewriteDuplicateTreeNames(context.Background(), common.Deps{Chat: chat}, "llm-1", products)

	if len(chat.prompts) != 0 {
		t.Fatalf("LLM calls = %d, want 0", len(chat.prompts))
	}
	if products[0].Meta["title"] != "Alpha" || products[1].Meta["title"] != "Beta" {
		t.Errorf("titles changed on noop: %v / %v", products[0].Meta["title"], products[1].Meta["title"])
	}
}

// titleGroupChat is a goroutine-safe chat double keyed by the group's
// "Current title: <name>" line in the rename prompt.
type titleGroupChat struct {
	calls     atomic.Int32
	responses map[string]string
	errs      map[string]error
}

func (c *titleGroupChat) Chat(_ context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	c.calls.Add(1)
	title := extractPromptTitle(req.UserPrompt)
	if err := c.errs[title]; err != nil {
		return nil, err
	}
	return &common.ChatResponse{Content: c.responses[title]}, nil
}

func extractPromptTitle(prompt string) string {
	const marker = "Current title: "
	idx := strings.Index(prompt, marker)
	if idx < 0 {
		return ""
	}
	rest := prompt[idx+len(marker):]
	if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
		return strings.TrimSpace(rest[:nl])
	}
	return strings.TrimSpace(rest)
}

func TestRewriteDuplicateTreeNamesParallelViaBatchSubmitter(t *testing.T) {
	previous := batchSubmitter
	defer SetBatchSubmitter(previous)

	var submitCalls, submittedJobs atomic.Int32
	SetBatchSubmitter(func(_ context.Context, jobs []func() error) error {
		submitCalls.Add(1)
		submittedJobs.Add(int32(len(jobs)))
		var wg sync.WaitGroup
		wg.Add(len(jobs))
		for _, job := range jobs {
			job := job
			go func() {
				defer wg.Done()
				_ = job()
			}()
		}
		wg.Wait()
		return nil
	})

	chat := &titleGroupChat{
		responses: map[string]string{
			"Alpha": `[{"id":"0","name":"Alpha Plan"},{"id":"1","name":"Alpha Report"}]`,
			"Beta":  `[{"id":"0","name":"Beta Design"},{"id":"1","name":"Beta Audit"}]`,
			"Gamma": `[{"id":"0","name":"Gamma Scope"},{"id":"1","name":"Gamma Metrics"}]`,
		},
	}
	products := []common.Product{
		summaryProduct("Gamma", "scope overview"),
		summaryProduct("Alpha", "quarterly planning"),
		summaryProduct("Solo", "unique section"),
		summaryProduct("Beta", "system design"),
		summaryProduct("Same", "identical body"),
		summaryProduct("Alpha", "annual report"),
		summaryProduct("Same", "identical body"),
		summaryProduct("Gamma", "runtime metrics"),
		summaryProduct("Beta", "security audit"),
	}

	rewriteDuplicateTreeNames(context.Background(), common.Deps{Chat: chat}, "llm-1", products)

	if got := submitCalls.Load(); got != 1 {
		t.Fatalf("batchSubmitter calls = %d, want 1", got)
	}
	if got := submittedJobs.Load(); got != 3 {
		t.Fatalf("submitted jobs = %d, want 3", got)
	}
	if got := chat.calls.Load(); got != 3 {
		t.Fatalf("LLM calls = %d, want 3", got)
	}

	wantTitles := []string{
		"Gamma Scope",
		"Alpha Plan",
		"Solo",
		"Beta Design",
		"Same",
		"Alpha Report",
		"Same (2)",
		"Gamma Metrics",
		"Beta Audit",
	}
	for i, want := range wantTitles {
		if got := products[i].Meta["title"]; got != want {
			t.Errorf("products[%d] title = %v, want %q", i, got, want)
		}
		if !strings.HasPrefix(products[i].Content, want+"\n") {
			t.Errorf("products[%d] content = %q, want first line %q", i, products[i].Content, want)
		}
	}
}

func TestRewriteDuplicateTreeNamesPartialFailureIsBestEffort(t *testing.T) {
	previous := batchSubmitter
	defer SetBatchSubmitter(previous)

	var jobErrs atomic.Int32
	SetBatchSubmitter(func(_ context.Context, jobs []func() error) error {
		var wg sync.WaitGroup
		wg.Add(len(jobs))
		for _, job := range jobs {
			job := job
			go func() {
				defer wg.Done()
				if err := job(); err != nil {
					jobErrs.Add(1)
				}
			}()
		}
		wg.Wait()
		return nil
	})

	chat := &titleGroupChat{
		responses: map[string]string{
			"Alpha": `[{"id":"0","name":"Alpha One"},{"id":"1","name":"Alpha Two"}]`,
			"Gamma": `[{"id":"0","name":"Gamma One"},{"id":"1","name":"Gamma Two"}]`,
		},
		errs: map[string]error{
			"Beta": errors.New("beta llm failed"),
		},
	}
	products := []common.Product{
		summaryProduct("Alpha", "alpha first"),
		summaryProduct("Beta", "beta first"),
		summaryProduct("Gamma", "gamma first"),
		summaryProduct("Alpha", "alpha second"),
		summaryProduct("Beta", "beta second"),
		summaryProduct("Gamma", "gamma second"),
	}

	rewriteDuplicateTreeNames(context.Background(), common.Deps{Chat: chat}, "llm-1", products)

	if got := jobErrs.Load(); got != 0 {
		t.Fatalf("batch job returned %d non-nil errors, want 0 (best-effort)", got)
	}
	wantTitles := []string{
		"Alpha One",
		"Beta",
		"Gamma One",
		"Alpha Two",
		"Beta (2)",
		"Gamma Two",
	}
	for i, want := range wantTitles {
		if got := products[i].Meta["title"]; got != want {
			t.Errorf("products[%d] title = %v, want %q", i, got, want)
		}
	}
}

func TestRewriteDuplicateTreeNamesCanceledContextSkipsLLM(t *testing.T) {
	previous := batchSubmitter
	defer SetBatchSubmitter(previous)

	var submitCalls atomic.Int32
	SetBatchSubmitter(func(_ context.Context, jobs []func() error) error {
		submitCalls.Add(1)
		for _, job := range jobs {
			if err := job(); err != nil {
				return err
			}
		}
		return nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	chat := &titleGroupChat{
		responses: map[string]string{
			"Alpha": `[{"id":"0","name":"Alpha One"},{"id":"1","name":"Alpha Two"}]`,
			"Beta":  `[{"id":"0","name":"Beta One"},{"id":"1","name":"Beta Two"}]`,
		},
	}
	products := []common.Product{
		summaryProduct("Alpha", "alpha first"),
		summaryProduct("Alpha", "alpha second"),
		summaryProduct("Beta", "beta first"),
		summaryProduct("Beta", "beta second"),
	}

	rewriteDuplicateTreeNames(ctx, common.Deps{Chat: chat}, "llm-1", products)

	if got := submitCalls.Load(); got != 0 {
		t.Fatalf("batchSubmitter calls = %d, want 0 on canceled context", got)
	}
	if got := chat.calls.Load(); got != 0 {
		t.Fatalf("LLM calls = %d, want 0 on canceled context", got)
	}
	wantTitles := []string{"Alpha", "Alpha (2)", "Beta", "Beta (2)"}
	for i, want := range wantTitles {
		if got := products[i].Meta["title"]; got != want {
			t.Errorf("products[%d] title = %v, want %q", i, got, want)
		}
	}
}

type blockingRenameChat struct {
	started   chan<- struct{}
	release   <-chan struct{}
	responses map[string]string
}

func (c *blockingRenameChat) Chat(ctx context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	c.started <- struct{}{}
	if c.release != nil {
		<-c.release
	} else {
		<-ctx.Done()
	}
	title := extractPromptTitle(req.UserPrompt)
	return &common.ChatResponse{Content: c.responses[title]}, nil
}

func TestRewriteDuplicateTreeNamesCanceledSubmitterEarlyReturnIsRaceFree(t *testing.T) {
	t.Run("returns promptly before stuck workers finish", func(t *testing.T) {
		previous := batchSubmitter
		defer SetBatchSubmitter(previous)

		var workerWG sync.WaitGroup
		SetBatchSubmitter(func(ctx context.Context, jobs []func() error) error {
			workerWG.Add(len(jobs))
			for _, job := range jobs {
				job := job
				go func() {
					defer workerWG.Done()
					_ = job()
				}()
			}
			<-ctx.Done()
			return ctx.Err()
		})

		started := make(chan struct{}, 2)
		release := make(chan struct{})
		chat := &blockingRenameChat{
			started: started,
			release: release,
			responses: map[string]string{
				"Alpha": `[{"id":"0","name":"Alpha One"},{"id":"1","name":"Alpha Two"}]`,
				"Beta":  `[{"id":"0","name":"Beta One"},{"id":"1","name":"Beta Two"}]`,
			},
		}
		products := []common.Product{
			summaryProduct("Alpha", "alpha first"),
			summaryProduct("Alpha", "alpha second"),
			summaryProduct("Beta", "beta first"),
			summaryProduct("Beta", "beta second"),
		}

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			rewriteDuplicateTreeNames(ctx, common.Deps{Chat: chat}, "llm-1", products)
			close(done)
		}()

		for range 2 {
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				close(release)
				cancel()
				t.Fatal("timed out waiting for workers to start")
			}
		}
		cancel()

		select {
		case <-done:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("rewriteDuplicateTreeNames blocked waiting for stuck workers after cancel")
		}

		wantTitles := []string{"Alpha", "Alpha (2)", "Beta", "Beta (2)"}
		for i, want := range wantTitles {
			if got := products[i].Meta["title"]; got != want {
				t.Errorf("products[%d] title = %v, want %q", i, got, want)
			}
		}

		// Unblock in-flight workers after the caller has already returned;
		// abandoned publications must be ignored without panicking or mutating products.
		close(release)
		workerWG.Wait()

		for i, want := range wantTitles {
			if got := products[i].Meta["title"]; got != want {
				t.Errorf("products[%d] title mutated after return: got %v, want %q", i, got, want)
			}
		}
	})

	t.Run("concurrent late worker completion has no data race", func(t *testing.T) {
		previous := batchSubmitter
		defer SetBatchSubmitter(previous)

		for range 20 {
			var workerWG sync.WaitGroup
			SetBatchSubmitter(func(ctx context.Context, jobs []func() error) error {
				workerWG.Add(len(jobs))
				for _, job := range jobs {
					job := job
					go func() {
						defer workerWG.Done()
						_ = job()
					}()
				}
				<-ctx.Done()
				return ctx.Err()
			})

			started := make(chan struct{}, 2)
			chat := &blockingRenameChat{
				started: started,
				responses: map[string]string{
					"Alpha": `[{"id":"0","name":"Alpha One"},{"id":"1","name":"Alpha Two"}]`,
					"Beta":  `[{"id":"0","name":"Beta One"},{"id":"1","name":"Beta Two"}]`,
				},
			}
			products := []common.Product{
				summaryProduct("Alpha", "alpha first"),
				summaryProduct("Alpha", "alpha second"),
				summaryProduct("Beta", "beta first"),
				summaryProduct("Beta", "beta second"),
			}

			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() {
				rewriteDuplicateTreeNames(ctx, common.Deps{Chat: chat}, "llm-1", products)
				close(done)
			}()

			for range 2 {
				select {
				case <-started:
				case <-time.After(5 * time.Second):
					cancel()
					t.Fatal("timed out waiting for workers to start")
				}
			}
			// Canceling unblocks both the submitter and the workers concurrently,
			// exposing any unsynchronized read/write under -race.
			cancel()

			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("rewriteDuplicateTreeNames timed out after cancel")
			}
			workerWG.Wait()

			seen := make(map[string]bool, len(products))
			for i, p := range products {
				title, _ := p.Meta["title"].(string)
				if title == "" {
					t.Fatalf("products[%d] ended with empty title", i)
				}
				if seen[title] {
					t.Fatalf("duplicate title %q remained after uniqueness pass", title)
				}
				seen[title] = true
				if !strings.HasPrefix(p.Content, title+"\n") {
					t.Fatalf("products[%d] content = %q, want first line %q", i, p.Content, title)
				}
			}
		}
	})
}
