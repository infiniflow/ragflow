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

//go:build desktop

package task

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"strings"
	"sync"

	"ragflow/internal/common/aimgate"
	"ragflow/internal/entity/models"
)

// Desktop embedding AIMD admission: shared per provider instance (quota key),
// so every worker embedding through the same provider instance shrinks and
// recovers its in-flight window together instead of stampeding 429s.

var desktopEmbedGates sync.Map // providerQuotaKey -> *aimgate.Gate

func desktopEmbedGate(quota providerQuotaKey) *aimgate.Gate {
	if v, ok := desktopEmbedGates.Load(quota); ok {
		return v.(*aimgate.Gate)
	}
	initial := min(8, max(2, runtime.NumCPU()/2))
	g := aimgate.New(aimgate.Config{InitialLimit: initial, Ceiling: 16})
	actual, _ := desktopEmbedGates.LoadOrStore(quota, g)
	return actual.(*aimgate.Gate)
}

func isHTTPStatus(err error, code int) bool {
	if err == nil {
		return false
	}
	var statusErr *models.APIStatusError
	if errors.As(err, &statusErr) {
		return statusErr.Status == code
	}
	if s, ok := statusFromMessage(err.Error()); ok {
		return s == code
	}
	return false
}

// acquireEmbedAdmission acquires an AIMD slot and returns a release callback
// that feeds the HTTP result's congestion/success status back into the gate.
func acquireEmbedAdmission(ctx context.Context, quota providerQuotaKey) func(err error) {
	gate := desktopEmbedGate(quota)
	if err := gate.Acquire(ctx); err != nil {
		// Context cancelled while waiting: skip the HTTP call by running it (it
		// will fail on ctx immediately) and report OutcomeOther on release.
		return func(error) {}
	}
	return func(err error) {
		switch {
		case err == nil:
			gate.Done(aimgate.OutcomeSuccess)
		case isHTTPStatus(err, http.StatusTooManyRequests):
			gate.Done(aimgate.OutcomeCongestion)
		default:
			gate.Done(aimgate.OutcomeOther)
		}
	}
}

// isBatchSizeLimitErr identifies request-size / max-items-per-batch rejections
// (HTTP 413 or explicit batch size errors) — distinct from per-input token
// window errors (isOverLimitErr) which the shrink ladder owns.
func isBatchSizeLimitErr(err error) bool {
	if err == nil || isOverLimitErr(err) {
		return false
	}
	if isHTTPStatus(err, http.StatusRequestEntityTooLarge) {
		return true
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "max_batch_size") || strings.Contains(msg, "batch size") ||
		strings.Contains(msg, "batch_size") || strings.Contains(msg, "too many inputs") ||
		strings.Contains(msg, "max inputs") || strings.Contains(msg, "maximum number of inputs") {
		return true
	}
	return false
}

// embedBatchWithLimitAdmission splits over-large batches using the provider's
// learned batch-size limit and binary-splits on 413/batch-size rejections, so a
// batch of 64 texts on a provider capped at 20 never fails a whole document.
func embedBatchWithLimitAdmission(
	ctx context.Context,
	quota providerQuotaKey,
	texts []string,
	run func(context.Context, []string) ([]models.EmbeddingData, int, error),
) ([]models.EmbeddingData, int, error) {
	gate := desktopEmbedGate(quota)
	return embedBatchLimited(ctx, gate, quota, texts, run)
}

func embedBatchLimited(
	ctx context.Context,
	gate *aimgate.Gate,
	quota providerQuotaKey,
	texts []string,
	run func(context.Context, []string) ([]models.EmbeddingData, int, error),
) ([]models.EmbeddingData, int, error) {
	if limit := gate.BatchLimit(); limit > 0 && len(texts) > limit {
		var all []models.EmbeddingData
		usageSum := 0
		for start := 0; start < len(texts); start += limit {
			end := min(start+limit, len(texts))
			part, usage, err := embedBatchLimited(ctx, gate, quota, texts[start:end], run)
			if err != nil {
				return nil, 0, err
			}
			all = append(all, part...)
			usageSum += usage
		}
		return all, usageSum, nil
	}

	out, usage, err := run(ctx, texts)
	if err == nil {
		return out, usage, nil
	}
	if !isBatchSizeLimitErr(err) || len(texts) <= 1 {
		return out, usage, err
	}

	gate.LearnBatchLimit(len(texts))
	left, leftUsage, lerr := embedBatchLimited(ctx, gate, quota, texts[:len(texts)/2], run)
	if lerr != nil {
		return nil, 0, lerr
	}
	right, rightUsage, rerr := embedBatchLimited(ctx, gate, quota, texts[len(texts)/2:], run)
	if rerr != nil {
		return nil, 0, rerr
	}
	return append(left, right...), leftUsage + rightUsage, nil
}
