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

//go:build !desktop

package service

import (
	"strings"
	"testing"
)

func TestAgenticOnDeltaKeepsSingleThinkBlockAcrossEmptyDeltas(t *testing.T) {
	var emitted []AsyncChatResult
	var reasoning strings.Builder
	onDelta, closeThinking := newAgenticOnDelta(func(r AsyncChatResult) bool {
		emitted = append(emitted, r)
		return true
	}, &reasoning)

	onDelta("", "Checking doc A.")
	onDelta("", "") // tool-call-only chunk between ReAct rounds
	onDelta("", "Checking doc B.")
	onDelta("", "")
	onDelta("Final answer.", "")
	closeThinking()

	want := []AsyncChatResult{
		{StartToThink: true},
		{Reasoning: "Checking doc A."},
		{Reasoning: "Checking doc B."},
		{EndToThink: true},
		{Answer: "Final answer."},
	}
	if len(emitted) != len(want) {
		t.Fatalf("emitted %d chunks, want %d: %+v", len(emitted), len(want), emitted)
	}
	for i := range want {
		if emitted[i].StartToThink != want[i].StartToThink ||
			emitted[i].EndToThink != want[i].EndToThink ||
			emitted[i].Reasoning != want[i].Reasoning ||
			emitted[i].Answer != want[i].Answer {
			t.Errorf("emitted[%d] = %+v, want %+v", i, emitted[i], want[i])
		}
	}
	if reasoning.String() != "Checking doc A.Checking doc B." {
		t.Errorf("reasoning = %q", reasoning.String())
	}
}

func TestAgenticOnDeltaCloseThinkingEndsUnclosedBlock(t *testing.T) {
	var emitted []AsyncChatResult
	var reasoning strings.Builder
	onDelta, closeThinking := newAgenticOnDelta(func(r AsyncChatResult) bool {
		emitted = append(emitted, r)
		return true
	}, &reasoning)

	onDelta("", "Partial thought")
	onDelta("", "")
	closeThinking()
	closeThinking()

	if len(emitted) != 3 || !emitted[0].StartToThink || emitted[1].Reasoning != "Partial thought" || !emitted[2].EndToThink {
		t.Fatalf("unexpected emitted sequence: %+v", emitted)
	}
}
