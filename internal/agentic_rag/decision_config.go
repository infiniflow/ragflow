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
	"encoding/json"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/dao/transaction"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
)

// The judge used to be a process-wide singleton built from the environment.
// It is now resolved per run from what the operator configured in the UI:
//
//	chat.decision_id -> user_tenant.decision_id -> Tenant/system role default
//	-> the env-configured backend
//
// The env backend stays as the last step so an existing deployment keeps its
// behaviour until it configures a model in the UI, and so a run that carries no
// tenant at all (tests, CLI) still has a judge.

// decisionScope is the identity a judge decision is made for. It travels on the
// context for the same reason the intent does: the filter is called from deep
// inside the tool chain, and threading two more parameters through every
// signature would touch code that has nothing to do with the judge.
type decisionScope struct {
	tenantID string
	chatID   string
	userID   string
}

type decisionScopeContextKey struct{}

// withDecisionScope attaches the tenant/chat the run belongs to.
func withDecisionScope(ctx context.Context, tenantID, chatID string, userIDs ...string) context.Context {
	userID := ""
	if len(userIDs) > 0 {
		userID = strings.TrimSpace(userIDs[0])
	}
	return context.WithValue(ctx, decisionScopeContextKey{}, decisionScope{
		tenantID: strings.TrimSpace(tenantID),
		chatID:   strings.TrimSpace(chatID),
		userID:   userID,
	})
}

// decisionScopeFrom returns the run's scope, or the zero value when the caller
// published none.
func decisionScopeFrom(ctx context.Context) decisionScope {
	scope, _ := ctx.Value(decisionScopeContextKey{}).(decisionScope)
	return scope
}

// decisionConfigTTL bounds how long a resolved backend is reused.
//
// Short on purpose: an operator who just picked a decision model in the UI
// should not wait for a restart, but the filter runs once per result set, so an
// uncached resolution would be three database reads per judgement. Thirty
// seconds bounds the staleness to something a human does not notice while
// keeping the read count negligible.
const decisionConfigTTL = 30 * time.Second

type decisionConfigEntry struct {
	backend   *decisionBackend
	expiresAt time.Time
}

var (
	decisionConfigMu    sync.Mutex
	decisionConfigCache = map[string]*decisionConfigEntry{}
)

// resolveDecisionBackend returns the judge for this run.
//
// A run that configures no decision model falls back to the env-configured
// backend, which is what every existing deployment uses. An unconfigured
// tenant is therefore not "a call that fails": it is exactly the run it was
// before the UI existed.
func resolveDecisionBackend(ctx context.Context) *decisionBackend {
	scope := decisionScopeFrom(ctx)

	modelID := decisionModelIDFor(ctx, scope)
	if modelID == "" {
		return decisionBackendFromEnv()
	}

	// The cache key carries the tenant: a model id resolved for one tenant
	// carries that tenant's credential and endpoint, and the authorization
	// check only runs on a miss. Keyed by model id alone, a second
	// tenant that names the same id within the TTL would receive the first
	// tenant's backend without the check ever running.
	cacheKey := scope.tenantID + "\x00" + scope.userID + "\x00" + modelID

	decisionConfigMu.Lock()
	entry := decisionConfigCache[cacheKey]
	decisionConfigMu.Unlock()
	if entry != nil && time.Now().Before(entry.expiresAt) {
		return entry.backend
	}

	backend := buildDecisionBackendFromResolvedModel(ctx, scope, modelID, "")
	if backend == nil {
		// An explicit selection must not send evidence to an inaccessible provider.
		// Leave failures uncached so a repaired configuration takes effect.
		return nil
	}

	decisionConfigMu.Lock()
	decisionConfigCache[cacheKey] = &decisionConfigEntry{backend: backend, expiresAt: time.Now().Add(decisionConfigTTL)}
	decisionConfigMu.Unlock()
	return backend
}

// decisionModelIDFor resolves the configured model id: the chat's own override,
// the user's explicit choice, then Tenant and system role defaults.
func decisionModelIDFor(ctx context.Context, scope decisionScope) string {
	if dao.DB == nil {
		// No database at all (CLI, unit tests): there is no configuration to
		// read, and dereferencing the nil handle would turn that into a panic
		// inside a tool call rather than into the env fallback.
		return ""
	}
	if scope.chatID != "" {
		var chat entity.Chat
		if err := dao.DB.Where("id = ?", scope.chatID).First(&chat).Error; err == nil {
			if id := resolvedDecisionID(chat.TenantDecisionID, chat.DecisionID); id != "" {
				return id
			}
		}
	}
	if scope.tenantID != "" {
		membershipDAO := dao.NewUserTenantDAO()
		var membership *entity.UserTenant
		var err error
		if scope.userID != "" {
			membership, err = membershipDAO.FilterByUserIDAndTenantID(ctx, dao.DB, scope.userID, scope.tenantID)
		} else {
			membership, err = membershipDAO.GetOwnerByTenantID(ctx, dao.DB, scope.tenantID)
		}
		if err == nil && membership != nil {
			if id := resolvedDecisionID(membership.TenantDecisionID, membership.DecisionID); id != "" {
				return id
			}
			if id, roleErr := decisionRoleDefaultModelReference(ctx, dao.DB, scope.tenantID, membership); roleErr == nil && id != "" {
				return id
			} else if roleErr != nil {
				common.WarnCtx(ctx, "agentic_rag: load role default decision model", zap.Error(roleErr))
			}
		}
	}
	return ""
}

// resolvedDecisionID prefers the resolved tenant_model row id over the value the
// operator typed.
//
// DecisionID holds whatever the caller sent — typically the composite
// "name@provider@type" string — while TenantDecisionID holds the row id that
// string resolved to at save time, which is what the model lookup keys on. Older
// rows stored the row id in DecisionID, so that stays the fallback rather than
// being ignored.
func resolvedDecisionID(rowID, requested *string) string {
	if rowID != nil {
		if id := strings.TrimSpace(*rowID); id != "" {
			return id
		}
	}
	if requested != nil {
		return strings.TrimSpace(*requested)
	}
	return ""
}

// buildDecisionBackendFromModel turns a configured model row into a backend.
//
// The credential and endpoint live on the model's instance, not on the model
// row. Returns nil when the row is missing, has the wrong type, or the current
// run is not authorized to use it; those mean "configuration unavailable",
// not "the judge is down".
func buildDecisionBackendFromModel(ctx context.Context, scope decisionScope, modelID string) *decisionBackend {
	return buildDecisionBackendFromResolvedModel(ctx, scope, modelID, "")
}

// buildDecisionBackendFromResolvedModel is the group-aware core. memberID is the
// concrete tenant_model row the backend came from when modelID is a gp- group
// reference; the failover loop uses it to retire exactly that member. A plain
// model ID leaves it empty, which keeps failover a no-op for non-group mounts.
func buildDecisionBackendFromResolvedModel(ctx context.Context, scope decisionScope, modelID, memberID string) *decisionBackend {
	if dao.DB == nil {
		return nil
	}

	var model entity.TenantModel
	var instance entity.TenantModelInstance
	var provider entity.TenantModelProvider
	if groupID, ok := common.ParseGroupModelRef(modelID); ok {
		if err := authorizeDecisionModelGroupUse(ctx, scope, groupID); err != nil {
			common.WarnCtx(ctx, "agentic_rag: decision model group is not accessible",
				zap.String("group_id", groupID), zap.Error(err))
			return nil
		}
		members, err := transaction.ListActiveGroupMembers(ctx, dao.DB, groupID, entity.ModelTypeDecision)
		if err != nil {
			common.WarnCtx(ctx, "agentic_rag: list decision model group members",
				zap.String("group_id", groupID), zap.Error(err))
			return nil
		}
		for _, candidate := range members {
			if candidate == nil || !entity.ModelType(candidate.ModelType).Has(entity.ModelTypeDecision) {
				continue
			}
			var candidateInstance entity.TenantModelInstance
			if err := dao.DB.Where("id = ? AND status = ?", candidate.InstanceID, "active").First(&candidateInstance).Error; err != nil {
				continue
			}
			var candidateProvider entity.TenantModelProvider
			if err := dao.DB.Where("id = ?", candidate.ProviderID).First(&candidateProvider).Error; err != nil {
				continue
			}
			if candidate.ProviderID != candidateProvider.ID || candidate.InstanceID != candidateInstance.ID || candidateInstance.ProviderID != candidateProvider.ID {
				continue
			}
			if err := authorizeDecisionModelUse(ctx, scope, &candidateProvider, &candidateInstance, candidate); err != nil {
				continue
			}
			model, instance, provider = *candidate, candidateInstance, candidateProvider
			modelID, memberID = candidate.ID, candidate.ID
			break
		}
		if model.ID == "" {
			common.WarnCtx(ctx, "agentic_rag: decision model group has no accessible active member",
				zap.String("group_id", groupID))
			return nil
		}
	} else {
		if err := dao.DB.Where("id = ? AND status = ?", modelID, "active").First(&model).Error; err != nil {
			common.WarnCtx(ctx, "agentic_rag: configured decision model not found",
				zap.String("model_id", modelID), zap.Error(err))
			return nil
		}
		if !entity.ModelType(model.ModelType).Has(entity.ModelTypeDecision) {
			common.WarnCtx(ctx, "agentic_rag: configured model is not a decision model",
				zap.String("model_id", modelID), zap.Int("model_type", model.ModelType))
			return nil
		}
		if err := dao.DB.Where("id = ? AND status = ?", model.InstanceID, "active").First(&instance).Error; err != nil {
			common.WarnCtx(ctx, "agentic_rag: active decision model instance not found",
				zap.String("instance_id", model.InstanceID), zap.Error(err))
			return nil
		}
		if err := dao.DB.Where("id = ?", instance.ProviderID).First(&provider).Error; err != nil {
			common.WarnCtx(ctx, "agentic_rag: decision model provider is missing",
				zap.String("model_id", modelID), zap.String("tenant_id", scope.tenantID), zap.Error(err))
			return nil
		}
		if err := authorizeDecisionModelUse(ctx, scope, &provider, &instance, &model); err != nil {
			common.WarnCtx(ctx, "agentic_rag: decision model is not accessible",
				zap.String("model_id", modelID), zap.String("tenant_id", scope.tenantID), zap.Error(err))
			return nil
		}
	}
	if model.ProviderID != provider.ID || model.InstanceID != instance.ID || instance.ProviderID != provider.ID {
		common.WarnCtx(ctx, "agentic_rag: decision model/provider/instance relationship is inconsistent",
			zap.String("model_id", model.ID), zap.String("instance_id", instance.ID), zap.String("provider_id", provider.ID))
		return nil
	}

	var extra map[string]string
	if instance.Extra != "" {
		if err := json.Unmarshal([]byte(instance.Extra), &extra); err != nil {
			common.WarnCtx(ctx, "agentic_rag: decision model instance has unreadable extra",
				zap.String("instance_id", instance.ID), zap.Error(err))
			return nil
		}
	}
	baseURL := strings.TrimSpace(extra["base_url"])
	key := strings.TrimSpace(instance.APIKey)
	driver, err := models.GetPreconfiguredDriver(provider.ProviderName, baseURL)
	if err != nil {
		common.WarnCtx(ctx, "agentic_rag: decision provider cannot be resolved",
			zap.String("provider", provider.ProviderName), zap.Error(err))
		return nil
	}

	info := &models.ModelInfo{
		TenantID:      provider.TenantID,
		Name:          model.ModelName,
		ProviderName:  provider.ProviderName,
		InstanceID:    instance.ID,
		InstanceName:  instance.InstanceName,
		ModelTypes:    []string{"decision"},
		ProductType:   "decision",
		IsSavedConfig: true,
	}
	backend := newDecisionBackendWithInfo(baseURL, key, model.ModelName, info)
	backend.driver = driver
	backend.providerName = provider.ProviderName
	backend.instanceID = instance.ID
	backend.memberID = memberID
	backend.apiConfig.Region = new(extra["region"])
	backend.apiConfig.BaseURL = new(baseURL)
	common.InfoCtx(ctx, "agentic_rag: decision model resolved from configuration",
		zap.String("model_id", modelID),
		zap.String("model_name", model.ModelName),
		zap.String("instance", instance.InstanceName),
		zap.String("provider_id", instance.ProviderID),
		zap.String("chat_id", scope.chatID),
		zap.String("tenant_id", scope.tenantID))
	return backend
}
