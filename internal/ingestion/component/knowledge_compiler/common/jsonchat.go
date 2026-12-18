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

package common

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kaptinlin/jsonrepair"
	"ragflow/internal/agent/runtime"
	appcommon "ragflow/internal/common"

	"go.uber.org/zap"
)

// jsonRetryMax is how many times a non-JSON (or otherwise transiently failed)
// LLM reply is retried before GenJSON gives up. The highest-frequency LLM
// integration must not drop a knowledge unit on a single formatting hiccup, so
// a one-off malformed reply triggers a fresh LLM call instead of an immediate
// failure.
const jsonRetryMax = 5

// jsonRetryDelay is the initial exponential-backoff delay between retries.
const jsonRetryDelay = 2 * time.Second

// fencedJSONRE matches a ```json ... ``` or ``` ... ``` fenced block. Models
// frequently wrap JSON in such fences even when JSONMode is requested, which
// previously slipped through as an unparseable "_raw" payload and was silently
// dropped by the extraction parser (a data-loss path). We strip the fence and
// retry before giving up.
var fencedJSONRE = regexp.MustCompile("(?s)```(?:json)?\\s*(.*?)\\s*```")

// retryDelayCtxKey carries a test-only override for jsonRetryDelay. Production
// code never sets it, so the real backoff budget is preserved at runtime.
type retryDelayCtxKey struct{}

// WithRetryDelay returns a ctx that makes GenJSON use d as the initial
// exponential-backoff delay instead of jsonRetryDelay. It exists so tests that
// exercise the LLM-failure retry path need not wait out the real ~60s budget
// per failed call. Pass 0 or a negative value to keep the default.
func WithRetryDelay(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, retryDelayCtxKey{}, d)
}

func RetryDelayFromCtx(ctx context.Context) (time.Duration, bool) {
	d, ok := ctx.Value(retryDelayCtxKey{}).(time.Duration)
	return d, ok && d > 0
}

// jsonHangBudget bounds how long calls that never answer may keep costing
// attempts. jsonRetryMax is the right unit for a MALFORMED reply — the model
// answered, and asking again costs one cheap call — and the wrong unit for an
// endpoint that hangs: there one call costs the whole response-header timeout,
// so a handful of hangs spends an attempt budget meant for a handful of format
// hiccups, and the task fails without ever having had an answered call.
//
// Both kinds still retry; they are counted in the units they are spent in:
// at most jsonRetryMax malformed replies and at most jsonRetryMax unanswered
// calls, with the unanswered ones additionally bounded by this much wall
// clock. A single call that burns more than the budget is not a retry worth
// taking: the endpoint is not slow, it is down, and the compile step the
// caller is waiting on should hear that now rather than after another hour.
const jsonHangBudget = 10 * time.Minute

// hangBudgetCtxKey carries a test-only override for jsonHangBudget. Production
// code never sets it, so the real budget holds at runtime.
type hangBudgetCtxKey struct{}

// WithHangBudget returns a ctx that makes GenJSON spend d of wall clock on
// unanswered calls instead of jsonHangBudget. It exists so a test can prove
// which budget stopped the loop without waiting out ten minutes. Pass 0 or a
// negative value to keep the default.
func WithHangBudget(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, hangBudgetCtxKey{}, d)
}

func HangBudgetFromCtx(ctx context.Context) (time.Duration, bool) {
	d, ok := ctx.Value(hangBudgetCtxKey{}).(time.Duration)
	return d, ok && d > 0
}

// GenJSON dispatches a chat call in JSON mode and parses the response into a
// map. It first tries the raw content, then a fenced ```json ... ``` block the
// model may have wrapped around the JSON, and finally the outermost {...} span
// (handles "Here is the JSON: {...}" prose). A genuine parse failure is
// returned as an error (NOT a silent {"_raw": ...}) so the caller fails loudly
// or retries rather than silently dropping the extraction — the
// highest-frequency LLM integration must not lose knowledge units on a
// formatting hiccup.
// GenJSON asks the model for a JSON reply and parses it. retryMax is an
// optional override for jsonRetryMax: pass 0 to disable retries entirely
// (used where the caller already budgets external calls itself, e.g. the
// entity-merge disambiguator — retrying there would blow through the budget).
func GenJSON(ctx context.Context, chat ChatInvoker, req ChatRequest, retryMax ...int) (map[string]any, error) {
	return genJSON(ctx, chat, req, tryUnmarshalJSONErr, retryMax...)
}

// GenJSONOrArray behaves like GenJSON, except top-level JSON arrays [...] are
// accepted and wrapped into {"items": [...]} for callers whose contract is a
// homogeneous item list.
func GenJSONOrArray(ctx context.Context, chat ChatInvoker, req ChatRequest, retryMax ...int) (map[string]any, error) {
	req.JSONArray = true
	return genJSON(ctx, chat, req, tryUnmarshalJSONOrArrayErr, retryMax...)
}

func genJSON(ctx context.Context, chat ChatInvoker, req ChatRequest, unmarshalFn func(string) (map[string]any, error), retryMax ...int) (map[string]any, error) {
	maxRetries := jsonRetryMax
	if len(retryMax) > 0 {
		maxRetries = retryMax[0]
	}
	// maxCalls is the worst case this loop can reach: maxRetries+1 calls stop on
	// the unanswered cap, another maxRetries+1 stop on the malformed cap, and the
	// last one is counted twice. It is the number the progress messages must
	// divide by - reporting maxRetries+1 made a run of two hangs and two garbled
	// replies announce "attempt 4/3".
	maxCalls := 2*maxRetries + 1
	req.JSONMode = true
	// GenJSON owns retries for both transport failures and malformed JSON. Tell
	// the production ChatInvoker to make exactly one provider request per outer
	// GenJSON attempt, avoiding multiplicative nested retries.
	req.DisableRetry = true
	var lastErr error
	// baseDelay is the (possibly test-overridden) initial delay; the capped
	// exponential backoff recomputes every attempt from this same base.
	baseDelay := jsonRetryDelay
	if d, ok := RetryDelayFromCtx(ctx); ok {
		baseDelay = d
	}
	hangBudget := jsonHangBudget
	if d, ok := HangBudgetFromCtx(ctx); ok {
		hangBudget = d
	}
	failureReporter := RetryFailureReporter{}
	// calls counts requests made (1-based in the messages below); malformed and
	// unanswered count the two budgets separately. They used to share one
	// counter, which meant a hang cycle decided how many format retries a later
	// reply was still allowed to have — and the other way round.
	calls := 0
	malformed := 0
	unanswered := 0
	// hangSpent accumulates the time spent *inside* calls that never answered.
	//
	// This used to be a deadline computed before the first call, which made the
	// latency of a malformed reply - a call that did answer - eat the time
	// reserved for calls that do not. Nine slow malformed replies left one
	// minute of budget for an endpoint that had not answered at all yet, and the
	// loop gave up on it without ever waiting the ten minutes the constant names.
	//
	// The backoff sleeps are deliberately excluded too: they are our own pause,
	// not the model thinking, and maxRetries already bounds how many there can
	// be.
	var hangSpent time.Duration
	for {
		calls++
		started := time.Now()
		resp, err := chat.Chat(ctx, req)
		if err != nil {
			// Permanent chat errors (auth, unknown model, context-length,
			// cancelled ctx) cannot succeed on a retry; escape immediately.
			if !appcommon.IsTransientError(err) {
				if message, ok := failureReporter.FailureMessage(calls, maxCalls, 0, err, true); ok {

					runtime.ReportProgressMessage(ctx, "Compiler", message)
				}
				return nil, err
			}
			// Transient chat failure (timeout / transport / provider); retry
			// with a fresh LLM call.
			lastErr = err
			unanswered++
			hangSpent += time.Since(started)
			// Two ways out for an endpoint that never answers: its own attempt cap
			// (so a fast-failing endpoint does not spin) and the time actually
			// spent waiting on it (so a slow one cannot keep the caller for an
			// hour).
			if unanswered > maxRetries || hangSpent > hangBudget {
				if message, ok := failureReporter.FailureMessage(calls, maxCalls, 0, lastErr, true); ok {
					runtime.ReportProgressMessage(ctx, "Compiler", message)
				}
				break
			}
		} else {
			if repaired, repairErr := RepairJSONText(resp.Content); repairErr == nil {
				if m, unmarshalErr := unmarshalFn(repaired); unmarshalErr == nil {
					if message, ok := failureReporter.RecoveryMessage(calls); ok {
						runtime.ReportProgressMessage(ctx, "Compiler", message)
					}
					return m, nil
				} else {
					appcommon.Info("knowledge_compiler: GenJSON unparseable repaired candidate",
						zap.Int("attempt", calls),

						zap.Int("len", len(repaired)), zap.Error(unmarshalErr))
				}
			} else {
				candidates := jsonCandidates(resp.Content)
				for _, candidate := range candidates {
					if m, err := unmarshalFn(candidate); err == nil {
						return m, nil
					}
				}
				// A non-JSON reply must NOT be persisted/reused; discard it and
				// immediately re-issue the call so a formatting hiccup does not
				// abort the whole compile. Log candidate length and the unmarshal
				// error only — the raw body may carry customer-derived content
				// (PII), so it is deliberately excluded from the log.
				for i, candidate := range candidates {
					_, perr := unmarshalFn(candidate)
					appcommon.Info("knowledge_compiler: GenJSON unparseable candidate",
						zap.Int("attempt", calls), zap.Int("candidate", i),
						zap.Int("len", len(candidate)), zap.Error(perr))
				}
			}
			// Structural summary only. The body is customer-derived (PII), but
			// the failure class is what decides the fix: a prose preamble or a
			// fence is recovered above, whereas a bare array or an elided member
			// copied from the prompt's skeleton is a parser gap.
			appcommon.Info("knowledge_compiler: GenJSON unparseable response",
				zap.Int("attempt", calls), zap.Int("bytes", len(resp.Content)),
				zap.String("shape", responseShape(resp.Content)))
			lastErr = fmt.Errorf("knowledge_compiler: LLM response is not parseable JSON (%d bytes)", len(resp.Content))
			malformed++
			if malformed > maxRetries {
				if message, ok := failureReporter.FailureMessage(calls, maxCalls, 0, lastErr, true); ok {
					runtime.ReportProgressMessage(ctx, "Compiler", message)
				}
				break
			}
		}
		// Compute the capped delay for the current attempt (1-indexed: the
		// first call failure -> baseDelay) before reporting and sleeping, so the
		// progress message names the wait the caller is about to take.
		d := appcommon.ExponentialBackoff(baseDelay, time.Minute, calls)
		if retryAfter, ok := appcommon.RetryAfter(lastErr); ok && retryAfter > d {
			d = retryAfter
			if d > 5*time.Minute {
				d = 5 * time.Minute
			}
		}
		if message, ok := failureReporter.FailureMessage(calls, maxCalls, d, lastErr, false); ok {
			runtime.ReportProgressMessage(ctx, "Compiler", message)
		}
		appcommon.Info("knowledge_compiler: GenJSON attempt failed, retrying",
			zap.Int("attempt", calls), zap.Int("malformed", malformed),
			zap.Int("unanswered", unanswered), zap.Duration("delay", d),
			zap.Error(lastErr))
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(d + time.Duration(rand.Int63n(int64(d/2)+1))):
			// Jittered backoff so concurrent GenJSON jobs (parallel wiki/plan
			// batches) do not back off in lockstep and pile up on the provider.
		}
	}
	return nil, lastErr
}

// RepairJSONText extracts and repairs a JSON object or array from an LLM response.
// It accepts plain JSON, fenced JSON, JSON surrounded by prose, and common
// malformed forms such as trailing commas or unquoted keys. The returned text
// is guaranteed to be a valid JSON object or array.
func RepairJSONText(s string) (string, error) {
	s = appcommon.StripThinkTrailing(s)
	var lastErr error
	for _, candidate := range jsonCandidates(s) {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			lastErr = fmt.Errorf("empty JSON candidate")
			continue
		}
		if isJSONObjectOrArray(candidate) {
			return candidate, nil
		}
		repaired, err := jsonrepair.Repair(candidate)
		if err != nil {
			lastErr = err
			continue
		}
		if isJSONObjectOrArray(repaired) {
			return repaired, nil
		}
		lastErr = fmt.Errorf("repaired candidate is not a JSON object or array")
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no JSON candidate")
	}
	return "", lastErr
}

func isJSONObjectOrArray(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) < 2 || (s[0] != '{' && s[0] != '[') {
		return false
	}
	return json.Valid([]byte(s))
}

// CompactError produces a bounded, single-line error suitable for progress
// messages. Provider errors may contain credentials, so redact common secret
// fields and API-key-shaped values before exposing the result to users.
func CompactError(err error) string {
	if err == nil {
		return "unknown error"
	}
	const maxLength = 1000
	message := strings.Join(strings.Fields(err.Error()), " ")
	message = errorCredentialRE.ReplaceAllString(message, "$1=[REDACTED]")
	message = errorAPIKeyRE.ReplaceAllString(message, "[REDACTED]")
	if len(message) > maxLength {
		// Back up to a character boundary so the cut never splits a
		// multi-byte character and leaves invalid UTF-8 in the message.
		end := maxLength
		for end > 0 && !utf8.RuneStart(message[end]) {
			end--
		}
		return message[:end] + "..."
	}
	return message
}

var errorCredentialRE = regexp.MustCompile(`(?i)(api[-_ ]?key|access[-_ ]?token|authorization|password|secret)\s*["']?\s*[:=]\s*["']?[^,\s}"']+`)
var errorAPIKeyRE = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]+`)

// jsonCandidates yields progressively "cleaned" versions of an LLM reply that
// may contain JSON: the raw text, a fenced ```json ... ``` block, and the
// outermost {...} span.
func jsonCandidates(s string) []string {
	cands := []string{s}
	if loc := fencedJSONRE.FindStringSubmatch(s); len(loc) == 2 {
		cands = append(cands, loc[1])
	}
	if i := strings.Index(s, "{"); i >= 0 {
		if j := strings.LastIndex(s, "}"); j > i {
			cands = append(cands, s[i:j+1])
		}
	}
	if i := strings.Index(s, "["); i >= 0 {
		if j := strings.LastIndex(s, "]"); j > i {
			cands = append(cands, s[i:j+1])
		}
	}
	return cands
}

// responseShape classifies an unparseable reply without recording its text, so
// the log says which failure class the model produced (see the caller).
func responseShape(s string) string {
	trimmed := strings.TrimSpace(appcommon.StripThinkTrailing(s))
	switch {
	case trimmed == "":
		return "empty"
	case strings.HasPrefix(trimmed, "```"):
		return "fenced"
	case strings.HasPrefix(trimmed, "{"):
		return "object"
	case strings.HasPrefix(trimmed, "["):
		return "array"
	default:
		return "prose"
	}
}

func tryUnmarshalJSON(s string) (map[string]any, bool) {
	m, err := tryUnmarshalJSONErr(s)
	return m, err == nil
}

func tryUnmarshalJSONErr(s string) (map[string]any, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, fmt.Errorf("empty candidate")
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		return nil, err
	}
	return m, nil
}

func tryUnmarshalJSONOrArrayErr(s string) (map[string]any, error) {
	if m, err := tryUnmarshalJSONErr(s); err == nil {
		return m, nil
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, fmt.Errorf("empty candidate")
	}
	var arr []any
	if err := json.Unmarshal([]byte(s), &arr); err == nil {
		return map[string]any{"items": arr}, nil
	}
	return nil, fmt.Errorf("candidate is neither JSON object nor array")
}
