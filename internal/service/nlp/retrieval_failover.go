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

package nlp

import (
	"context"
	"errors"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"

	"gorm.io/gorm"
)

// RetrievalFailoverTarget is a single group-backed model in a retrieval
// pipeline. TenantID is the tenant whose group membership may be retired when
// that model fails; the saved-search rerank case needs the search app's
// tenant, not the caller's.
type RetrievalFailoverTarget struct {
	ModelType entity.ModelType
	Ref       string
	TenantID  string
}

// RetrievalFailoverTargets lists every group-backed model independently. When
// both sides are groups, both are returned so each side can be flipped and
// cascaded on its own failure instead of disabling failover entirely.
func RetrievalFailoverTargets(embdRef, rerankRef, embdTenantID, rerankTenantID string) []RetrievalFailoverTarget {
	var targets []RetrievalFailoverTarget
	if _, ok := common.ParseGroupModelRef(embdRef); ok {
		targets = append(targets, RetrievalFailoverTarget{
			ModelType: entity.ModelTypeEmbedding, Ref: embdRef, TenantID: embdTenantID,
		})
	}
	if _, ok := common.ParseGroupModelRef(rerankRef); ok {
		targets = append(targets, RetrievalFailoverTarget{
			ModelType: entity.ModelTypeRerank, Ref: rerankRef, TenantID: rerankTenantID,
		})
	}
	return targets
}

// RetrievalModels holds the model pair used by one retrieval attempt.
type RetrievalModels struct {
	Embedding *models.EmbeddingModel
	Rerank    *models.RerankModel
}

// InvokeRetrievalWithFailover runs a retrieval attempt with one group failover
// layer per target. Layers are nested: the embedding layer (when present) wraps
// the rerank layer, and the innermost attempt invokes the pipeline with the
// models resolved by that layer. Each layer flips only its own model type and
// only on that side's sentinel error, so a rerank failure never retires an
// embedding member and vice versa. The pipeline is read-only, so replaying it
// on the next member is safe.
func InvokeRetrievalWithFailover(
	ctx context.Context,
	db *gorm.DB,
	targets []RetrievalFailoverTarget,
	resolve func(context.Context) (*RetrievalModels, error),
	invoke func(context.Context, *RetrievalModels) error,
) error {
	var run func(int, *RetrievalModels) error
	run = func(index int, resolved *RetrievalModels) error {
		if index == len(targets) {
			return invoke(ctx, resolved)
		}
		target := targets[index]
		return dao.InvokeWithGroupFailover(ctx, db, target.TenantID, target.ModelType, target.Ref,
			resolve, nil,
			func(innerCtx context.Context, models *RetrievalModels) error {
				return run(index+1, models)
			},
			func(models *RetrievalModels) string {
				if models == nil {
					return ""
				}
				if target.ModelType == entity.ModelTypeEmbedding {
					if models.Embedding == nil {
						return ""
					}
					return models.Embedding.ModelID
				}
				if models.Rerank == nil {
					return ""
				}
				return models.Rerank.ModelID
			},
			RetrievalFailoverCanRetry(target.ModelType))
	}
	return run(0, nil)
}

// RetrievalFailoverCanRetry gates a failover on per-sided error attribution.
func RetrievalFailoverCanRetry(modelType entity.ModelType) func(error) bool {
	var sideErr error
	switch modelType {
	case entity.ModelTypeEmbedding:
		sideErr = ErrEmbeddingModelSide
	case entity.ModelTypeRerank:
		sideErr = ErrRerankModelSide
	default:
		return func(error) bool { return false }
	}
	return func(err error) bool {
		return errors.Is(err, sideErr) && !models.IsRequestRejected(err)
	}
}
