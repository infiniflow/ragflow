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

//go:build !integration
// +build !integration

package service

import "testing"

func TestSystemServiceHealthzReportsUnhealthyDependencies(t *testing.T) {
	result, allOK := NewSystemService().Healthz(t.Context())
	if allOK {
		t.Fatal("allOK=true, want false without initialized dependencies")
	}
	if result.Status != "nok" {
		t.Fatalf("status=%q, want nok", result.Status)
	}
	if result.DB != "nok" || result.Redis != "nok" || result.DocEngine != "nok" || result.Storage != "nok" || result.MessageQueue != "nok" {
		t.Fatalf("unexpected health result: %+v", result)
	}
	if len(result.Meta) == 0 {
		t.Fatal("expected failure metadata")
	}
}
