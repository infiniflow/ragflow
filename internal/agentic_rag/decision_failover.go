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

package agentic_rag

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"ragflow/internal/agentic_rag/decisionhead"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
)

// judgeDecisionWithFailover is the failover-aware form of the decisionJudge
// dispatch point. A configured decision model that is a gp- group resolves to
// the group's first active decision member; a member-health failure retires
// that exact member (in the group membership table, never tenant_model.status)
// and re-resolves until a member answers or the group runs out. A rejected
// payload (400/413/422) never flips — replaying it on another member cannot
// help — and a plain model id keeps the single resolve + single invoke path.
//
// The verdicts always keep passages the judge never ruled on: on exhaustion
// the final attempt's verdicts are returned, and any earlier failed attempt's
// partial verdicts are discarded because each attempt rebuilds them.
func judgeDecisionWithFailover(ctx context.Context, question string, segments []string) []decisionhead.Verdict {
	scope := decisionScopeFrom(ctx)
	ref := decisionModelIDFor(ctx, scope)
	if _, isGroup := common.ParseGroupModelRef(ref); !isGroup {
		// Plain model id (or no configured model): keep the original dispatch,
		// including the cached env-backend resolution. There is no group to
		// fail over to, so a flip would be meaningless.
		if b := resolveDecisionBackend(ctx); b.available() {
			return b.judge(ctx, question, segments)
		}
		return decisionhead.Judge(ctx, question, segments)
	}

	resolve := func(c context.Context) (*decisionBackend, error) {
		// Resolve fresh on every attempt: after a flip the cached backend would
		// still point at the retired member, so the retry would re-invoke the
		// same failing endpoint (the stale-cache trap the extractor hit).
		backend := buildDecisionBackendFromResolvedModel(c, scope, ref, "")
		if backend == nil {
			return nil, fmt.Errorf("agentic_rag: decision model %q is not usable", ref)
		}
		return backend, nil
	}

	var verdicts []decisionhead.Verdict
	err := dao.InvokeWithGroupFailover(
		ctx, dao.DB, scope.tenantID, entity.ModelTypeDecision, ref,
		resolve, nil,
		func(c context.Context, backend *decisionBackend) error {
			var invokeErr error
			verdicts, invokeErr = backend.judgeWithError(c, question, segments)
			return invokeErr
		},
		func(backend *decisionBackend) string {
			if backend == nil {
				return ""
			}
			return backend.memberID
		},
		decisionFailoverCanRetry,
	)
	if err != nil {
		common.WarnCtx(ctx, "agentic_rag: decision judge failover ended without a verdict, passages kept",
			zap.String("decision_ref", ref), zap.Error(err))
	}
	if verdicts == nil {
		// Resolution never produced a backend: preserve the old dispatch's
		// fallback to the local head rather than returning no verdicts.
		return decisionhead.Judge(ctx, question, segments)
	}
	return verdicts
}

// decisionFailoverCanRetry mirrors the other model chains: a member-health
// failure (401/402/403) is worth replaying on another member, while a rejected
// payload (400/413/422) is not. Unclassified errors stay flip-eligible, the
// conservative default everywhere else in the codebase.
func decisionFailoverCanRetry(err error) bool {
	return err != nil && !models.IsRequestRejected(err)
}
