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
	"testing"
	"time"
)

func TestDecorateMemoryMessageTimes(t *testing.T) {
	message := map[string]interface{}{
		"valid_at":       "2026-12-16 03:37:27",
		"valid_at_flt":   float64(1797392247),
		"invalid_at":     memoryOpenEndText,
		"invalid_at_flt": float64(memoryOpenEndEpochSeconds),
		"forget_at":      "None",
	}
	decorateMemoryMessageTimes(message)

	if got, want := message["valid_at_time"], int64(1797392247*1000); got != want {
		t.Fatalf("valid_at_time = %v, want %d", got, want)
	}
	if _, ok := message["invalid_at_time"]; ok {
		t.Fatalf("open-ended invalid_at must not emit invalid_at_time: %v", message["invalid_at_time"])
	}
	if _, ok := message["forget_at_time"]; ok {
		t.Fatalf("None forget_at must not emit forget_at_time: %v", message["forget_at_time"])
	}

	local := time.Date(2026, 12, 16, 11, 37, 27, 0, time.Local)
	fallback := map[string]interface{}{
		"valid_at":  local.Format(memoryTimeLayout),
		"forget_at": local.Format(memoryTimeLayout),
	}
	decorateMemoryMessageTimes(fallback)

	if got, want := fallback["valid_at_time"], local.UnixMilli(); got != want {
		t.Fatalf("fallback valid_at_time = %v, want %d", got, want)
	}
	if got, want := fallback["forget_at_time"], local.UnixMilli(); got != want {
		t.Fatalf("fallback forget_at_time = %v, want %d", got, want)
	}
}

func TestParseMemoryProgressEvents(t *testing.T) {
	first := time.Date(2026, 12, 16, 11, 37, 27, 0, time.Local)
	second := first.Add(time.Second)
	events := parseMemoryProgressEvents(
		first.Format(memoryTimeLayout) + " Prepared conversation.\n" +
			second.Format(memoryTimeLayout) + " Extracted 2 messages.",
	)
	if len(events) != 2 {
		t.Fatalf("events = %#v, want 2", events)
	}
	if events[0]["ts"] != first.UnixMilli() || events[0]["message"] != "Prepared conversation." {
		t.Fatalf("first event = %#v", events[0])
	}
	if events[1]["ts"] != second.UnixMilli() || events[1]["message"] != "Extracted 2 messages." {
		t.Fatalf("second event = %#v", events[1])
	}
}
