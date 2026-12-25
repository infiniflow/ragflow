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

package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"ragflow/internal/memoryagent"
)

type agentFlushSummary struct {
	SealedCount      int      `json:"sealed_count"`
	UploadedCount    int      `json:"uploaded_count"`
	Deduplicated     int      `json:"deduplicated_count"`
	RetryCount       int      `json:"retry_count"`
	PausedCount      int      `json:"paused_count"`
	FrozenCount      int      `json:"frozen_count"`
	QuarantinedCount int      `json:"quarantined_count"`
	ForgottenCleared int      `json:"forgotten_cleared_count"`
	SkippedCount     int      `json:"skipped_count"`
	Errors           []string `json:"errors,omitempty"`
}

func agentRetryDelay(attempts int) time.Duration {
	base := 15 * time.Second
	if attempts <= 1 {
		return base
	}
	delay := base
	for i := 1; i < attempts; i++ {
		delay *= 2
		if delay >= 30*time.Minute {
			return 30 * time.Minute
		}
	}
	return delay
}

type agentCaptureEnvelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type agentCaptureReceipt struct {
	ID           string `json:"id"`
	Type         string `json:"type"`
	Origin       string `json:"origin"`
	Status       string `json:"status"`
	Deduplicated bool   `json:"deduplicated"`
}

type agentEnvelopeError struct {
	Error memoryagent.Error `json:"error"`
}

func (q *agentQueueStore) markBatchLocked(batchID string, update func(*agentSealedBatch)) error {
	batch, err := q.loadBatchLocked(batchID)
	if err != nil {
		return err
	}
	update(batch)
	return q.saveBatchLocked(batch)
}

func runAgentFlush(settings agentHookSettings, env MemoryCLIEnv, onlyBatchID string) (*agentFlushSummary, error) {
	store, err := openAgentQueueStore(env)
	if err != nil {
		return nil, err
	}
	summary := &agentFlushSummary{}
	now := env.now()
	if env.HTTPClient == nil {
		env.HTTPClient = &http.Client{Timeout: memoryCLIRequestTimeout}
	}

	// Seal idle-ready turns under the queue lock.
	if err := store.withLock(func(state *agentQueueState) error {
		sealed, sealErr := store.sealIdleBatchesLocked(state, settings, now)
		summary.SealedCount += len(sealed)
		if sealErr != nil {
			summary.Errors = append(summary.Errors, memoryagent.RedactDiagnostic(sealErr.Error()))
		}
		return nil
	}); err != nil {
		return nil, err
	}

	var batchIDs []string
	if err := store.withLockNoSave(func() error {
		batches, err := store.listBatchesLocked()
		if err != nil {
			return err
		}
		for _, batch := range batches {
			if onlyBatchID != "" && batch.BatchID != onlyBatchID {
				continue
			}
			batchIDs = append(batchIDs, batch.BatchID)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	for _, batchID := range batchIDs {
		owner := newAgentClaimOwner()
		var claimed *agentSealedBatch
		if err := store.withLockNoSave(func() error {
			batch, err := store.loadBatchLocked(batchID)
			if err != nil {
				return nil
			}
			if shouldSkipAgentBatch(batch, now) {
				summary.SkippedCount++
				switch batch.State {
				case agentBatchFrozen:
					summary.FrozenCount++
				case agentBatchQuarantined:
					summary.QuarantinedCount++
				default:
					summary.RetryCount++
				}
				return nil
			}
			if batch.ClaimedAt != "" {
				if at, ok := agentParseTime(batch.ClaimedAt); ok && now.Sub(at) < 2*time.Minute {
					summary.SkippedCount++
					return nil
				}
			}
			batch.ClaimOwner = owner
			batch.ClaimedAt = now.Format(time.RFC3339)
			if err := store.saveBatchLocked(batch); err != nil {
				return err
			}
			claimed = batch
			return nil
		}); err != nil {
			summary.Errors = append(summary.Errors, memoryagent.RedactDiagnostic(err.Error()))
			continue
		}
		if claimed == nil {
			continue
		}
		// Network I/O happens outside the queue lock. Every outcome update
		// returns under a short lock and compares the claim owner.
		if err := processAgentBatch(claimed, settings, env, summary, now, store, owner); err != nil {
			summary.Errors = append(summary.Errors, memoryagent.RedactDiagnostic(err.Error()))
		}
	}
	return summary, nil
}

func newAgentClaimOwner() string {
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("claim-%d", time.Now().UnixNano())
	}
	return "claim-" + hex.EncodeToString(buf[:])
}

func (q *agentQueueStore) withLockNoSave(fn func() error) error {
	unlock, err := lockMemoryAgentFile(q.lockPath)
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

func shouldSkipAgentBatch(batch *agentSealedBatch, now time.Time) bool {
	if batch == nil {
		return true
	}
	if batch.State == agentBatchFrozen || batch.State == agentBatchQuarantined {
		return true
	}
	if batch.NextRetryAt != "" {
		if at, ok := agentParseTime(batch.NextRetryAt); ok && at.After(now) {
			return true
		}
	}
	return false
}

func processAgentBatch(batch *agentSealedBatch, settings agentHookSettings, env MemoryCLIEnv, summary *agentFlushSummary, now time.Time, store *agentQueueStore, owner string) error {
	cfg := settings.Config
	if cfg == nil || batch.Host == "" {
		return freezeAgentBatch(store, batch, owner, "config_unavailable", "no host target configuration", now, summary)
	}
	target, ok := memoryTargetForHost(cfg, batch.Host)
	if !ok {
		return freezeAgentBatch(store, batch, owner, "target_missing", "host has no memory target", now, summary)
	}
	if !target.CaptureEnabled() {
		reason := "capture_disabled"
		if target.Mode == memoryagent.ModeReadOnly {
			reason = "read_only_mode"
		}
		return freezeAgentBatch(store, batch, owner, reason, "capture is disabled for this host; batch kept frozen", now, summary)
	}
	if cfg.Identity != "" && batch.PrincipalID != "" && batch.PrincipalID != cfg.Identity {
		return freezeAgentBatch(store, batch, owner, "identity_changed", "authenticated identity no longer matches the frozen batch", now, summary)
	}
	// Local desktop mode discovers the running instance dynamically and never
	// depends on a user-supplied URL or API key. A changed temporary port is
	// fine, while a different stable instance id is never targeted.
	discovery, discoveryErr := loadMemoryAgentInstance(env)
	expectedInstance := strings.TrimSpace(batch.InstanceID)
	if expectedInstance == "" {
		expectedInstance = strings.TrimSpace(cfg.LocalInstanceID)
	}
	localMode := expectedInstance != ""
	baseURL := ""
	apiKey := ""
	controlToken := ""
	if localMode {
		if discoveryErr != nil || discovery == nil {
			return deferAgentBatchForDesktop(store, batch, owner, "desktop_unavailable", "local RAGFlow desktop instance is not running", now, summary)
		}
		if discovery.InstanceID != expectedInstance {
			return deferAgentBatchForDesktop(store, batch, owner, "desktop_instance_mismatch", "local desktop instance changed; batch kept for its original instance", now, summary)
		}
		baseURL = discovery.Endpoint
		controlToken = discovery.ControlToken
	} else {
		baseURL = strings.TrimSpace(batch.BaseURL)
		if baseURL == "" {
			baseURL = memoryAgentBaseURL(cfg, env)
		}
		if baseURL == "" {
			return deferAgentBatchForDesktop(store, batch, owner, "desktop_unavailable", "local RAGFlow desktop instance is not running", now, summary)
		}
		apiKey = memoryAgentAPIKey(cfg, env)
		if apiKey == "" {
			return freezeAgentBatch(store, batch, owner, "missing_credentials", "no API key available for flush", now, summary)
		}
	}
	maxBytes := memoryagent.MaxCaptureRequest
	if cfg.MaxRequestBytes > 0 && cfg.MaxRequestBytes < maxBytes {
		maxBytes = cfg.MaxRequestBytes
	}
	if len(batch.Request) > maxBytes || batch.PayloadBytes > maxBytes {
		return quarantineAgentBatch(store, batch, owner, "payload_too_large", fmt.Sprintf("batch is %d bytes; limit is %d", len(batch.Request), maxBytes), now, summary)
	}
	var request memoryagent.CaptureRequest
	if err := json.Unmarshal(batch.Request, &request); err != nil {
		return quarantineAgentBatch(store, batch, owner, "corrupt_batch", "captured batch payload cannot be decoded", now, summary)
	}
	// Every retry reuses the frozen idempotency key and request body.
	endpoint := strings.TrimRight(baseURL, "/") + "/api/v1/memories/" + url.PathEscape(batch.MemoryID) + "/raw"
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(batch.Request))
	if err != nil {
		return quarantineAgentBatch(store, batch, owner, "invalid_endpoint", err.Error(), now, summary)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if localMode {
		if controlToken != "" {
			req.Header.Set(memoryagent.DesktopControlHeader, controlToken)
		}
	} else {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	req.Header.Set(memoryagent.MemoryIDHeader, batch.MemoryID)

	started := time.Now()
	resp, err := env.HTTPClient.Do(req)
	elapsedMs := float64(time.Since(started).Microseconds()) / 1000.0
	if err != nil {
		reason, outcomeUnknown := classifyAgentTransportError(err)
		if outcomeUnknown {
			return retryOrQuarantineAgentBatch(store, batch, owner, "outcome_unknown", reason, true, now, summary)
		}
		return retryAgentBatch(store, batch, owner, "server_unreachable", reason, now, summary)
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if readErr != nil {
		return retryOrQuarantineAgentBatch(store, batch, owner, "outcome_unknown", memoryagent.RedactDiagnostic(readErr.Error()), true, now, summary)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return freezeAgentBatch(store, batch, owner, "auth_revoked", fmt.Sprintf("server rejected credentials (HTTP %d)", resp.StatusCode), now, summary)
	}
	if resp.StatusCode == http.StatusRequestEntityTooLarge {
		return quarantineAgentBatch(store, batch, owner, "payload_too_large", "server rejected the batch as too large", now, summary)
	}
	if resp.StatusCode >= 500 {
		return retryAgentBatch(store, batch, owner, "server_unavailable", fmt.Sprintf("server returned HTTP %d", resp.StatusCode), now, summary)
	}
	var envelope agentCaptureEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return retryOrQuarantineAgentBatch(store, batch, owner, "outcome_unknown", "malformed server response", true, now, summary)
	}
	if envelope.Code == 0 {
		var receipt agentCaptureReceipt
		if err := json.Unmarshal(envelope.Data, &receipt); err != nil || strings.TrimSpace(receipt.ID) == "" || receipt.Status != "saved" {
			return retryOrQuarantineAgentBatch(store, batch, owner, "outcome_unknown", "server success receipt is incomplete", true, now, summary)
		}
		// Confirm and remove the batch atomically under the store lock, but
		// only if this process still owns the claim.
		confirmed := false
		if err := store.withLock(func(state *agentQueueState) error {
			current, err := store.loadBatchLocked(batch.BatchID)
			if err != nil {
				return nil
			}
			if current.ClaimOwner != owner {
				return nil
			}
			if err := store.deleteBatchLocked(batch.BatchID); err != nil {
				return err
			}
			state.LastUploadAt = now.Format(time.RFC3339)
			state.LastError = ""
			state.Metrics.UploadConfirmSamples++
			state.Metrics.UploadConfirmTotalMs += elapsedMs
			if elapsedMs > state.Metrics.UploadConfirmMaxMs {
				state.Metrics.UploadConfirmMaxMs = elapsedMs
			}
			confirmed = true
			return nil
		}); err != nil {
			return err
		}
		if confirmed {
			if receipt.Deduplicated {
				summary.Deduplicated++
			} else {
				summary.UploadedCount++
			}
		}
		return nil
	}
	// Business error envelope.
	var detail agentEnvelopeError
	_ = json.Unmarshal(envelope.Data, &detail)
	code := detail.Error.Code
	message := detail.Error.Message
	if message == "" {
		message = envelope.Message
	}
	if message == "" {
		message = "server returned a business error"
	}
	switch envelope.Code {
	case 401, 403:
		return freezeAgentBatch(store, batch, owner, "auth_revoked", message, now, summary)
	case 404:
		return freezeAgentBatch(store, batch, owner, "not_found", message, now, summary)
	case 409:
		reason := "conflict"
		if code == memoryagent.ErrIdempotency {
			reason = "idempotency_conflict"
		}
		return freezeAgentBatch(store, batch, owner, reason, message, now, summary)
	case 400:
		return quarantineAgentBatch(store, batch, owner, codeOr(code, "invalid_argument"), message, now, summary)
	case 101:
		return quarantineAgentBatch(store, batch, owner, "invalid_argument", message, now, summary)
	}
	if detail.Error.Retryable || envelope.Code >= 500 {
		return retryAgentBatch(store, batch, owner, "server_unavailable", message, now, summary)
	}
	return retryOrQuarantineAgentBatch(store, batch, owner, "outcome_unknown", message, false, now, summary)
}

func codeOr(value, fallback string) string {
	if strings.TrimSpace(value) != "" {
		return value
	}
	return fallback
}

func classifyAgentTransportError(err error) (string, bool) {
	message := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		return memoryagent.RedactDiagnostic(err.Error()), true
	case strings.Contains(message, "connection refused"),
		strings.Contains(message, "no such host"),
		strings.Contains(message, "network is unreachable"),
		strings.Contains(message, "no route to host"),
		strings.Contains(message, "server misbehaving"),
		strings.Contains(message, "dial tcp"):
		return memoryagent.RedactDiagnostic(err.Error()), false
	case strings.Contains(message, "timeout"),
		strings.Contains(message, "eof"),
		strings.Contains(message, "connection reset"),
		strings.Contains(message, "broken pipe"),
		strings.Contains(message, "unexpected eof"),
		strings.Contains(message, "context deadline"):
		return memoryagent.RedactDiagnostic(err.Error()), true
	default:
		return memoryagent.RedactDiagnostic(err.Error()), true
	}
}

func updateClaimedAgentBatch(store *agentQueueStore, batch *agentSealedBatch, owner string, update func(*agentSealedBatch)) (bool, error) {
	applied := false
	err := store.withLockNoSave(func() error {
		current, err := store.loadBatchLocked(batch.BatchID)
		if err != nil {
			return nil
		}
		if current.ClaimOwner != owner {
			return nil
		}
		update(current)
		current.ClaimOwner = ""
		current.ClaimedAt = ""
		if err := store.saveBatchLocked(current); err != nil {
			return err
		}
		applied = true
		return nil
	})
	return applied, err
}

func freezeAgentBatch(store *agentQueueStore, batch *agentSealedBatch, owner, reason, message string, now time.Time, summary *agentFlushSummary) error {
	applied, err := updateClaimedAgentBatch(store, batch, owner, func(b *agentSealedBatch) {
		b.State = agentBatchFrozen
		b.Reason = reason
		b.LastError = memoryagent.RedactDiagnostic(message)
		b.NextRetryAt = ""
		b.LastAttemptAt = now.Format(time.RFC3339)
	})
	if err != nil {
		return err
	}
	if !applied {
		return nil
	}
	summary.FrozenCount++
	summary.Errors = append(summary.Errors, reason+": "+memoryagent.RedactDiagnostic(message))
	return nil
}

func quarantineAgentBatch(store *agentQueueStore, batch *agentSealedBatch, owner, reason, message string, now time.Time, summary *agentFlushSummary) error {
	applied, err := updateClaimedAgentBatch(store, batch, owner, func(b *agentSealedBatch) {
		b.State = agentBatchQuarantined
		b.Reason = reason
		b.LastError = memoryagent.RedactDiagnostic(message)
		b.NextRetryAt = ""
		b.LastAttemptAt = now.Format(time.RFC3339)
	})
	if err != nil {
		return err
	}
	if !applied {
		return nil
	}
	summary.QuarantinedCount++
	summary.Errors = append(summary.Errors, reason+": "+memoryagent.RedactDiagnostic(message))
	return nil
}

func deferAgentBatchForDesktop(store *agentQueueStore, batch *agentSealedBatch, owner, reason, message string, now time.Time, summary *agentFlushSummary) error {
	applied, err := updateClaimedAgentBatch(store, batch, owner, func(b *agentSealedBatch) {
		b.State = agentBatchRetry
		b.Reason = reason
		b.LastError = memoryagent.RedactDiagnostic(message)
		b.NextRetryAt = ""
	})
	if err != nil || !applied {
		return err
	}
	summary.RetryCount++
	summary.Errors = append(summary.Errors, reason+": "+memoryagent.RedactDiagnostic(message))
	return nil
}

func retryAgentBatch(store *agentQueueStore, batch *agentSealedBatch, owner, reason, message string, now time.Time, summary *agentFlushSummary) error {
	attempts := batch.Attempts + 1
	delay := agentRetryDelay(attempts)
	applied, err := updateClaimedAgentBatch(store, batch, owner, func(b *agentSealedBatch) {
		b.State = agentBatchRetry
		b.Reason = reason
		b.Attempts = attempts
		b.LastError = memoryagent.RedactDiagnostic(message)
		b.LastAttemptAt = now.Format(time.RFC3339)
		b.NextRetryAt = now.Add(delay).Format(time.RFC3339)
	})
	if err != nil || !applied {
		return err
	}
	summary.RetryCount++
	summary.Errors = append(summary.Errors, reason+": "+memoryagent.RedactDiagnostic(message))
	return nil
}

func retryOrQuarantineAgentBatch(store *agentQueueStore, batch *agentSealedBatch, owner, reason, message string, outcomeUnknown bool, now time.Time, summary *agentFlushSummary) error {
	attempts := batch.Attempts + 1
	if outcomeUnknown && attempts >= 3 {
		return quarantineAgentBatch(store, batch, owner, reason, message+" (outcome could not be confirmed after retries)", now, summary)
	}
	return retryAgentBatch(store, batch, owner, reason, message, now, summary)
}
