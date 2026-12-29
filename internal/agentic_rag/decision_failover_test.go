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

package agentic_rag

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"ragflow/internal/entity/models"
)

// The retry gate is the boundary between a dead member and a rejected payload.
// A payload refused as malformed/too long will be refused by every member, so
// flipping would retire healthy members; member-health and transient failures
// are worth replaying on the next member.
func TestDecisionFailoverCanRetry(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"unauthorized", &models.APIStatusError{Status: http.StatusUnauthorized}, true},
		{"payment required", &models.APIStatusError{Status: http.StatusPaymentRequired}, true},
		{"forbidden", &models.APIStatusError{Status: http.StatusForbidden}, true},
		{"bad request", &models.APIStatusError{Status: http.StatusBadRequest}, false},
		{"payload too large", &models.APIStatusError{Status: http.StatusRequestEntityTooLarge}, false},
		{"unprocessable", &models.APIStatusError{Status: http.StatusUnprocessableEntity}, false},
		{"request timeout", &models.APIStatusError{Status: http.StatusRequestTimeout}, true},
		{"too many requests", &models.APIStatusError{Status: http.StatusTooManyRequests}, true},
		{"server error", &models.APIStatusError{Status: http.StatusInternalServerError}, true},
		{"unclassified", fmt.Errorf("connection refused"), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := decisionFailoverCanRetry(tc.err); got != tc.want {
				t.Fatalf("decisionFailoverCanRetry(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
	// A wrapped status error must classify the same as the bare one: drivers
	// wrap the status on its way back to the caller.
	wrapped := fmt.Errorf("askBatch: %w", &models.APIStatusError{Status: http.StatusBadRequest})
	if decisionFailoverCanRetry(wrapped) {
		t.Fatalf("wrapped rejected payload must not be retried: %v", wrapped)
	}
	if !decisionFailoverCanRetry(fmt.Errorf("wrap: %w", errors.New("dial tcp: refused"))) {
		t.Fatal("wrapped unclassified error must stay flip-eligible")
	}
}
