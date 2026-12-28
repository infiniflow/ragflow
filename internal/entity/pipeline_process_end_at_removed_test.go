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

package entity

import (
	"reflect"
	"testing"
)

// TestPipelineOperationLogHasNoProcessEndAtField guards that the process_end_at
// column/field was fully removed. The authoritative end time is recovered from
// ProcessBeginAt + ProcessDuration, so the struct must not carry a ProcessEndAt
// field at all (neither persisted nor in-memory). This prevents the field from
// being silently re-introduced.
func TestPipelineOperationLogHasNoProcessEndAtField(t *testing.T) {
	typ := reflect.TypeOf(PipelineOperationLog{})
	if _, ok := typ.FieldByName("ProcessEndAt"); ok {
		t.Fatalf("PipelineOperationLog must not have a ProcessEndAt field; remove it entirely")
	}
}
