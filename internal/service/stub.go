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
	"fmt"
	"strings"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	serverconfig "ragflow/internal/server/config"

	"gorm.io/gorm"
)

func syncPruneIdentityPolicy(ctx context.Context, _ SyncTaskContext) (SyncIdentityPolicy, error) {
	return SyncIdentityPolicyFromContext(ctx), nil
}

func init() {
	resolveModelListTenantForAccessUser = resolveCommunityModelListTenantForAccessUser
}

func resolveCommunityModelListTenantForAccessUser(ctx context.Context, requestedTenantID, accessUserID string) (string, error) {
	accessUserID = strings.TrimSpace(accessUserID)
	if accessUserID == "" {
		return requestedTenantID, nil
	}
	currentUserID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	if currentUserID == "" {
		return "", permission.ErrUnauthenticated
	}
	ownerMembership, err := dao.NewUserTenantDAO().GetOwnerByUserID(ctx, dao.DB, accessUserID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			return "", permission.ErrResourceNotFound
		}
		return "", err
	}
	if _, err := dao.NewUserTenantDAO().FilterByUserIDAndTenantID(ctx, dao.DB, currentUserID, ownerMembership.TenantID); err != nil {
		if dao.IsNotFoundErr(err) {
			return "", permission.ErrResourceNotFound
		}
		return "", err
	}
	return ownerMembership.TenantID, nil
}

func checkAgentSessionDeleteAccess(ctx context.Context, agentID string) (string, bool, error) {
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{
		Kind: permission.ResourceKindCanvas,
		ID:   agentID,
	}, permission.OperationUse); err != nil {
		return "", false, err
	}
	return permission.UserIDFromContext(ctx), true, nil
}

func checkAgentDeleteAccess(ctx context.Context, canvasID string) error {
	return permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{
		Kind: permission.ResourceKindCanvas,
		ID:   canvasID,
	}, permission.OperationDelete)
}

func documentWriteOperations(datasetOperation, documentOperation permission.Operation) (permission.Operation, permission.Operation) {
	return datasetOperation, documentOperation
}

// CheckDocumentWrite checks whether the caller can write the document.
func CheckDocumentWrite(ctx context.Context, documentID, datasetID string, datasetOperation, documentOperation permission.Operation) error {
	checker := permission.NewDatabaseChecker(dao.DB)
	if datasetOperation != "" {
		if err := checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, datasetOperation); err != nil {
			return err
		}
	}
	if documentOperation == "" {
		return nil
	}
	return checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDocument, ID: documentID}, documentOperation)
}

// CheckDocumentManage preserves the community permission checks.
func CheckDocumentManage(ctx context.Context, documentID, datasetID string, datasetOperation, documentOperation permission.Operation) error {
	checker := permission.NewDatabaseChecker(dao.DB)
	if datasetOperation != "" {
		if err := checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, datasetOperation); err != nil {
			return err
		}
	}
	if documentOperation == "" {
		return nil
	}
	return checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDocument, ID: documentID}, documentOperation)
}

// CheckDatasetRole is a no-op in the community edition, which has no role-based feature restrictions.
func CheckDatasetRole(context.Context, permission.Action) error { return nil }

// configExtras is empty in the community edition.
type configExtras struct{}

func ingestionErrorCode(error) string { return "" }

// loadConfigExtras returns no additional settings in the community edition.
func loadConfigExtras(context.Context) (configExtras, error) { return configExtras{}, nil }

// consumeRegistrationProof is a no-op in the community edition.
func consumeRegistrationProof(context.Context, string) (common.ErrorCode, error) {
	return common.CodeSuccess, nil
}

// InitHTTPClientEE is a no-op in the community edition.
func (h *AdminClient) InitHTTPClientEE() error { return nil }

// pickGroupModel is unsupported in the community edition: model groups are an
// enterprise feature, so every gp- model reference fails resolution.
func (s *ModelFactory) pickGroupModel(_ context.Context, _, _ string, _ entity.ModelType) (*entity.TenantModel, error) {
	return nil, fmt.Errorf("%w: model group references are not supported", errModelConfigUnavailable)
}

func applyRoleDefaultModelReferences(*gorm.DB, *entity.UserTenant, map[entity.ModelType]string) error {
	return nil
}

// modelGroupDisplayName is unsupported in the community edition: model groups
// are an enterprise feature, so a gp- reference has no group name to resolve.
func modelGroupDisplayName(_ context.Context, _, _ string) (string, error) {
	return "", fmt.Errorf("%w: model group references are not supported", errModelConfigUnavailable)
}

func authorizeNonOwnerModelConfiguration(context.Context, *entity.TenantModelProvider, *entity.TenantModelInstance, []*entity.TenantModel) error {
	return errModelConfigUnavailable
}

func allowSystemModelProviderForRoleDefault(context.Context, *entity.TenantModelProvider, string, string) bool {
	return false
}

func authorizeModelMetadataReadEE(_ context.Context, identity *modelIdentity) error {
	if identity == nil || identity.providerEntity == nil {
		return errModelConfigUnavailable
	}
	return nil
}

func (m *ModelProviderService) listModelProvidersForTenantEE(ctx context.Context, query *gorm.DB, tenantID string) ([]*entity.TenantModelProvider, error) {
	tenantOwner, err := m.userTenantDAO.GetOwnerByTenantID(ctx, dao.DB, tenantID)
	if err != nil {
		return nil, err
	}
	return m.modelProviderDAO.ListByTenantIDAndUserID(ctx, query, tenantID, tenantOwner.UserID)
}

func (*ModelProviderService) setModelOwnerInfoEE(context.Context, []map[string]interface{}, map[string]*entity.TenantModelProvider) error {
	return nil
}

func (*ModelProviderService) appendRoleDefaultModelsEE(_ context.Context, _, _ string, _ *int32, _, modelTypeFilter string, _ map[string]int, models *[]map[string]interface{}, _ map[string]*entity.TenantModelProvider) error {
	if modelTypeFilter != "" &&
		entity.ModelTypeFromString(modelTypeFilter)&entity.ModelTypeFromString("ocr") == 0 {
		return nil
	}
	for _, row := range *models {
		if id, ok := row["model_id"].(string); ok && id == "deepdoc" {
			return nil
		}
	}
	// The in-process backend is the only DeepDoc option here; its value must
	// equal the stored parse_method so an empty instance reference has a node.
	*models = append(*models, map[string]interface{}{
		"model_id":      "deepdoc",
		"status":        "active",
		"tenant_id":     "",
		"tenant_name":   "",
		"model_type":    []string{"ocr"},
		"name":          "deepdoc",
		"provider_id":   "builtin-deepdoc-provider",
		"provider_name": "DeepDoc",
		"instance_id":   "builtin-inmemory",
		"instance_name": "Local in-process",
		"rank":          500,
	})
	return nil
}

func (m *ModelProviderService) listReadableModelProvidersForUserEE(ctx context.Context, tenantID, userID string) ([]*entity.TenantModelProvider, error) {
	return m.modelProviderDAO.ListByTenantIDAndUserID(ctx, dao.DB, tenantID, userID)
}

func (m *ModelProviderService) providersForInstanceList(ctx context.Context, providerIDOrName string) ([]*entity.TenantModelProvider, error) {
	provider, err := m.resolveProviderInTenant(ctx, providerIDOrName, permission.OperationRead)
	if err != nil {
		return nil, err
	}
	return []*entity.TenantModelProvider{provider}, nil
}

func queryScopeForAccessUser(ctx context.Context, checker *permission.Checker, query permission.ScopeQuery, accessUserID string) (permission.QueryScope, error) {
	currentUserID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	accessUserID = strings.TrimSpace(accessUserID)
	if accessUserID == "" || accessUserID == currentUserID {
		return checker.QueryScope(ctx, query)
	}
	if query.Kind == permission.ResourceKindMemory || query.Kind == permission.ResourceKindCanvas {
		if currentUserID == "" {
			return permission.QueryScope{}, permission.ErrUnauthenticated
		}
		currentScope, err := checker.QueryScope(ctx, query)
		if err != nil {
			return permission.QueryScope{}, err
		}
		accessCtx := permission.WithIdentity(ctx, accessUserID, "")
		accessScope, err := checker.QueryScope(accessCtx, query)
		if err != nil {
			return permission.QueryScope{}, err
		}
		return currentScope.Intersect(accessScope), nil
	}
	if currentUserID == "" {
		return permission.QueryScope{}, permission.ErrMembershipNotFound
	}
	if query.Kind != permission.ResourceKindModelProvider && query.Kind != permission.ResourceKindModel {
		tenantID := permission.TenantIDFromContext(ctx)
		if tenantID == "" {
			return permission.QueryScope{}, permission.ErrMembershipNotFound
		}
		if _, err := dao.NewUserTenantDAO().FilterByUserIDAndTenantID(ctx, dao.DB, accessUserID, tenantID); err != nil {
			if dao.IsNotFoundErr(err) {
				return permission.QueryScope{}, permission.ErrResourceNotFound
			}
			return permission.QueryScope{}, err
		}
		accessCtx := permission.WithIdentity(ctx, accessUserID, tenantID)
		currentScope, err := checker.QueryScope(ctx, query)
		if err != nil {
			return permission.QueryScope{}, err
		}
		accessScope, err := checker.QueryScope(accessCtx, query)
		if err != nil {
			return permission.QueryScope{}, err
		}
		return currentScope.Intersect(accessScope), nil
	}
	ownerMembership, err := dao.NewUserTenantDAO().GetOwnerByUserID(ctx, dao.DB, accessUserID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			return permission.QueryScope{}, permission.ErrResourceNotFound
		}
		return permission.QueryScope{}, err
	}
	tenantID := ownerMembership.TenantID
	if _, err := dao.NewUserTenantDAO().FilterByUserIDAndTenantID(ctx, dao.DB, currentUserID, tenantID); err != nil {
		if dao.IsNotFoundErr(err) {
			return permission.QueryScope{}, permission.ErrResourceNotFound
		}
		return permission.QueryScope{}, err
	}
	accessCtx := permission.WithIdentity(ctx, accessUserID, tenantID)
	accessScope, err := checker.QueryScope(accessCtx, query)
	if err != nil {
		return permission.QueryScope{}, err
	}
	return accessScope, nil
}

func (s *CompilationTemplateGroupService) listSavedGroupsForAccessUser(ctx context.Context, accessUserID, keywords, scope string, terms []dao.OrderTerm) (string, []*entity.CompilationTemplateGroup, error) {
	currentUserID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	if currentUserID == "" {
		return "", nil, permission.ErrUnauthenticated
	}
	tenantID := strings.TrimSpace(accessUserID)
	if tenantID == "" {
		tenantID = currentUserID
	}
	if tenantID != currentUserID {
		if err := permission.NewDatabaseChecker(dao.DB).CheckTenant(ctx, tenantID, permission.TenantMember); err != nil {
			return "", nil, err
		}
	}
	groups, err := s.groupDAO.ListTenantSaved(ctx, dao.DB, tenantID, keywords, scope, terms)
	return tenantID, groups, err
}

// EnrichMessage leaves the heartbeat unchanged in the community edition.
func (h *AdminClient) EnrichMessage(message *common.BaseMessage) (*common.BaseMessage, error) {
	return message, nil
}

// UpdateClient ignores the heartbeat acknowledgement in the community edition.
func (h *AdminClient) UpdateClient(clientInfo any) error { return nil }

// prepareAgentCreation grants no additional permissions before an agent is
// created.
func prepareAgentCreation(ctx context.Context) (string, error) {
	return permission.UserIDFromContext(ctx), nil
}

// tenantMemberPermissionEE leaves membership checks to the community policy.
func tenantMemberPermissionEE(ctx context.Context, db *gorm.DB, tenantID string, required int32) (*entity.UserTenant, int32, bool, error) {
	return nil, 0, false, nil
}

func (*TenantService) listTenantMembersEE(context.Context, string) ([]*dao.TenantMemberItem, common.ErrorCode, bool, error) {
	return nil, common.CodeSuccess, false, nil
}

func markJoinedTenantMemberLeftEE(context.Context, *gorm.DB, string, string, *entity.UserTenant) (bool, error) {
	return false, nil
}

// recordTenantPermissionChangeEE records nothing: the community edition has no
// permission audit trail.
func recordTenantPermissionChangeEE(ctx context.Context, tx *gorm.DB, tenantID, eventType, targetType, targetID, resourceType, resourceID, actionType string, beforePermission, afterPermission int32, beforeData, afterData interface{}) error {
	return nil
}

// resolveTenantInviteRoleEE leaves invite roles to the community default.
func resolveTenantInviteRoleEE(*gorm.DB, string) (tenantInviteRole, bool, error) {
	return tenantInviteRole{}, false, nil
}

func tenantEmailInviteAutoJoinEE(context.Context, *gorm.DB) (bool, bool, error) {
	return false, false, nil
}

// checkTenantInviteEnabledEE leaves tenant invitation permission unrestricted
// in Community Edition, which does not configure Tenant system-role gates.
func (*TenantService) checkTenantInviteEnabledEE(context.Context, *gorm.DB, string) (common.ErrorCode, bool, error) {
	return common.CodeSuccess, false, nil
}

// resolveCurrentUserTenantEE leaves tenant resolution to the community path.
func resolveCurrentUserTenantEE(context.Context, string) (*entity.UserTenant, bool, error) {
	return nil, false, nil
}

// resolveDefaultTenantIDEE leaves tenant resolution to the community path.
func resolveDefaultTenantIDEE(context.Context) (string, bool, error) {
	return "", false, nil
}

// resolveUserAuthTenant discards tenant context because community credentials identify only a user.
func resolveUserAuthTenant(_ context.Context, _ *entity.User, _ string) (string, error) {
	return "", nil
}

// ResolveLoginTenantID leaves tenant selection to the community login path.
func ResolveLoginTenantID(_ context.Context, _ *entity.User) (string, error) {
	return "", nil
}

func linkExternalIdentitiesEE(*gorm.DB, context.Context, *entity.User, []string, string, string, string, string) error {
	return nil
}

func linkExternalIdentitiesForUserEE(context.Context, *entity.User, []string) (common.ErrorCode, error) {
	return common.CodeSuccess, nil
}

func externalIdentityErrorCode(err error) common.ErrorCode {
	if err == nil {
		return common.CodeSuccess
	}
	return common.CodeServerError
}

// defaultTierResolver keeps the community build on a single tier. All tenants
// share the default lane, which reuses the OSS community queue (TaskSubject), so
// an OSS split needs no rename and OSS and EE can share one NATS server. Tiering
// does not otherwise change community behavior.
func defaultTierResolver(_ context.Context, _ string) (common.Tier, error) {
	return common.TierDefault, nil
}

func logChatCompletion(_ context.Context, _ *entity.Chat, _ []map[string]any, _ bool, in <-chan AsyncChatResult) <-chan AsyncChatResult {
	return in
}

func prepareAgentOutput(ctx context.Context) (context.Context, error) { return ctx, ctx.Err() }

func filterAgentOutput(_ context.Context, answer, thinking string, reference map[string]any) (string, string, map[string]any) {
	return answer, thinking, reference
}

func (*ChatPipelineService) filterChatOutput(_ context.Context, _ *entity.Chat, _ bool, input <-chan AsyncChatResult) <-chan AsyncChatResult {
	return input
}

func filterAskOutput(_ context.Context, input <-chan AskDelta) <-chan AskDelta { return input }

func logSearchCompletion(_ context.Context, _, _ string, input <-chan AskDelta) <-chan AskDelta {
	return input
}

func StartSearchCompletionLog(context.Context, string, string) func(any, error) {
	return func(any, error) {}
}

func logAgentCompletion(_ context.Context, _, _ string, _ any, in <-chan canvas.RunEvent) <-chan canvas.RunEvent {
	return in
}

func withAgentEventLog(ctx context.Context, _, _, _, _ string, _ map[string]any) context.Context {
	return ctx
}

// ── mode 8 (Codex) ───────────────────────────────────────────────────────────
// The community edition ships no mode 8 engine. The app-server client, MCP
// bridge wiring, and mode 8 pipeline live in the EE build. These stubs keep
// the shared dispatch compiling.

// SetCodexConfig ignores the mode 8 configuration in the community edition.
func SetCodexConfig(cfg *serverconfig.CodexConfig) {}

// InstallCodexKVStore is a no-op in the community edition.
func InstallCodexKVStore() {}

// InstallCodexWebSearchResolver is a no-op in the community edition.
func InstallCodexWebSearchResolver() {}

// cleanupCodexThread drops a session's Codex thread mapping. The community
// edition never creates one, so this is a no-op.
func cleanupCodexThread(ctx context.Context, sessionID string) {}

// selectProEngine returns an empty engine and nil fallback metadata so mode 8
// requests use the regular CE pipeline.
func (s *ChatPipelineService) selectProEngine(context.Context, string, *entity.Chat, bool, bool) (agenticEngine, *chatModeFallback) {
	return "", nil
}

// codexAgent runs one mode 8 turn. The community edition never dispatches to it.
func (s *ChatPipelineService) codexAgent(
	ctx context.Context,
	userID string,
	chat *entity.Chat,
	messages []map[string]interface{},
	stream bool,
	kwargs map[string]interface{},
	useWebSearch bool,
	quote bool,
) (<-chan AsyncChatResult, error) {
	return nil, fmt.Errorf("codex (mode 8) is not available in the community edition")
}

func chatSessionListOwner(_ context.Context, _, requestedOwnerID string, _ chatSessionPermissionChecker) (string, error) {
	return requestedOwnerID, nil
}

func chatSessionOwnerFilter(ctx context.Context, chatID string, crossUserOperation permission.Operation, requestedOwnerID string, _ chatSessionPermissionChecker) (string, error) {
	return requestedOwnerID, nil
}

func authorizeChatSessionRead(ctx context.Context, chatID string, session *entity.ChatSession, checker chatSessionPermissionChecker) error {
	operation := permission.OperationUpdate
	if session != nil && session.Source == entity.ChatSessionSourceEmbedWeb {
		operation = permission.OperationRead
	}
	return authorizeChatSessionOwner(ctx, chatID, session, operation, checker)
}

func authorizeChatSessionOwner(ctx context.Context, _ string, session *entity.ChatSession, operation permission.Operation, checker chatSessionPermissionChecker) error {
	if session == nil {
		return permission.ErrResourceNotFound
	}
	return checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChatSession, ID: session.ID}, operation)
}

func authorizeChatManagement(ctx context.Context, chatID, _ string, checker *permission.Checker) error {
	return checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChat, ID: chatID}, permission.OperationUpdate)
}

func authorizeChatOwner(ctx context.Context, chatID string, checker *permission.Checker) error {
	return checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChat, ID: chatID}, permission.OperationDelete)
}

func chatIDsForBulkDelete(ctx context.Context, checker *permission.Checker) ([]string, error) {
	scope, err := checker.Scope(ctx, permission.ScopeQuery{
		Kind:      permission.ResourceKindChat,
		Operation: permission.OperationDelete,
	})
	if err != nil || scope.Mode == permission.ScopeNone {
		return []string{}, err
	}
	return scope.ResourceIDs, nil
}

func authorizeChatSessionConversation(context.Context, string, string, *entity.ChatSession, chatSessionPermissionChecker) error {
	return nil
}

func authorizeChatSessionLookup(ctx context.Context, chatID string, checker chatSessionPermissionChecker) error {
	return checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChat, ID: chatID}, permission.OperationRun)
}

func authorizeChatSessionFeedback(ctx context.Context, _ string, session *entity.ChatSession, checker chatSessionPermissionChecker) error {
	if session == nil {
		return permission.ErrResourceNotFound
	}
	return checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChatSession, ID: session.ID}, permission.OperationUpdate)
}

func IngestionPipelinePreviewEnabled() bool { return false }

func checkSearchUpdatePermission(ctx context.Context, searchID string) error {
	return permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{
		Kind: permission.ResourceKindSearchApp,
		ID:   searchID,
	}, permission.OperationUpdate)
}

func deleteEvaluationsEE(context.Context, *gorm.DB, string, string, *DeleteUserResult) error {
	return nil
}

func deleteFileCommitsEE(context.Context, *gorm.DB, string, []string, []string, *DeleteUserResult) error {
	return nil
}

func ingestionMessageType(*entity.IngestionTask) string { return common.TaskTypeIngestionTask }

func (s *IngestionTaskService) hasDatasetRunIdentity(context.Context, *entity.IngestionTask) (bool, error) {
	return false, nil
}

func (s *IngestionTaskService) createDocumentIngestionTask(ctx context.Context, task *entity.IngestionTask) (*entity.IngestionTask, error) {
	// Use the same row order as retries: a status commit can now check
	// for a new run under the document lock even on another server.
	var created *entity.IngestionTask
	err := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		doc, err := s.documentDAO.GetByIDForUpdate(ctx, tx, task.DocumentID)
		if err != nil {
			return err
		}
		if doc.KbID != task.DatasetID {
			return fmt.Errorf("document %s does not belong to dataset %s", doc.ID, task.DatasetID)
		}
		created, err = s.ingestionTaskDAO.Create(ctx, tx, task)
		return err
	})
	return created, err
}

func lockDatasetForDocumentIngestion(context.Context, *gorm.DB, string) error { return nil }

func CheckDatasetReembedding(context.Context, *gorm.DB, string) error { return nil }

func RejectDatasetWriteDuringOwnershipTransfer(context.Context, *gorm.DB, string) error { return nil }

func deleteUserBotExecutionAccessEE(context.Context, *gorm.DB, []string, []string, []string) error {
	return nil
}
