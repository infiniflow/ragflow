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

package knowledge_compile

import (
	"context"
	"runtime"

	"ragflow/internal/common"
	"ragflow/internal/utility"
)

// CompilerJob is one unit of knowledge-compilation work (an I/O- or
// LLM-bounded task) executed on the shared global pool. It is an exported type
// alias for func() error so callers (including lower-level packages such as the
// knowledge_compiler wiring) can pass plain []func() error slices without a cast.
type CompilerJob = func() error

// compilerPool is the process-wide bounded worker pool that drives cross-doc
// concurrency for every knowledge-compilation stage: the DocEngine KNN pass in
// processBatch, the LLM merge-decision batches inside DecideBatch, and the
// merged-product writes/deletes. It mirrors internal/ingestion/component/
// extractor.go's extractorPool: held globally so every Consumer invocation
// shares one rate limiter instead of spinning up a pool per batch. The pool
// only bounds concurrency (it is never StopWait'd), so concurrent processBatch
// calls do not disturb each other — each call tracks completion with its own
// WaitGroup + first-error collection.
//
// The fixed size is the host vCPU count: the stages are docengine-bounded
// (KNN / write / delete) or LLM-bounded (merge decisions) rather than
// CPU-bounded, so the degree of useful parallelism is capped by the number of
// available cores rather than by a hand-tuned constant.
var compilerPool = utility.NewWorkerPool[CompilerJob, struct{}](
	compilerConcurrency(),
	compilerConcurrency()*4,
	func(_ context.Context, j CompilerJob) (struct{}, error) { return struct{}{}, j() },
)

// kcCompileConcurrencyOverride returns the optional KC_COMPILE_CONCURRENCY
// override (0 means off). common.GetEnvInt falls back to 0 on an unset or
// unparseable value, so the caller only needs to check v > 0.
func kcCompileConcurrencyOverride() int {
	v := common.GetEnvInt("KC_COMPILE_CONCURRENCY", 0)
	if v <= 0 {
		return 0
	}
	return v
}

// compilerConcurrency resolves the global pool size. It defaults to the host
// vCPU count, overridable via KC_COMPILE_CONCURRENCY (mirroring the extractor
// pool's EXTRACTOR_CONCURRENCY tuning knob).
func compilerConcurrency() int {
	if v := kcCompileConcurrencyOverride(); v > 0 {
		return v
	}
	n := runtime.NumCPU()
	if n <= 0 {
		return 1
	}
	return n
}

// SetCompilerConcurrency overrides the global pool size at runtime (e.g. from
// service init or tests).
func SetCompilerConcurrency(n int) {
	if n > 0 {
		compilerPool.Resize(n)
	}
}

// runCompilerJobs submits every job to the global pool and waits for all to
// finish, returning the first non-nil error (if any). ctx cancellation aborts
// outstanding jobs; a transient job error does not cancel queued siblings so
// completed work can be persisted and retried.
//
// No per-job goroutines are spun up: Submit is non-blocking until the pool's
// input buffer fills (vCPU*4 deep), so we first collect one future per job and
// then Wait on each in a second pass on the calling goroutine. This keeps the
// fan-out bounded by the shared pool's worker count while avoiding len(jobs)
// short-lived goroutines.
func runCompilerJobs(ctx context.Context, jobs []CompilerJob) error {
	if len(jobs) == 0 {
		return nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	futures := make([]utility.WorkerPoolFuture[CompilerJob, struct{}], 0, len(jobs))
	var firstErr error
	for _, j := range jobs {
		job := j
		wrapped := func() error {
			err := job()
			// A transient provider failure (rate limit, timeout, 5xx) should not
			// cancel sibling jobs: each job persists its own completed work and
			// other batches can still succeed. Permanent errors still fail fast.
			if err != nil && !common.IsTransientError(err) {
				cancel()
			}
			return err
		}
		f, err := compilerPool.Submit(runCtx, wrapped)
		if err != nil {
			// Pool stopped / ctx done before we could enqueue the rest:
			// remember it and stop submitting; we still await what is queued.
			if firstErr == nil {
				firstErr = err
			}
			cancel()
			break
		}
		futures = append(futures, f)
	}
	for _, f := range futures {
		res, werr := f.Wait(ctx)
		if werr != nil {
			// Wait returns the context error (not a result error) when ctx wins
			// the select; surface it so callers don't see a clean nil while jobs
			// are incomplete.
			if firstErr == nil {
				firstErr = werr
			}
			continue
		}
		if res.Err != nil && firstErr == nil {
			firstErr = res.Err
		}
	}
	return firstErr
}

// SubmitCompilerJobs fans out a batch of jobs on the global pool and returns the
// first error. It is the batch submitter handed to variant packages.
func SubmitCompilerJobs(ctx context.Context, jobs []CompilerJob) error {
	return runCompilerJobs(ctx, jobs)
}
