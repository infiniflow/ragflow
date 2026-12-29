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

//go:build !desktop

package task

import (
	"context"

	"ragflow/internal/entity/models"
)

// Server builds keep their existing embedding retry/cooldown behavior without
// AIMD window admission or batch splitting.

func acquireEmbedAdmission(context.Context, providerQuotaKey) func(error) {
	return func(error) {}
}

func embedBatchWithLimitAdmission(
	ctx context.Context,
	_ providerQuotaKey,
	texts []string,
	run func(context.Context, []string) ([]models.EmbeddingData, int, error),
) ([]models.EmbeddingData, int, error) {
	return run(ctx, texts)
}
