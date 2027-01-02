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

//go:build cgo

package native

import (
	"os"
	"path/filepath"
	"testing"
)

var (
	_ InferenceSession = (*session)(nil)
	_ InferenceSession = (*recSession)(nil)
)

func TestSessionIsPoisoned(t *testing.T) {
	s := &session{}
	if s.IsPoisoned() {
		t.Fatal("fresh session must not be poisoned")
	}
	s.markPoisoned()
	if !s.IsPoisoned() {
		t.Fatal("markPoisoned must set IsPoisoned")
	}
	r := &recSession{}
	if r.IsPoisoned() {
		t.Fatal("fresh rec session must not be poisoned")
	}
}

func TestNewSessionCPUSmoke(t *testing.T) {
	if err := InitORT(); err != nil {
		t.Fatalf("InitORT: %v", err)
	}
	modelDir := os.Getenv("MODEL_DIR")
	if modelDir == "" {
		t.Skip("set MODEL_DIR to run session creation smoke")
	}
	sess, err := NewSession(filepath.Join(modelDir, modelFileLayout), "images",
		[]int64{1, 3, dlaInputSize, dlaInputSize}, "output0")
	if err != nil {
		t.Fatalf("NewSession(cpu): %v", err)
	}
	sess.Destroy()
}
