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

//go:build !ee

package service

import (
	"context"
	"ragflow/internal/common"
)

// shouldRetireWorker and retireIdleWorker are no-ops in the community build:
// the worker pool keeps its fixed startup size and the dispatcher never
// retires an idle worker.
func (e *Ingestor) shouldRetireWorker(*worker) bool { return false }
func (e *Ingestor) retireIdleWorker(*worker) bool   { return false }
func (e *Ingestor) onWorkerExit(*worker)            {}
func (e *Ingestor) startWorkerScaling()             {}

// StopScalingReconciler is a no-op in the community build: there is no
// self-heal loop to join.
func StopScalingReconciler(*Ingestor) {}

func (e *Ingestor) handleReembeddingTask(_ context.Context, _ common.TaskHandle, _ *Heartbeat) bool {
	return false
}
