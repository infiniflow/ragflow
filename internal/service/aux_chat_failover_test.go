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
	"errors"
	"fmt"
	"testing"

	modelModule "ragflow/internal/entity/models"
)

func TestAuxChatFailoverCanRetry(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil error", nil, false},
		{"plain model-side error", errors.New("connection refused"), true},
		{"timeout 408", &modelModule.APIStatusError{Status: 408}, true},
		{"rate limited 429", &modelModule.APIStatusError{Status: 429}, true},
		{"server error 502", &modelModule.APIStatusError{Status: 502}, true},
		{"payload rejection 400", &modelModule.APIStatusError{Status: 400}, false},
		{"payload too large 413", &modelModule.APIStatusError{Status: 413}, false},
		{"unauthorized 401", &modelModule.APIStatusError{Status: 401}, true},
		{"payment required 402", &modelModule.APIStatusError{Status: 402}, true},
		{"forbidden 403", &modelModule.APIStatusError{Status: 403}, true},
		{"unprocessable 422", &modelModule.APIStatusError{Status: 422}, false},
		{"wrapped payload rejection", fmt.Errorf("keyword extraction: %w", &modelModule.APIStatusError{Status: 422}), false},
		{"wrapped model-side error", fmt.Errorf("keyword extraction: %w", &modelModule.APIStatusError{Status: 503}), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := AuxChatFailoverCanRetry(tc.err); got != tc.want {
				t.Fatalf("AuxChatFailoverCanRetry(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestOCRFileFailoverCanRetry(t *testing.T) {
	unavailable := &modelModule.APIStatusError{Status: 503}
	accepted := fmt.Errorf("polling: %w: %w", modelModule.ErrPaddleOCRNoReplay, unavailable)
	if ocrFileFailoverCanRetry(accepted) {
		t.Error("an accepted OCR job must not be resubmitted")
	}
	if !AuxChatFailoverCanRetry(accepted) {
		t.Error("the OCR marker must not change chat failover")
	}
	if !ocrFileFailoverCanRetry(unavailable) || !ocrFileFailoverCanRetry(&modelModule.APIStatusError{Status: 429}) {
		t.Error("transient OCR submission failures should allow failover")
	}
	if ocrFileFailoverCanRetry(nil) || ocrFileFailoverCanRetry(&modelModule.APIStatusError{Status: 413}) {
		t.Error("success and rejected payloads must not trigger failover")
	}
}

func TestChatModelRefNilSafe(t *testing.T) {
	var ref *ChatModelRef
	if _, err := ref.Resolve(context.Background()); err == nil {
		t.Fatal("nil ref Resolve must fail instead of panicking")
	}
	if err := ref.Invoke(context.Background(), func(context.Context, *modelModule.ChatModel) error { return nil }); err == nil {
		t.Fatal("nil ref Invoke must fail instead of panicking")
	}
}
