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

// Tenant model resolution helpers shared by pdf_vision, media_dispatch,
// docx_vision, and markdown_vision dispatchers.

package component

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"ragflow/internal/common"
	"strings"

	"ragflow/internal/dao"
	"ragflow/internal/dao/transaction"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/permission"
	"ragflow/internal/utility/modelcontext"

	"gorm.io/gorm"
)

// groupModelFailoverCanRetry reports whether a failed model invocation should
// flip a gp- reference's current member inactive and replay on the next
// member. A rejected request (payload too large, unsupported parameter, HTTP
// 4xx other than the transient 408/429 and the member-health 401/402/403)
// would fail identically on any member, so it must not flip one.
func groupModelFailoverCanRetry(err error) bool {
	return err != nil && !modelModule.IsRequestRejected(err)
}

type tenantModelExtra struct {
	MaxTokens json.RawMessage `json:"max_tokens"`
}

type resolvedModelConfig struct {
	driver        modelModule.ModelDriver
	model         *entity.TenantModel
	instance      *entity.TenantModelInstance
	apiConfig     *modelModule.APIConfig
	contextLength int
}

var resolveTenantModelByType = defaultResolveTenantModelByType

// resolveModelConfig resolves a specific model reference (tenant-model ID or
// "name@instance@provider" composite) to a driver. Exposed as a package var so
// per-call model-selection tests can inject a fake without a live MySQL.
var resolveModelConfig = defaultResolveModelConfig

// configuredAudioModelID reads the audio setup's ASR model reference.
func configuredAudioModelID(setup schema.ParserSetup) string {
	if vlm, ok := setup["vlm"].(map[string]any); ok {
		if ref, _ := vlm["llm_id"].(string); ref != "" {
			return ref
		}
	}
	return getStringOr(setup, "llm_id", "")
}

// defaultResolveTenantModelByType resolves the user's or Tenant's configured
// default (the authoritative *_id columns), then falls back to the system role
// default. The legacy tenant_*_id columns are no longer read.
func defaultResolveTenantModelByType(ctx context.Context, db *gorm.DB, tenantID string, modelType entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
	membership, err := resolveDefaultModelMembership(ctx, db, tenantID)
	if err != nil {
		return nil, "", "", nil, 0, fmt.Errorf("load default model settings for tenant %s: %w", tenantID, err)
	}
	var modelID string
	switch modelType {
	case entity.ModelTypeChat:
		modelID = membership.LLMID
	case entity.ModelTypeEmbedding:
		modelID = membership.EmbdID
	case entity.ModelTypeRerank:
		modelID = membership.RerankID
	case entity.ModelTypeSpeech2Text:
		modelID = membership.ASRID
	case entity.ModelTypeImage2Text:
		modelID = membership.Img2TxtID
	case entity.ModelTypeTTS:
		modelID = stringValue(membership.TTSID)
	case entity.ModelTypeOCR:
		modelID = stringValue(membership.OCRID)
	default:
		return nil, "", "", nil, 0, fmt.Errorf("invalid model type: %s", modelType)
	}
	if modelID == "" {
		modelID, err = roleDefaultModelReference(ctx, db, tenantID, membership, modelType)
		if err != nil {
			return nil, "", "", nil, 0, fmt.Errorf("load role default %s model: %w", modelType, err)
		}
	}
	if modelID == "" {
		return nil, "", "", nil, 0, fmt.Errorf("no default %s model is set", modelType)
	}
	return resolveModelConfig(ctx, db, tenantID, modelType, modelID)
}

// resolveTenantOCRModelByProvider resolves the tenant's first active OCR
// model under the named provider (e.g. "PaddleOCR"), mirroring
// get_first_provider_model_name(tenant_id, provider_name, LLMType.OCR).
// It walks provider -> instances -> models and returns the first model whose
// model_type includes the OCR bit, resolved through resolveModelConfigByID.
var resolveTenantOCRModelByProvider = defaultResolveTenantOCRModelByProvider

// defaultResolveTenantOCRModelByProvider searches the tenant's named provider,
// trying its aliases only if the provider lookup fails. The first active OCR
// model is resolved by ID; its resolution error is returned rather than trying
// another model.
func defaultResolveTenantOCRModelByProvider(ctx context.Context, db *gorm.DB, tenantID string, providerName string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
	provider, err := getTenantModelProviderByName(ctx, db, tenantID, providerName)
	if err != nil {
		// Some OCR capabilities are registered under sibling provider names
		// (cloud vs. local). Tolerate the alternate spelling before giving up
		// so a tenant configured with either name resolves.
		for _, alias := range ocrProviderAliases(providerName) {
			if alias == providerName {
				continue
			}
			if p, aerr := getTenantModelProviderByName(ctx, db, tenantID, alias); aerr == nil {
				provider, err = p, nil
				break
			}
		}
		if err != nil {
			return nil, "", "", nil, 0, fmt.Errorf("tenant %s has no %s provider: %w", tenantID, providerName, err)
		}
	}
	instanceDAO := dao.NewTenantModelInstanceDAO()
	instances, err := instanceDAO.GetAllInstancesByProviderID(ctx, db, provider.ID)
	if err != nil {
		return nil, "", "", nil, 0, err
	}
	modelDAO := dao.NewTenantModelDAO()
	for _, instance := range instances {
		models, err := modelDAO.GetModelsByInstanceID(ctx, db, instance.ID)
		if err != nil {
			return nil, "", "", nil, 0, err
		}
		for _, model := range models {
			if model.Status != "active" || !entity.ModelType(model.ModelType).Has(entity.ModelTypeOCR) {
				continue
			}
			resolved, err := resolveModelConfigByID(ctx, db, tenantID, entity.ModelTypeOCR, model.ID)
			if err != nil {
				return nil, "", "", nil, 0, err
			}
			return resolved.driver, resolved.model.ModelName, resolved.model.ID, resolved.apiConfig, resolved.contextLength, nil
		}
	}
	return nil, "", "", nil, 0, fmt.Errorf("tenant %s has no active %s OCR model", tenantID, providerName)
}

// ocrProviderAliases returns the registered provider names that expose the
// same OCR capability as providerName: the cloud "PaddleOCR" provider and
// the local "PaddleOCR.local" provider are interchangeable, and so are the
// local "MinerU" provider and the remote "MinerU.Net" provider. The PDF
// dispatch resolves a tenant's OCR model regardless of which spelling was
// configured.
func ocrProviderAliases(providerName string) []string {
	switch providerName {
	case "PaddleOCR", "PaddleOCR.local":
		return []string{"PaddleOCR", "PaddleOCR.local"}
	case "MinerU", "MinerU.Net":
		return []string{"MinerU", "MinerU.Net"}
	case "Unlimited-OCR-2", "Unlimited-OCR", "unlimited_ocr":
		return []string{"Unlimited-OCR-2", "Unlimited-OCR", "unlimited_ocr"}
	default:
		return []string{providerName}
	}
}

func resolveDefaultModelMembership(ctx context.Context, db *gorm.DB, tenantID string) (*entity.UserTenant, error) {
	membershipDAO := dao.NewUserTenantDAO()
	userID := permission.UserIDFromContext(ctx)
	contextTenantID := permission.TenantIDFromContext(ctx)
	if userID != "" && (contextTenantID == "" || contextTenantID == tenantID) {
		return membershipDAO.FilterByUserIDAndTenantID(ctx, db, userID, tenantID)
	}
	return membershipDAO.GetOwnerByTenantID(ctx, db, tenantID)
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// defaultResolveModelConfig treats a reference without "@" as an exact tenant
// model ID or a gp- model group reference, and a reference containing "@" as
// a provider-instance composite. Failed ID lookups never fall through to
// composite or catalog resolution.
func defaultResolveModelConfig(ctx context.Context, db *gorm.DB, tenantID string, modelType entity.ModelType, modelRef string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
	if !strings.Contains(modelRef, "@") {
		resolved, err := resolveModelConfigByRef(ctx, db, tenantID, modelType, modelRef)
		if err != nil {
			return nil, "", "", nil, 0, err
		}
		// modelID is the resolved member's tenant-model ID — the identity the
		// failover flip retires. Group references resolve through
		// resolveModelConfigByID, so a group member's ID is always exact.
		return resolved.driver, resolved.model.ModelName, resolved.model.ID, resolved.apiConfig, resolved.contextLength, nil
	}
	// Composite (name@instance@provider) references never resolve through a
	// group, so there is no member identity to carry.
	driver, modelName, apiConfig, contextLength, err := resolveModelConfigFromProviderInstance(ctx, db, tenantID, modelType, modelRef)
	return driver, modelName, "", apiConfig, contextLength, err
}

// resolveModelConfigByRef resolves an exact tenant-model ID or a gp- group
// reference. For a group, it tries active members in position order and returns
// the first member the current user can use.
func resolveModelConfigByRef(ctx context.Context, db *gorm.DB, tenantID string, modelType entity.ModelType, modelRef string) (*resolvedModelConfig, error) {
	if groupID, ok := common.ParseGroupModelRef(modelRef); ok {
		if err := authorizeDispatchModelGroup(ctx, db, tenantID, groupID, modelType); err != nil {
			return nil, fmt.Errorf("authorize model group %s: %w", groupID, err)
		}
		members, err := transaction.ListActiveGroupMembers(ctx, db, groupID, modelType)
		if err != nil {
			return nil, fmt.Errorf("list models from group %s: %w", groupID, err)
		}
		for _, member := range members {
			if member == nil {
				continue
			}
			resolved, err := resolveModelConfigByID(ctx, db, tenantID, modelType, member.ID)
			if err == nil {
				return resolved, nil
			}
		}
		return nil, fmt.Errorf("model group %s has no usable %s model", groupID, modelType)
	}
	return resolveModelConfigByID(ctx, db, tenantID, modelType, modelRef)
}

func lookupTenantModelForDispatch(ctx context.Context, db *gorm.DB, tenantID, modelID string) (*entity.TenantModel, *entity.TenantModelProvider, error) {
	return lookupTenantModelForDispatchEdition(ctx, db, tenantID, modelID)
}

// resolveModelConfigByID checks model access before reading instance
// credentials; EE may resolve an authorized system-role model as well.
func resolveModelConfigByID(ctx context.Context, db *gorm.DB, tenantID string, modelType entity.ModelType, modelID string) (*resolvedModelConfig, error) {
	modelObj, provider, err := lookupTenantModelForDispatch(ctx, db, tenantID, modelID)
	if err != nil {
		return nil, err
	}
	if modelObj.Status != "active" {
		return nil, fmt.Errorf("model %q is disabled", modelID)
	}
	if !entity.ModelType(modelObj.ModelType).Has(modelType) {
		return nil, fmt.Errorf("model %q cannot be used as %s model", modelID, modelType.String())
	}
	instance, err := dao.NewTenantModelInstanceDAO().GetByID(ctx, db, modelObj.InstanceID)
	if err != nil {
		return nil, err
	}
	if instance.ProviderID != provider.ID || instance.ProviderID != modelObj.ProviderID {
		return nil, fmt.Errorf("model instance does not belong to the model provider")
	}
	// A disabled instance must not be used: its credentials are no longer
	// accepted by the provider, and running against it would hide that the
	// selected deployment is unavailable. Mirrors the service-layer check.
	if !strings.EqualFold(instance.Status, "active") {
		return nil, fmt.Errorf("model instance %q is disabled", instance.InstanceName)
	}

	return enrolledModelConfig(provider.ProviderName, modelObj.ModelName, modelObj, instance)
}

func dispatchInstanceCredentials(instance *entity.TenantModelInstance) (apiKey, region, baseURL string) {
	var extra map[string]string
	_ = json.Unmarshal([]byte(instance.Extra), &extra)
	return string(instance.APIKey), extra["region"], extra["base_url"]
}

// ID and composite references share driver construction and context limits
// once the caller has checked the selected model and instance.
func enrolledModelConfig(providerName, modelName string, modelObj *entity.TenantModel, instance *entity.TenantModelInstance) (*resolvedModelConfig, error) {
	apiKey, region, baseURL := dispatchInstanceCredentials(instance)
	catalogName := modelModule.CatalogProviderName(providerName)
	providerInfo := dao.GetModelProviderManager().FindProvider(catalogName)
	if providerInfo == nil {
		return nil, fmt.Errorf("provider %q driver not found", providerName)
	}
	driver, err := newModelDriverForBaseURLLocal(providerInfo.ModelDriver, providerName, region, baseURL)
	if err != nil {
		return nil, err
	}
	contextLength := 0
	if mi, _ := dao.GetModelProviderManager().GetModelByName(catalogName, modelName); mi != nil {
		if mi.ContextLength != nil {
			contextLength = *mi.ContextLength
		} else if mi.MaxTokens != nil {
			contextLength = *mi.MaxTokens
		}
	}
	if strings.TrimSpace(modelObj.Extra) != "" {
		var tenantExtra tenantModelExtra
		if err := json.Unmarshal([]byte(modelObj.Extra), &tenantExtra); err != nil {
			return nil, err
		}
		if maxTokens := modelcontext.MaxTokensFromJSON(tenantExtra.MaxTokens); maxTokens > 0 {
			contextLength = maxTokens
		}
	}
	apiConfig := &modelModule.APIConfig{ApiKey: &apiKey, Region: &region, BaseURL: &baseURL}
	return &resolvedModelConfig{
		driver: driver, model: modelObj, instance: instance,
		apiConfig: apiConfig, contextLength: contextLength,
	}, nil
}

type compositeModelSelection struct {
	providerName string
	modelName    string
	provider     *entity.TenantModelProvider
	instance     *entity.TenantModelInstance
	model        *entity.TenantModel // nil only when catalog resolution is allowed
}

// Resolve the named instance and check enrollment before using its credentials.
// A catalog entry alone cannot authorize a MonkeyOCR or OvisOCR3 selection.
func lookupCompositeModel(ctx context.Context, db *gorm.DB, tenantID string, modelType entity.ModelType, ref string) (*compositeModelSelection, error) {
	modelName, instanceName, providerName, err := common.ParseCompositeModelName(ref)
	if err != nil {
		return nil, err
	}
	provider, err := getTenantModelProviderByName(ctx, db, tenantID, providerName)
	if err != nil {
		return nil, fmt.Errorf("provider %q lookup failed: %w", providerName, err)
	}
	selection := &compositeModelSelection{providerName: providerName, modelName: modelName, provider: provider}
	if selection.requiresEnrollment(modelType) {
		ctx, err = authorizeTenantModelProviderDispatch(ctx, db, tenantID, provider)
		if err != nil {
			return nil, err
		}
	}
	instance, err := dao.NewTenantModelInstanceDAO().GetByProviderIDAndInstanceName(ctx, db, provider.ID, instanceName)
	if err != nil {
		return nil, fmt.Errorf("instance %q lookup failed: %w", instanceName, err)
	}
	// A two-part reference implicitly names the default instance.
	if !strings.EqualFold(instance.Status, "active") {
		return nil, fmt.Errorf("model instance %q is disabled", instanceName)
	}

	selection.instance = instance
	if err := selection.lookupModel(ctx, db, tenantID, modelType, ref); err != nil {
		return nil, err
	}
	return selection, nil
}

func (s *compositeModelSelection) isOvisOCR3() bool {
	return strings.EqualFold(modelModule.CatalogProviderName(s.providerName), "OvisOCR3")
}

func (s *compositeModelSelection) requiresEnrollment(modelType entity.ModelType) bool {
	return s.isOvisOCR3() || (modelType == entity.ModelTypeOCR && isMonkeyOCREngine(s.provider.ProviderName))
}

func (s *compositeModelSelection) lookupModel(ctx context.Context, db *gorm.DB, tenantID string, modelType entity.ModelType, ref string) error {
	requireEnrolled := s.requiresEnrollment(modelType)
	model, err := dao.NewTenantModelDAO().GetByProviderIDAndInstanceIDAndModelTypeAndModelName(
		ctx, db, s.provider.ID, s.instance.ID, int(modelType), s.modelName,
	)
	if err != nil {
		if s.isOvisOCR3() {
			return fmt.Errorf("OvisOCR3 model lookup: %w", err)
		}
		if requireEnrolled {
			return fmt.Errorf("selected OCR model lookup failed: %w", err)
		}
		if errorsIsRecordNotFound(err) {
			return nil
		}
		return fmt.Errorf("model %q lookup failed: %w", ref, err)
	}
	if requireEnrolled {
		if s.isOvisOCR3() && (modelType != entity.ModelTypeOCR || model.ID == "" || model.Status != "active") {
			return fmt.Errorf("OvisOCR3 requires an active OCR model")
		}
		if err := authorizeTenantModelDispatch(ctx, db, tenantID, model, s.provider, s.instance); err != nil {
			return err
		}
	}
	if model.Status == "inactive" || (requireEnrolled && model.Status != "active") {
		return fmt.Errorf("model %q is disabled", ref)
	}
	s.model = model
	return nil
}

func resolveModelConfigFromProviderInstance(ctx context.Context, db *gorm.DB, tenantID string, modelType entity.ModelType, modelName string) (modelModule.ModelDriver, string, *modelModule.APIConfig, int, error) {
	selection, err := lookupCompositeModel(ctx, db, tenantID, modelType, modelName)
	if err != nil {
		return nil, "", nil, 0, err
	}
	providerName, pureModelName := selection.providerName, selection.modelName
	instance, modelObj := selection.instance, selection.model
	if modelObj != nil {
		resolved, err := enrolledModelConfig(providerName, pureModelName, modelObj, instance)
		if err != nil {
			return nil, "", nil, 0, err
		}
		return resolved.driver, modelObj.ModelName, resolved.apiConfig, resolved.contextLength, nil
	}

	catalogName := modelModule.CatalogProviderName(providerName)
	manager := dao.GetModelProviderManager()
	targetProvider := manager.FindProvider(catalogName)
	if targetProvider == nil {
		return nil, "", nil, 0, fmt.Errorf("model provider config not found: %s", providerName)
	}
	llmInfo := manager.FindModel(targetProvider, pureModelName)
	if llmInfo == nil {
		return nil, "", nil, 0, fmt.Errorf("model config not found: %s", modelName)
	}
	apiKey, region, baseURL := dispatchInstanceCredentials(instance)
	driver, err := newModelDriverForBaseURLLocal(targetProvider.ModelDriver, providerName, region, baseURL)
	if err != nil {
		return nil, "", nil, 0, err
	}
	apiConfig := &modelModule.APIConfig{ApiKey: &apiKey, Region: &region, BaseURL: &baseURL}
	contextLength := 0
	if llmInfo.ContextLength != nil {
		contextLength = *llmInfo.ContextLength
	} else if llmInfo.MaxTokens != nil {
		contextLength = *llmInfo.MaxTokens
	}
	return driver, llmInfo.Name, apiConfig, contextLength, nil
}

func newModelDriverForBaseURLLocal(driver modelModule.ModelDriver, providerName, region, baseURL string) (modelModule.ModelDriver, error) {
	if driver == nil {
		return nil, fmt.Errorf("provider %s driver not found", providerName)
	}
	if strings.TrimSpace(baseURL) == "" {
		return driver, nil
	}
	baseURLByRegion := map[string]string{region: baseURL}
	if region == "" {
		baseURLByRegion["default"] = baseURL
	}
	newDriver := driver.NewInstance(baseURLByRegion)
	if newDriver == nil {
		return nil, fmt.Errorf("provider %s does not support custom base_url", providerName)
	}
	return newDriver, nil
}

func errorsIsRecordNotFound(err error) bool {
	return err != nil && (errors.Is(err, gorm.ErrRecordNotFound) || strings.Contains(err.Error(), gorm.ErrRecordNotFound.Error()))
}

func getTenantModelProviderByName(ctx context.Context, db *gorm.DB, tenantID, providerName string) (*entity.TenantModelProvider, error) {
	owner, err := dao.NewUserTenantDAO().GetOwnerByTenantID(ctx, db, tenantID)
	if err != nil {
		return nil, err
	}
	return dao.NewTenantModelProviderDAO().GetByTenantIDAndUserIDAndProviderName(ctx, db, tenantID, owner.UserID, providerName)
}
