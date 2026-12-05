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

// aux_chat_failover.go — group failover for auxiliary chat calls.
//
// Auxiliary LLM calls — metadata filtering, keyword extraction, question
// translation, related-question generation, memory extraction — resolve one
// chat model up front and issue a single ChatWithMessages call. When the
// resolved reference is a gp- model group, a member failure must flip that
// member inactive and retry on the next member instead of surfacing the
// failure or silently degrading the feature.
package service

import (
	"context"
	"fmt"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/permission"

	"go.uber.org/zap"
)

// ChatModelRef identifies the chat model an auxiliary LLM call runs on, in a
// form that also carries the gp- group reference the shared failover keys on.
type ChatModelRef struct {
	TenantID string

	// Ref is a gp-<group_id> reference, a tenant model id, a composite model
	// name, or "" for the tenant's default chat model. A non-empty Ref that
	// fails to resolve falls back to the tenant default.
	Ref string

	// Model is an optional pre-resolved first attempt: the first resolve
	// reuses it and later attempts rebuild from Ref. Set by call sites that
	// already resolved the model for another purpose, and by tests.
	Model *modelModule.ChatModel

	// Factory builds the model; nil falls back to NewModelFactory().
	Factory *ModelFactory
}

// Resolve returns the model for the first attempt: the pre-resolved one when
// present, otherwise a fresh lookup via Build.
func (r *ChatModelRef) Resolve(ctx context.Context) (*modelModule.ChatModel, error) {
	if r == nil {
		return nil, fmt.Errorf("chat model is not configured")
	}
	if r.Model != nil {
		model := r.Model
		r.Model = nil // one-shot: later attempts rebuild from Ref
		return model, nil
	}
	return r.Build(ctx)
}

// Build re-resolves the model from scratch, so a gp- reference whose current
// member was just flipped inactive resolves to the next active member. A
// non-empty non-group reference that fails to resolve falls back to the
// tenant default. A gp- reference that fails to resolve propagates the error:
// the group has no usable member, and silently running on an out-of-group
// default would hide the outage and bypass the group's model policy.
func (r *ChatModelRef) Build(ctx context.Context) (*modelModule.ChatModel, error) {
	if r == nil {
		return nil, fmt.Errorf("chat model is not configured")
	}
	factory := r.Factory
	if factory == nil {
		factory = NewModelFactory()
	}
	modelCtx := permission.WithTenantID(ctx, r.TenantID)
	if ref := strings.TrimSpace(r.Ref); ref != "" {
		model, err := factory.NewChatModel(modelCtx, ref)
		if err == nil {
			return model, nil
		}
		if _, isGroup := common.ParseGroupModelRef(ref); isGroup {
			return nil, err
		}
		common.Warn("Failed to resolve chat model; falling back to tenant default",
			zap.String("model_ref", ref), zap.Error(err))
	}
	return factory.NewDefaultChatModel(modelCtx)
}

// failoverRef returns the reference the gp- failover keys on. A default-model
// call site (empty Ref, tenant known) resolves the tenant's configured default
// reference so a gp- default fails over too. A model-only ref with no tenant
// carries no resolvable default and no failover information.
func (r *ChatModelRef) failoverRef(ctx context.Context) string {
	if r == nil {
		return ""
	}
	if ref := strings.TrimSpace(r.Ref); ref != "" {
		return ref
	}
	if strings.TrimSpace(r.TenantID) == "" {
		return ""
	}
	factory := r.Factory
	if factory == nil {
		factory = NewModelFactory()
	}
	ref, err := factory.defaultModelReference(permission.WithTenantID(ctx, r.TenantID), entity.ModelTypeChat)
	if err != nil {
		return ""
	}
	return ref
}

// Invoke runs one auxiliary chat invocation under the shared gp- group
// failover orchestration: resolve, invoke, flip the failed member inactive,
// re-resolve, retry. Non-group references degrade to a single resolve+invoke.
func (r *ChatModelRef) Invoke(ctx context.Context, invoke func(context.Context, *modelModule.ChatModel) error) error {
	if r == nil {
		return fmt.Errorf("chat model is not configured")
	}
	return dao.InvokeWithGroupFailover(ctx, dao.DB, r.TenantID, entity.ModelTypeChat, r.failoverRef(ctx),
		r.Resolve, r.Build, invoke, func(m *modelModule.ChatModel) string { return m.ModelID },
		AuxChatFailoverCanRetry)
}

// AuxChatFailoverCanRetry gates the gp- flip for auxiliary chat calls: a
// request-level rejection (4xx without 408/429, e.g. context-window overflow
// or an invalid payload) fails identically on every group member and must not
// flip a member inactive; every other failure may flip.
func AuxChatFailoverCanRetry(err error) bool {
	return err != nil && !modelModule.IsRequestRejected(err)
}
