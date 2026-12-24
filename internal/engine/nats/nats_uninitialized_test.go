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

package nats

import (
	"strings"
	"testing"
)

// An engine whose Init failed (or was never called) must return errors from
// its public methods instead of panicking on nil fields. Regression test for
// the nil-deref panic at PublishTask: the server bootstrap only logs message
// queue init failures, so a half-initialized engine stays registered
// process-wide and every later task publish crashed the caller.
func TestUninitializedEngineMethodsReturnErrors(t *testing.T) {
	// Nothing listens on this port; Init() is deliberately not called so the
	// engine keeps its zero-value (nil) connection, jetstream and consumer.
	e := NewNatsEngine("127.0.0.1", 1)

	if err := e.PublishTask("tasks.RAGFLOW", []byte("{}")); err == nil || !strings.Contains(err.Error(), "not properly initialized") {
		t.Fatalf("PublishTask on uninitialized engine: err = %v, want 'not properly initialized'", err)
	}

	if _, err := e.PullMessages(t.Context(), 1); err == nil || !strings.Contains(err.Error(), "not properly initialized") {
		t.Fatalf("PullMessages on uninitialized engine: err = %v, want 'not properly initialized'", err)
	}

	if _, err := e.ShowMessageQueue(); err == nil || !strings.Contains(err.Error(), "not properly initialized") {
		t.Fatalf("ShowMessageQueue on uninitialized engine: err = %v, want 'not properly initialized'", err)
	}

	if status := e.CheckStatus(); !strings.Contains(status, "not properly initialized") {
		t.Fatalf("CheckStatus on uninitialized engine = %q, want 'not properly initialized'", status)
	}
}
