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

package component

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/dao"
	"ragflow/internal/entity"

	"gorm.io/gorm"
)

// scoredSwitchTarget is one resolved scoring-model target. memberID identifies
// the tenant_model row that served the attempt so the failover orchestrator can
// retire exactly that member when the reference is a gp- group.
type scoredSwitchTarget struct {
	modelID  string
	driver   string
	apiKey   string
	baseURL  string
	memberID string
}

func resolveScoredSwitchTarget(ctx context.Context, db *gorm.DB, modelRef, driver, apiKey, baseURL string) (scoredSwitchTarget, error) {
	modelID, resolvedDriver, resolvedKey, resolvedBaseURL, memberID, err := resolveTypedModelRef(
		ctx, db, entity.ModelTypeScoring, modelRef, driver, apiKey, baseURL,
	)
	if err != nil {
		return scoredSwitchTarget{}, err
	}
	return scoredSwitchTarget{
		modelID:  modelID,
		driver:   resolvedDriver,
		apiKey:   resolvedKey,
		baseURL:  resolvedBaseURL,
		memberID: memberID,
	}, nil
}

// scoredSwitchTenantID reads the tenant id from the canvas state so the
// failover orchestrator can retire a failed group member. resolveGroupModelRef
// reads the same value; a missing tenant simply disables flipping.
func scoredSwitchTenantID(ctx context.Context) string {
	state, err := runtime.GetStateFromContext(ctx)
	if err != nil || state == nil {
		return ""
	}
	tid, _ := state.GetSysString("tenant_id")
	return strings.TrimSpace(tid)
}

// scoringRequestError marks an error that came from the model HTTP request
// itself (transport failure or non-2xx status), as opposed to local validation
// or response parsing. Only these errors are failover-eligible.
type scoringRequestError struct {
	err    error
	status int // 0 for transport errors
}

func (e *scoringRequestError) Error() string { return e.err.Error() }
func (e *scoringRequestError) Unwrap() error { return e.err }

// postScoringCall performs one scoring request and wraps transport/status
// failures so scoringFailoverCanRetry can classify them. Local construction and
// response-parsing errors are returned as-is and never trigger a flip.
func (c *ScoredSwitchComponent) postScoringCall(ctx context.Context, call scoringCall, apiKey string) ([]byte, error) {
	body, status, err := c.posterOrDefault().Post(ctx, call)
	if err != nil {
		// Keep the response status when the body read fails: a broken body on a
		// 4xx is still a rejected payload and must not flip the group member.
		return nil, &scoringRequestError{
			err:    fmt.Errorf("component: ScoredSwitch: model request failed: %w", err),
			status: status,
		}
	}
	if status < 200 || status >= 300 {
		return nil, &scoringRequestError{
			err:    fmt.Errorf("component: ScoredSwitch: %w", statusError(status, body, apiKey)),
			status: status,
		}
	}
	return body, nil
}

// scoringFailoverCanRetry mirrors the decision failover policy: a member-health
// failure (401/402/403), transport error, or anything except a rejected payload
// (400/413/422) is worth replaying on another member. Local validation and
// response-parsing errors are not request failures and never flip.
func scoringFailoverCanRetry(err error) bool {
	var reqErr *scoringRequestError
	if !errors.As(err, &reqErr) {
		return false
	}
	switch reqErr.status {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return false
	default:
		return true
	}
}

// invokeWithScoringFailover wraps one scoring invocation in the shared group
// failover orchestration. modelRef is the original reference as configured; a
// gp- group is re-resolved after each retryable failure so the next active
// member is tried.
func (c *ScoredSwitchComponent) invokeWithScoringFailover(
	ctx context.Context,
	db *gorm.DB,
	p scoredSwitchParam,
	caps scoringCapabilities,
	inputs map[string]any,
) (map[string]any, error) {
	modelRef := p.ModelID
	if strings.TrimSpace(modelRef) == "" {
		return nil, &ParamError{Field: "model_id", Reason: "required"}
	}
	var out map[string]any
	err := dao.InvokeWithGroupFailover(
		ctx, db, scoredSwitchTenantID(ctx), entity.ModelTypeScoring, modelRef,
		func(ctx context.Context) (scoredSwitchTarget, error) {
			return resolveScoredSwitchTarget(ctx, db, modelRef, p.Driver, p.APIKey, p.BaseURL)
		},
		nil,
		func(ctx context.Context, target scoredSwitchTarget) error {
			if strings.TrimSpace(target.modelID) == "" {
				return &ParamError{Field: "model_id", Reason: "required"}
			}
			attempt := p
			attempt.ModelID = target.modelID
			attempt.Driver = target.driver
			attempt.APIKey = target.apiKey
			attempt.BaseURL = target.baseURL
			var ierr error
			if caps.Fields {
				out, ierr = c.invokeFields(ctx, attempt, caps, inputs)
			} else {
				out, ierr = c.invokeChoice(ctx, attempt, caps, inputs)
			}
			return ierr
		},
		func(t scoredSwitchTarget) string { return t.memberID },
		scoringFailoverCanRetry,
	)
	if err != nil {
		return nil, err
	}
	return out, nil
}
