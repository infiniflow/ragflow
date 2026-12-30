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

// Package kvrockstest provides isolated Kvrocks clients for unit tests.
package kvrockstest

import (
	"testing"

	"github.com/alicebob/miniredis/v2"

	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/server/config"
)

// New starts miniredis and closes both the client and server after the test.
func New(t testing.TB) (*miniredis.Miniredis, *kvrocks.Client) {
	t.Helper()
	redis := miniredis.RunT(t)
	addr := redis.Server().Addr()
	kv, err := kvrocks.Dial(t.Context(), config.KvrocksConfig{Host: addr.IP.String(), Port: addr.Port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { kv.GetClient().Close() })
	return redis, kv
}
