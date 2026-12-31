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

//go:build desktop && darwin

package syncer

import "testing"

func TestWithBackgroundThreadPriorityRestoresPriority(t *testing.T) {
	done := make(chan string, 1)
	go func() {
		orig := currentDarwinThreadPriority()
		ran := false
		var lowered int
		withBackgroundThreadPriority(func() {
			ran = true
			lowered = currentDarwinThreadPriority()
		})
		after := currentDarwinThreadPriority()
		switch {
		case !ran:
			done <- "callback did not run"
		case orig == 0:
			// Unspecified QoS threads are left untouched; still expect restore to orig.
			if after != orig {
				done <- "priority changed on unspecified-qos thread"
			} else {
				done <- ""
			}
		case lowered != 17: // QOS_CLASS_UTILITY = 17 (or orig already lower, best-effort)
			if orig > 17 {
				done <- "QoS was not lowered to UTILITY"
			} else if after != orig {
				done <- "original QoS was not restored"
			} else {
				done <- ""
			}
		case after != orig:
			done <- "original QoS was not restored after lowering"
		default:
			done <- ""
		}
	}()
	if msg := <-done; msg != "" {
		t.Fatal(msg)
	}
}
