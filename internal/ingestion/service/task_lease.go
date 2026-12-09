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
	"context"
	"errors"
	"fmt"
	"time"

	"ragflow/internal/common"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	taskLeaseKeyPrefix        = "ingestion:execution-lease:"
	taskLeaseTTL              = 30 * time.Second
	taskLeaseRenewInterval    = 5 * time.Second
	taskLeaseOperationTimeout = 3 * time.Second
)

var errTaskLeaseLost = errors.New("ingestion execution lease lost")

var renewTaskLease = redis.NewScript(`
	if redis.call('GET', KEYS[1]) == ARGV[1] then
		return redis.call('PEXPIRE', KEYS[1], ARGV[2])
	end
	return 0
`)

var releaseTaskLease = redis.NewScript(`
	if redis.call('GET', KEYS[1]) == ARGV[1] then
		return redis.call('DEL', KEYS[1])
	end
	return 0
`)

// tryTaskLease serializes document execution and stale-task recovery across
// ingestors. Its context is canceled as soon as ownership cannot be confirmed.
func (e *Ingestor) tryTaskLease(ctx context.Context, taskID string) (context.Context, func(), error) {
	client := e.taskLeaseClient
	if client == nil {
		// Production ingestors require Kvrocks. Unit tests that exercise only
		// the task state machine may construct an ingestor without it.
		return ctx, func() {}, nil
	}
	key := taskLeaseKeyPrefix + taskID
	token := uuid.NewString()
	claimCtx, cancelClaim := context.WithTimeout(ctx, taskLeaseOperationTimeout)
	acquired, err := client.SetNX(claimCtx, key, token, taskLeaseTTL).Result()
	cancelClaim()
	if err != nil || !acquired {
		return nil, nil, err
	}

	leaseCtx, loseLease := context.WithCancelCause(ctx)
	// Continue renewing through graceful shutdown until the owner finishes
	// settling its message or the process exits.
	renewCtx, stopRenewing := context.WithCancel(context.WithoutCancel(ctx))
	renewed := make(chan struct{})
	go func() {
		defer close(renewed)
		ticker := time.NewTicker(taskLeaseRenewInterval)
		defer ticker.Stop()
		for {
			select {
			case <-renewCtx.Done():
				return
			case <-ticker.C:
				opCtx, cancel := context.WithTimeout(renewCtx, taskLeaseOperationTimeout)
				count, err := renewTaskLease.Run(opCtx, client, []string{key}, token, taskLeaseTTL.Milliseconds()).Int64()
				cancel()
				if renewCtx.Err() != nil {
					return
				}
				if err != nil || count != 1 {
					loseLease(errTaskLeaseLost)
					if err != nil {
						common.Warn(fmt.Sprintf("renew ingestion execution lease for task %s: %v", taskID, err))
					} else {
						common.Warn(fmt.Sprintf("ingestion execution lease lost for task %s", taskID))
					}
					return
				}
			}
		}
	}()
	return leaseCtx, func() {
		stopRenewing()
		<-renewed
		defer loseLease(context.Canceled)
		opCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), taskLeaseOperationTimeout)
		defer cancel()
		if err := releaseTaskLease.Run(opCtx, client, []string{key}, token).Err(); err != nil {
			common.Warn(fmt.Sprintf("release ingestion execution lease for task %s: %v", taskID, err))
		}
	}, nil
}
