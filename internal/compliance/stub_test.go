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

//go:build !ee

package compliance

import (
	"context"
	"errors"
	"testing"
)

func TestOutputFilterHooksAreNoops(t *testing.T) {
	ctx := t.Context()
	if got, err := WithOutputFilter(ctx); got != ctx || err != nil {
		t.Fatalf("WithOutputFilter changed the context: %v", err)
	}
	if got, err := FilterOutput(ctx, "secret 机密"); got != "secret 机密" || err != nil {
		t.Fatalf("FilterOutput = %q, %v", got, err)
	}
	if FilterText(ctx, "secret 机密") != "secret 机密" || OutputFilterEnabled(ctx) {
		t.Fatal("community output filtering must pass text through")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := WithOutputFilter(canceled); got != canceled || !errors.Is(err, context.Canceled) {
		t.Fatalf("WithOutputFilter lost cancellation: %v", err)
	}
	if _, err := FilterOutput(canceled, "secret"); !errors.Is(err, context.Canceled) {
		t.Fatalf("FilterOutput lost cancellation: %v", err)
	}
}
