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

//go:build integration

package kvrocks

import (
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"ragflow/internal/common"
)

func TestChatTurnLease(t *testing.T) {
	addr := os.Getenv("RAGFLOW_CHAT_TEST_KVROCKS")
	if addr == "" {
		t.Skip("Kvrocks required")
	}
	r := &Client{client: redis.NewClient(&redis.Options{Addr: addr}), luaDeleteIfEqual: redis.NewScript(luaDeleteIfEqualScript)}
	defer r.client.Close()
	ctx := t.Context()
	key := "chat:turn:" + common.GenerateToken()
	if ok, err := r.SetNX(ctx, key, "owner1", time.Minute); !ok || err != nil {
		t.Fatal(err)
	}
	if ok, err := r.UpdateLease(ctx, key, "owner1", 0); !ok || err != nil {
		t.Fatal(err)
	}
	if ok, err := r.SetNX(ctx, key, "owner2", time.Minute); !ok || err != nil {
		t.Fatal(err)
	}
	for _, duration := range []time.Duration{time.Minute, 0} {
		if ok, err := r.UpdateLease(ctx, key, "owner1", duration); ok || err != nil {
			t.Fatalf("stale owner: %v, %v", ok, err)
		}
		if ok, err := r.UpdateLease(ctx, key, "owner2", duration); !ok || err != nil {
			t.Fatalf("new owner: %v, %v", ok, err)
		}
	}
}
