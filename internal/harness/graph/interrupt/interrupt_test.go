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

// Package interrupt provides tests for interrupt functionality.
package interrupt

import (
	"context"
	"testing"
)

func TestInterrupt_Basic(t *testing.T) {
	// Test basic interrupt with no resume values
	ctx := WithInterruptContext(context.Background())

	// First call should interrupt (returns error)
	_, err := Interrupt(ctx, "Please provide input")

	if err == nil {
		t.Error("Expected interrupt error, got nil")
	}

	if !IsInterrupt(err) {
		t.Error("Error should be a GraphInterrupt")
	}

	// Check interrupt value
	val, ok := GetInterruptValue(err)
	if !ok {
		t.Error("Should be able to get interrupt value")
	}
	if val == nil {
		t.Error("Interrupt value should not be nil")
	}
}

func TestInterrupt_WithResume(t *testing.T) {
	ctx := WithInterruptContext(context.Background())

	// Add a resume value
	AppendResumeValue(ctx, "user_input")

	// Now interrupt should return the resume value
	value, err := Interrupt(ctx, "Please provide input")

	if err != nil {
		t.Errorf("Should not error with resume value: %v", err)
	}

	if value != "user_input" {
		t.Errorf("Expected 'user_input', got %v", value)
	}
}

func TestInterrupt_Multiple(t *testing.T) {
	ctx := WithInterruptContext(context.Background())

	// Add multiple resume values
	AppendResumeValue(ctx, "first")
	AppendResumeValue(ctx, "second")
	AppendResumeValue(ctx, "third")

	// First interrupt returns first value
	val1, err := Interrupt(ctx, "input1")
	if err != nil {
		t.Errorf("Should not error: %v", err)
	}
	if val1 != "first" {
		t.Errorf("Expected 'first', got %v", val1)
	}

	// Second interrupt returns second value
	val2, err := Interrupt(ctx, "input2")
	if err != nil {
		t.Errorf("Should not error: %v", err)
	}
	if val2 != "second" {
		t.Errorf("Expected 'second', got %v", val2)
	}

	// Third interrupt returns third value
	val3, err := Interrupt(ctx, "input3")
	if err != nil {
		t.Errorf("Should not error: %v", err)
	}
	if val3 != "third" {
		t.Errorf("Expected 'third', got %v", val3)
	}

	// Fourth interrupt should error (no more resume values)
	_, err = Interrupt(ctx, "input4")
	if err == nil {
		t.Error("Should error when no more resume values")
	}
}

func TestGetInterruptIndex(t *testing.T) {
	ctx := WithInterruptContext(context.Background())

	// Initial index should be 0
	idx := GetInterruptIndex(ctx)
	if idx != 0 {
		t.Errorf("Expected initial index 0, got %d", idx)
	}

	// Add resume value and use it
	AppendResumeValue(ctx, "test")
	Interrupt(ctx, "input")

	// Index should be 1
	idx = GetInterruptIndex(ctx)
	if idx != 1 {
		t.Errorf("Expected index 1, got %d", idx)
	}
}

func TestReset(t *testing.T) {
	ctx := WithInterruptContext(context.Background())

	// Add resume values and use them
	AppendResumeValue(ctx, "value")
	Interrupt(ctx, "input")

	// Reset
	Reset(ctx)

	// Index should be 0
	idx := GetInterruptIndex(ctx)
	if idx != 0 {
		t.Errorf("Expected index 0 after reset, got %d", idx)
	}

	// Resume values should be cleared
	values := GetResumeValues(ctx)
	if len(values) != 0 {
		t.Errorf("Expected 0 resume values after reset, got %d", len(values))
	}
}

func TestIsInterruptContext(t *testing.T) {
	// Check if context has interrupt
	ctx := WithInterruptContext(context.Background())
	if !IsInterruptContext(ctx) {
		t.Error("Context should be an interrupt context")
	}

	// Regular context should not be interrupt context
	regularCtx := t.Context()
	if IsInterruptContext(regularCtx) {
		t.Error("Regular context should not be an interrupt context")
	}
}

func TestAppendResumeValues(t *testing.T) {
	ctx := WithInterruptContext(context.Background())

	AppendResumeValue(ctx, "a")
	AppendResumeValue(ctx, "b")
	AppendResumeValue(ctx, "c")

	// Check values
	values := GetResumeValues(ctx)
	if len(values) != 3 {
		t.Errorf("Expected 3 resume values, got %d", len(values))
	}
}

func TestInterruptRequiresContext(t *testing.T) {
	ctx := context.Background()
	AppendResumeValue(ctx, "orphaned")
	if values := GetResumeValues(ctx); len(values) != 0 {
		t.Fatalf("resume values without an interrupt context = %v, want none", values)
	}
	if _, err := Interrupt(ctx, "input"); err != ErrMissingInterruptContext {
		t.Fatalf("Interrupt error = %v, want %v", err, ErrMissingInterruptContext)
	}
}
