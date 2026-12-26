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

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity/models"
	"ragflow/internal/service"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// unsupportedProviders lists catalog providers that the server cannot serve
// yet. They are hidden from the "available" provider listing so the UI never
// offers them for configuration.
var unsupportedProviders = map[string]struct{}{
	"MinerU.Net": {},
}

// filterUnsupportedProviders drops providers that the server cannot serve yet.
func filterUnsupportedProviders(providers []map[string]interface{}) []map[string]interface{} {
	filtered := make([]map[string]interface{}, 0, len(providers))
	for _, provider := range providers {
		if name, ok := provider["name"].(string); ok {
			if _, unsupported := unsupportedProviders[name]; unsupported {
				continue
			}
		}
		filtered = append(filtered, provider)
	}
	return filtered
}

// ProviderHandler provider handler
type ProviderHandler struct {
	userService          *service.UserService
	modelProviderService *service.ModelProviderService
	modelCallService     *service.ModelCallService
}

// NewProviderHandler create provider handler
func NewProviderHandler(userService *service.UserService, modelProviderService *service.ModelProviderService, modelCallService *service.ModelCallService) *ProviderHandler {
	return &ProviderHandler{
		userService:          userService,
		modelProviderService: modelProviderService,
		modelCallService:     modelCallService,
	}
}

func (h *ProviderHandler) ListProviders(c *gin.Context) {

	keywords := ""
	if queryKeywords := c.Query("available"); queryKeywords != "" {
		keywords = queryKeywords
	}

	// convert keywords to small case
	keywords = strings.ToLower(keywords)
	if keywords == "true" {
		if !h.requireModelProviderFeature(c) {
			return
		}
		// list pool providers
		providers, err := dao.GetModelProviderManager().ListProviders()
		if err != nil {
			common.RespondError(c, common.CodeNotFound, err.Error())
			return
		}

		providers = filterUnsupportedProviders(providers)
		for _, provider := range providers {
			delete(provider, "url_suffix")
			delete(provider, "tags")
		}

		common.RespondSuccessList(c, providers, "success")
		return
	}

	ctx := c.Request.Context()

	// list tenant providers
	providers, errorCode, err := h.modelProviderService.ListProvidersOfTenant(ctx)
	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}

	common.RespondSuccessList(c, providers, "success")
	return
}

type AddProviderRequest struct {
	ProviderName string `json:"provider_name" binding:"required"`
}

func (h *ProviderHandler) AddProvider(c *gin.Context) {
	common.StartOperationLog(c, "create_model_provider")
	defer common.FinishOperationLog(c)

	var req AddProviderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	common.SetOperationResource(c, "provider_id_or_name", req.ProviderName)
	ctx := c.Request.Context()

	errorCode, err := h.modelProviderService.AddModelProvider(ctx, req.ProviderName)
	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}

	common.RespondSuccess(c, nil, "success")
}

func (h *ProviderHandler) DeleteProvider(c *gin.Context) {
	common.StartOperationLog(c, "delete_model_provider")
	defer common.FinishOperationLog(c)
	if id := c.Param("provider_id_or_name"); id != "" {
		common.SetOperationResource(c, "provider_id_or_name", id)
	}

	providerName := c.Param("provider_id_or_name")
	if providerName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
		return
	}

	ctx := c.Request.Context()

	errorCode, err := h.modelProviderService.DeleteModelProvider(ctx, providerName)
	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}

	common.RespondSuccess(c, nil, "success")
}

func (h *ProviderHandler) ShowProvider(c *gin.Context) {
	providerName := c.Param("provider_id_or_name")
	if providerName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
		return
	}
	if !h.requireModelProviderFeature(c) {
		return
	}

	provider, err := dao.GetModelProviderManager().GetProviderByName(providerName)
	if err != nil {
		common.RespondError(c, common.CodeNotFound, err.Error())
		return
	}
	common.RespondSuccess(c, provider, "success")
}

func (h *ProviderHandler) ListModels(c *gin.Context) {
	providerName := c.Param("provider_id_or_name")
	if providerName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
		return
	}
	if !h.requireModelProviderFeature(c) {
		return
	}

	apiKey, apiKeyProvided := c.GetQuery("api_key")
	apiKey = strings.TrimSpace(apiKey)
	baseURL := strings.TrimSpace(c.Query("base_url"))
	region := strings.TrimSpace(c.Query("region"))
	instanceName := strings.TrimSpace(c.Query("instance_name"))
	providerID := strings.TrimSpace(c.Query("provider_id"))
	instanceID := strings.TrimSpace(c.Query("instance_id"))
	if (providerID == "") != (instanceID == "") {
		common.Respond(c, http.StatusBadRequest, 400, nil, "provider_id and instance_id must be provided together")
		return
	}
	if strings.EqualFold(c.Query("use_saved_credentials"), "true") {
		if instanceName == "" && instanceID == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Saved credentials require an instance ID")
			return
		}
		var baseURLOverride, regionOverride *string
		if value, ok := c.GetQuery("base_url"); ok {
			baseURLOverride = &value
		}
		if value, ok := c.GetQuery("region"); ok {
			regionOverride = &value
		}
		apiKeyConfig := json.RawMessage(c.Query("api_key_config"))
		instanceModels, err := h.fetchSavedProviderModels(c.Request.Context(), providerName, instanceName, service.SavedProviderModelOptions{
			ProviderID:   providerID,
			InstanceID:   instanceID,
			APIKeyConfig: apiKeyConfig,
			BaseURL:      baseURLOverride,
			Region:       regionOverride,
		})
		if err != nil {
			common.RespondError(c, common.CodeDataError, err.Error())
			return
		}
		common.RespondSuccessList(c, instanceModels, "success")
		return
	}
	_, baseURLProvided := c.GetQuery("base_url")
	_, regionProvided := c.GetQuery("region")
	if (instanceName != "" || instanceID != "") && !apiKeyProvided && !baseURLProvided && !regionProvided {
		instanceModels, err := h.fetchSavedProviderModels(c.Request.Context(), providerName, instanceName, service.SavedProviderModelOptions{ProviderID: providerID, InstanceID: instanceID})
		if err == nil {
			common.RespondSuccessList(c, instanceModels, "success")
			return
		}
		if apiKey == "" && baseURL == "" && region == "" {
			common.RespondError(c, common.CodeDataError, err.Error())
			return
		}
	}

	result, err := FetchProviderModels(c.Request.Context(), providerName, apiKey, baseURL, region)
	if err != nil {
		var codedErr *common.CodedError
		if errors.As(err, &codedErr) {
			common.RespondError(c, codedErr.Code, codedErr.Message)
		} else {
			common.RespondError(c, common.CodeServerError, err.Error())
		}
		return
	}
	common.RespondSuccessList(c, result, "success")
}

// listModelsWithCredentialsRequest carries credentials that have not been
// saved yet. They travel in the request body, never in the URL, so a service
// account key or API key does not reach access logs or browser history.
type listModelsWithCredentialsRequest struct {
	APIKey  json.RawMessage `json:"api_key"`
	BaseURL string          `json:"base_url"`
	Region  string          `json:"region"`
}

// ListModelsWithCredentials lists a provider's models with credentials given
// in the request body (an unsaved instance form). A JSON object api_key, such
// as Google Cloud's project, location and service account key, is passed to
// the driver as its JSON text.
func (h *ProviderHandler) ListModelsWithCredentials(c *gin.Context) {
	providerName := c.Param("provider_id_or_name")
	if providerName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
		return
	}
	if !h.requireModelProviderFeature(c) {
		return
	}
	var req listModelsWithCredentialsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.Respond(c, http.StatusBadRequest, 400, nil, "invalid request body")
		return
	}
	apiKey := ""
	if raw := strings.TrimSpace(string(req.APIKey)); raw != "" && raw != "null" {
		var text string
		if err := json.Unmarshal(req.APIKey, &text); err == nil {
			apiKey = text
		} else {
			apiKey = raw
		}
	}
	result, err := FetchProviderModels(c.Request.Context(), providerName, apiKey, req.BaseURL, req.Region)
	if err != nil {
		var codedErr *common.CodedError
		if errors.As(err, &codedErr) {
			common.RespondError(c, codedErr.Code, codedErr.Message)
		} else {
			common.RespondError(c, common.CodeServerError, err.Error())
		}
		return
	}
	common.RespondSuccessList(c, result, "success")
}

func (h *ProviderHandler) fetchSavedProviderModels(ctx context.Context, providerName, instanceName string, options service.SavedProviderModelOptions) ([]map[string]interface{}, error) {
	config, err := h.modelProviderService.ResolveSavedProviderModelConfig(ctx, providerName, instanceName, options)
	if err != nil {
		return nil, err
	}

	return FetchProviderModels(ctx, config.ProviderName, config.APIKey, config.BaseURL, config.Region)
}

// FetchProviderModels returns the bundled model catalog, optionally enriched
// with models discovered from the configured provider endpoint. Admin uses the
// same catalog behavior while resolving its system-scoped provider data.
func FetchProviderModels(ctx context.Context, providerName, apiKey, baseURL, region string) ([]map[string]interface{}, error) {
	// 1. Get static models from config (maybe nil when models list is empty)
	staticModels, _ := dao.GetModelProviderManager().ListModels(providerName)
	if staticModels == nil {
		staticModels = []map[string]interface{}{}
	}

	// 2. Attempt live API fetch when the provider has enough connection data.
	apiKey = strings.TrimSpace(apiKey)
	baseURL = strings.TrimSpace(baseURL)
	region = strings.TrimSpace(region)
	if region == "" {
		region = "default"
	}
	var remoteModels []map[string]interface{}
	remoteFetched := false
	// remoteFetchErr records why a requested live fetch produced nothing, so it
	// can be reported when the catalog has no fallback. For a provider that
	// bundles models an unreachable upstream is not worth failing the request
	// over — the catalog is still usable — but for one whose whole model list
	// comes from the live call, an empty result with a swallowed error is
	// indistinguishable from "this provider serves nothing".
	var remoteFetchErr error

	bedrockProvider := strings.EqualFold(providerName, "Bedrock")
	bedrockAPIKeyAuth := false
	if bedrockProvider && apiKey != "" {
		var key struct {
			AuthMode string `json:"auth_mode"`
		}
		if err := json.Unmarshal([]byte(apiKey), &key); err == nil {
			bedrockAPIKeyAuth = key.AuthMode == "bedrock_api_key"
		}
	}

	// Google Cloud lists the models served in the instance's location; the
	// bundled catalog only supplies their types and limits.
	googleCloudLive := strings.EqualFold(providerName, "Google Cloud") && apiKey != ""
	liveCatalog := bedrockAPIKeyAuth || googleCloudLive

	canFetchRemote := baseURL != "" || apiKey != ""
	if bedrockProvider {
		// Bedrock's existing SigV4 modes keep using the static catalog. Only
		// API-key auth needs a live catalog scoped to the supplied credential.
		canFetchRemote = bedrockAPIKeyAuth
	}
	if canFetchRemote {
		providerInfo := dao.GetModelProviderManager().FindProvider(providerName)
		if providerInfo != nil && providerInfo.ModelDriver != nil {
			driver := providerInfo.ModelDriver
			if baseURL != "" {
				driver = driver.NewInstance(map[string]string{region: baseURL})
			}
			if driver != nil {
				apiConfig := &models.APIConfig{ApiKey: &apiKey, Region: &region}
				if liveModels, err := driver.ListModels(ctx, apiConfig); err == nil {
					remoteFetched = true
					for _, m := range liveModels {
						legacyMaxTokens := 0
						if m.ContextLength != nil {
							legacyMaxTokens = *m.ContextLength
						}
						remoteModel := map[string]interface{}{
							"name":        m.Name,
							"model_types": m.ModelTypes,
							// Internal merge hint, removed by mergeProviderModels.
							"model_types_inferred": m.ModelTypesInferred,
							"context_length":       m.ContextLength,
							"max_output":           m.MaxOutput,
							"max_tokens":           legacyMaxTokens,
						}
						if len(m.Features) > 0 {
							remoteModel["features"] = m.Features
						}
						remoteModels = append(remoteModels, remoteModel)
					}
				} else if bedrockAPIKeyAuth {
					return nil, common.NewCodedError(common.CodeServerError, err.Error())
				} else if googleCloudLive {
					return nil, common.NewCodedError(common.CodeDataError, err.Error())
				} else if strings.EqualFold(providerName, "MinerU") {
					return nil, common.NewCodedError(common.CodeDataError, err.Error())
				} else {
					remoteFetchErr = err
				}
			}
		}
	}
	if remoteFetched && liveCatalog {
		if len(remoteModels) == 0 {
			if googleCloudLive {
				return nil, common.NewCodedError(common.CodeDataError, "No Gemini or embedding model is available in this Google Cloud location")
			}
			return nil, common.NewCodedError(common.CodeDataError, "No Bedrock models were discovered")
		}
		staticModels = keepLiveCatalogModels(staticModels, remoteModels)
	}

	// 3. Nothing to show. A failed live fetch is reported here rather than being
	// flattened into an empty list: the model list callback is the only signal
	// the user gets about whether the base URL and key are right, and an empty
	// success makes a wrong credential look like a provider with no models.
	if len(staticModels) == 0 && len(remoteModels) == 0 {
		if remoteFetchErr != nil {
			return nil, common.NewCodedError(common.CodeDataError, remoteFetchErr.Error())
		}
		return []map[string]interface{}{}, nil
	}

	// 4. Merge: static as base, remote overrides on name conflicts.
	result := mergeProviderModels(staticModels, remoteModels)

	// 5. Fill missing model types using only the merged list.
	fillProviderModelMapTypes(result)

	return result, nil
}

// keepLiveCatalogModels returns the catalog models the live listing also
// returned, for providers whose live list is authoritative: a catalog model
// the credentials or location cannot use must not be offered.
func keepLiveCatalogModels(staticModels, remoteModels []map[string]interface{}) []map[string]interface{} {
	remoteNames := make(map[string]struct{}, len(remoteModels))
	for _, model := range remoteModels {
		if name, ok := model["name"].(string); ok {
			remoteNames[providerModelKey(name)] = struct{}{}
		}
	}
	kept := make([]map[string]interface{}, 0, len(staticModels))
	for _, model := range staticModels {
		if name, ok := model["name"].(string); ok {
			if _, exists := remoteNames[providerModelKey(name)]; exists {
				kept = append(kept, model)
			}
		}
	}
	return kept
}

// mergeProviderModels collapses the bundled catalog listing and a live upstream
// listing into a single entry per model, sorted by name.
//
// Names are matched case-insensitively and trimmed — an upstream listing can
// spell a model differently from the catalog (e.g. "GPT-4o" vs "gpt-4o"), and
// both must collapse instead of showing up as two rows. The first spelling seen
// wins, so a model already saved under the catalog's name keeps it.
//
// Remote entries override the catalog entry, with three exceptions: a remote
// entry that carries no model types, or types the driver only guessed from the
// model name (`model_types_inferred`), inherits the catalog's types; a remote
// entry that declares no `features` inherits the catalog's, so a tool-capable
// model stays tool-capable when the upstream listing is silent; and the
// legacy `max_tokens` alias remains the input/context window. `max_output` is
// kept as a separate provider generation ceiling.
func mergeProviderModels(staticModels, remoteModels []map[string]interface{}) []map[string]interface{} {
	merged := make(map[string]map[string]interface{}, len(staticModels)+len(remoteModels))
	for _, m := range staticModels {
		if maxTokens, ok := m["max_tokens"]; !ok || maxTokens == nil {
			if contextLength, ok := m["context_length"]; ok && contextLength != nil {
				m["max_tokens"] = contextLength
			}
		}
		name, ok := m["name"].(string)
		if !ok {
			continue
		}
		key := providerModelKey(name)
		if key == "" {
			continue
		}
		m["name"] = strings.TrimSpace(name)
		merged[key] = m
	}
	for _, m := range remoteModels {
		name, ok := m["name"].(string)
		if !ok {
			continue
		}
		key := providerModelKey(name)
		if key == "" {
			continue
		}
		name = strings.TrimSpace(name)
		inferred, _ := m["model_types_inferred"].(bool)
		delete(m, "model_types_inferred")
		if existing, exists := merged[key]; exists {
			if (len(providerModelMapTypes(m)) == 0 || inferred) && len(providerModelMapTypes(existing)) > 0 {
				m["model_types"] = existing["model_types"]
			}
			if maxTokens, ok := existing["max_tokens"]; ok && maxTokens != nil {
				m["max_tokens"] = maxTokens
			}
			if _, ok := m["features"]; !ok && existing["features"] != nil {
				m["features"] = existing["features"]
			}
			if existingName, ok := existing["name"].(string); ok {
				name = existingName
			}
		}
		m["name"] = name
		merged[key] = m
	}

	result := make([]map[string]interface{}, 0, len(merged))
	for _, m := range merged {
		result = append(result, m)
	}
	sort.Slice(result, func(i, j int) bool {
		ni, _ := result[i]["name"].(string)
		nj, _ := result[j]["name"].(string)
		return providerModelKey(ni) < providerModelKey(nj)
	})
	return result
}

func fillProviderModelMapTypes(result []map[string]interface{}) {
	list := make([]models.ListModelResponse, 0, len(result))
	indexes := make([]int, 0, len(result))
	for i, model := range result {
		name, _ := model["name"].(string)
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		list = append(list, models.ListModelResponse{
			Name:       name,
			ModelTypes: providerModelMapTypes(model),
		})
		indexes = append(indexes, i)
	}
	list = models.FillMissingModelTypes(list)
	for i, model := range list {
		result[indexes[i]]["model_types"] = model.ModelTypes
	}
}

// providerModelKey is the identity of a model name. Upstream listings and the
// bundled catalog can spell the same model with different case or padding, so
// everything that merges or matches models compares this normalized form.
func providerModelKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func providerModelMapTypes(model map[string]interface{}) []string {
	switch modelTypes := model["model_types"].(type) {
	case []string:
		return modelTypes
	case []interface{}:
		types := make([]string, 0, len(modelTypes))
		for _, modelType := range modelTypes {
			if s, ok := modelType.(string); ok {
				types = append(types, s)
			}
		}
		return types
	default:
		return nil
	}
}

func (h *ProviderHandler) ShowModel(c *gin.Context) {
	providerName := c.Param("provider_id_or_name")
	if providerName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
		return
	}
	modelName := c.Param("model_name")
	if modelName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Model name is required")
		return
	}
	if !h.requireModelProviderFeature(c) {
		return
	}
	model, err := dao.GetModelProviderManager().GetModelByName(providerName, modelName)
	if err != nil {
		common.RespondError(c, common.CodeNotFound, err.Error())
		return
	}

	common.RespondSuccess(c, model, "success")
}

func (h *ProviderHandler) CreateProviderInstance(c *gin.Context) {
	common.StartOperationLog(c, "create_provider_instance")
	defer common.FinishOperationLog(c)
	if id := c.Param("provider_id_or_name"); id != "" {
		common.SetOperationResource(c, "provider_id_or_name", id)
	}

	providerName := c.Param("provider_id_or_name")
	if providerName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
		return
	}

	ctx := c.Request.Context()
	var req service.CreateProviderInstanceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	if err := service.ValidateProviderInstanceName(req.InstanceName); err != nil {
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	common.SetOperationResource(c, "instance_id_or_name", req.InstanceName)
	apiKey := service.NormalizeAPIKey(req.APIKey)

	// If the request body only contains "instance_name", create a name-only
	// instance without API key validation or model creation.
	if apiKey == "" && req.BaseURL == "" && req.Region == "" && len(req.ModelInfo) == 0 {
		code, err := h.modelProviderService.CreateNameOnlyProviderInstance(ctx, providerName, req.InstanceName)
		if err != nil {
			common.RespondError(c, code, err.Error())
			return
		}
		common.RespondSuccess(c, nil, "success")
		return
	}

	code, err := h.modelProviderService.CreateProviderInstance(ctx, providerName, req.InstanceName, apiKey, req.BaseURL, req.Region, req.ModelInfo)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}

	common.RespondSuccess(c, nil, "success")
}

func (h *ProviderHandler) ListProviderInstances(c *gin.Context) {
	providerName := c.Param("provider_id_or_name")
	if providerName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
		return
	}

	ctx := c.Request.Context()

	instances, errorCode, err := h.modelProviderService.ListProviderInstances(ctx, providerName)
	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}

	common.RespondSuccessList(c, instances, "success")
}

func (h *ProviderHandler) ShowProviderInstance(c *gin.Context) {
	providerName := c.Param("provider_id_or_name")
	if providerName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
		return
	}

	instanceIDOrName := c.Param("instance_id_or_name")
	if instanceIDOrName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Instance name is required")
		return
	}

	ctx := c.Request.Context()

	instance, errorCode, err := h.modelProviderService.ShowProviderInstance(ctx, providerName, instanceIDOrName)
	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}

	common.RespondSuccess(c, instance, "success")
}

func (h *ProviderHandler) ShowInstanceBalance(c *gin.Context) {
	providerName := c.Param("provider_id_or_name")
	if providerName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
		return
	}

	instanceName := c.Param("instance_id_or_name")
	if instanceName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Instance name is required")
		return
	}

	ctx := c.Request.Context()

	balance, errorCode, err := h.modelProviderService.ShowInstanceBalance(ctx, providerName, instanceName)
	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}

	common.RespondSuccess(c, balance, "success")
}

func (h *ProviderHandler) CheckConnection(c *gin.Context) {
	common.StartOperationLog(c, "test_provider_connection")
	defer common.FinishOperationLog(c)
	if id := c.Param("provider_id_or_name"); id != "" {
		common.SetOperationResource(c, "provider_id_or_name", id)
	}

	providerName := c.Param("provider_id_or_name")
	if providerName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
		return
	}

	ctx := c.Request.Context()
	var req service.CheckConnectionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.Respond(c, http.StatusBadRequest, 400, nil, err.Error())
		return
	}

	if req.InstanceID != "" {
		common.SetOperationResource(c, "instance_id", req.InstanceID)
	}
	errCode, err := h.modelProviderService.CheckConnection(ctx, providerName, req)
	if err != nil {
		common.RespondError(c, errCode, err.Error())
		return
	}

	common.RespondSuccess(c, nil, "success")
}

func (h *ProviderHandler) CheckInstanceConnection(c *gin.Context) {
	common.StartOperationLog(c, "test_provider_connection")
	defer common.FinishOperationLog(c)
	if id := c.Param("provider_id_or_name"); id != "" {
		common.SetOperationResource(c, "provider_id_or_name", id)
	}
	if id := c.Param("instance_id_or_name"); id != "" {
		common.SetOperationResource(c, "instance_id_or_name", id)
	}

	ctx := c.Request.Context()
	providerName := c.Param("provider_id_or_name")
	if providerName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
		return
	}

	instanceName := c.Param("instance_id_or_name")
	if instanceName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Instance name is required")
		return
	}
	instanceInfo, code, err := h.modelProviderService.ShowProviderInstance(ctx, providerName, instanceName)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}

	instanceID, _ := instanceInfo["id"].(string)
	common.SetOperationResource(c, "instance_id", instanceID)

	errorCode, err := h.modelProviderService.CheckConnection(ctx, providerName, service.CheckConnectionRequest{
		UseSavedCredentials: true,
		InstanceID:          instanceID,
	})
	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}

	common.RespondSuccess(c, nil, "success")
}

func (h *ProviderHandler) ListTasks(c *gin.Context) {
	ctx := c.Request.Context()
	providerName := c.Param("provider_id_or_name")
	if providerName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
		return
	}

	instanceName := c.Param("instance_id_or_name")
	if instanceName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Instance name is required")
		return
	}

	listTaskResponse, errorCode, err := h.modelProviderService.ListTasks(ctx, providerName, instanceName)
	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}

	common.RespondSuccessList(c, listTaskResponse, "success")
}

func (h *ProviderHandler) ShowTask(c *gin.Context) {
	ctx := c.Request.Context()
	providerName := c.Param("provider_id_or_name")
	if providerName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
		return
	}

	instanceName := c.Param("instance_id_or_name")
	if instanceName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Instance name is required")
		return
	}

	taskID := c.Param("task_id")
	if taskID == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Task ID is required")
		return
	}

	taskResponse, errorCode, err := h.modelProviderService.ShowTask(ctx, providerName, instanceName, taskID)
	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}

	common.RespondSuccess(c, taskResponse, "success")
}

func (h *ProviderHandler) AlterProviderInstance(c *gin.Context) {
	common.StartOperationLog(c, "update_provider_instance")
	defer common.FinishOperationLog(c)
	if id := c.Param("provider_id_or_name"); id != "" {
		common.SetOperationResource(c, "provider_id_or_name", id)
	}
	if id := c.Param("instance_id_or_name"); id != "" {
		common.SetOperationResource(c, "instance_id_or_name", id)
	}

	ctx := c.Request.Context()
	providerName := c.Param("provider_id_or_name")
	if providerName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
		return
	}

	instanceName := c.Param("instance_id_or_name")
	if instanceName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Instance name is required")
		return
	}

	var req service.AlterProviderInstanceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, err.Error())
		return
	}

	code, err := h.modelProviderService.AlterProviderInstance(ctx, providerName, instanceName, req.InstanceName, req.APIKey, req.ClearAPIKey, req.BaseURL, req.Region, *req.ModelInfo)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}

	common.RespondSuccess(c, nil, "success")
}

func (h *ProviderHandler) DropProviderInstance(c *gin.Context) {
	common.StartOperationLog(c, "delete_provider_instances")
	defer common.FinishOperationLog(c)
	if id := c.Param("provider_id_or_name"); id != "" {
		common.SetOperationResource(c, "provider_id_or_name", id)
	}

	providerName := c.Param("provider_id_or_name")
	if providerName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
		return
	}
	var req service.DropProviderInstanceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	common.SetOperationResource(c, "instance_ids_or_names", req.Instances)
	ctx := c.Request.Context()

	code, err := h.modelProviderService.DropProviderInstances(ctx, providerName, req.Instances)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}

	common.RespondSuccess(c, nil, "success")
}

func (h *ProviderHandler) ListInstanceModels(c *gin.Context) {
	ctx := c.Request.Context()
	providerName := c.Param("provider_id_or_name")
	if providerName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
		return
	}
	instanceName := c.Param("instance_id_or_name")
	if instanceName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Instance name is required")
		return
	}

	keywords := ""
	if queryKeywords := c.Query("supported"); queryKeywords != "" {
		keywords = queryKeywords
	}

	// convert keywords to small case
	keywords = strings.ToLower(keywords)
	if keywords == "true" {
		// list supported models

		modelList, err := h.fetchSavedProviderModels(ctx, providerName, instanceName, service.SavedProviderModelOptions{ProviderID: providerName, InstanceID: instanceName})
		if err != nil {
			common.RespondError(c, common.CodeServerError, err.Error())
			return
		}

		common.RespondSuccessList(c, modelList, "success")
		return
	}

	modelInstances, err := h.modelProviderService.ListInstanceModels(ctx, providerName, instanceName)
	if err != nil {
		common.RespondError(c, common.CodeNotFound, err.Error())
		return
	}
	common.RespondSuccessList(c, modelInstances, "success")
}

func (h *ProviderHandler) AlterModel(c *gin.Context) {
	common.StartOperationLog(c, "update_provider_model")
	defer common.FinishOperationLog(c)
	if id := c.Param("provider_id_or_name"); id != "" {
		common.SetOperationResource(c, "provider_id_or_name", id)
	}
	if id := c.Param("instance_id_or_name"); id != "" {
		common.SetOperationResource(c, "instance_id_or_name", id)
	}

	providerName := c.Param("provider_id_or_name")
	if providerName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
		return
	}

	instanceName := c.Param("instance_id_or_name")
	if instanceName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Instance name is required")
		return
	}

	var req service.AlterModelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	modelName := strings.TrimPrefix(c.Param("model_name"), "/")
	modelName = strings.TrimSpace(modelName)
	modelID := strings.TrimSpace(req.ModelID)

	if modelName != "" {
		common.SetOperationResource(c, "model_name", modelName)
	}
	if modelID != "" {
		common.SetOperationResource(c, "model_id", modelID)
	}
	if modelName == "" && modelID == "" {
		common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, "model_name or model_id is required")
		return
	}

	status := strings.TrimSpace(req.Status)
	if status != "" && status != "active" && status != "inactive" {
		common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, "status must be 'active' or 'inactive'")
		return
	}

	updateDict := make(map[string]interface{})
	if status != "" {
		updateDict["status"] = status
	}
	if req.MaxTokens > 0 {
		updateDict["max_tokens"] = req.MaxTokens
	}
	if req.ModelType != nil {
		updateDict["model_type"] = req.ModelType
	}
	if req.Extra != nil {
		updateDict["extra"] = req.Extra
	}

	if len(updateDict) == 0 {
		common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, "at least one update field is required besides model_name or model_id")
		return
	}

	ctx := c.Request.Context()
	code, err := h.modelProviderService.AlterModel(ctx, providerName, instanceName, modelName, modelID, updateDict)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}

	common.RespondSuccess(c, nil, "success")
}

func prepareProviderInstance(providerName, instanceName, reqProviderName, reqInstanceName string) error {
	if providerName == "" {
		return errors.New("provider name is required")
	}

	if instanceName == "" {
		return errors.New("instance name is required")
	}

	if reqProviderName != "" && !strings.EqualFold(reqProviderName, providerName) {
		return errors.New("provider name does not match path")
	}

	if reqInstanceName != "" && !strings.EqualFold(reqInstanceName, instanceName) {
		return errors.New("instance name does not match path")
	}

	return nil
}

func (h *ProviderHandler) AddModel(c *gin.Context) {
	common.StartOperationLog(c, "add_provider_model")
	defer common.FinishOperationLog(c)
	if id := c.Param("provider_id_or_name"); id != "" {
		common.SetOperationResource(c, "provider_id_or_name", id)
	}
	if id := c.Param("instance_id_or_name"); id != "" {
		common.SetOperationResource(c, "instance_id_or_name", id)
	}

	var req service.AddModelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		println("JSON bind error: %v (type: %T)", err, err)
		common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, err.Error())
		return
	}

	req.ProviderName = c.Param("provider_id_or_name")
	req.InstanceName = c.Param("instance_id_or_name")

	if req.ProviderName == "" || req.InstanceName == "" {
		common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, "provider_name and instance_name are required")
		return
	}

	if req.ModelName == "" {
		common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, "model_name is required")
		return
	}

	common.SetOperationResource(c, "model_name", req.ModelName)
	ctx := c.Request.Context()

	code, err := h.modelProviderService.AddModel(ctx, &req)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}

	common.RespondError(c, code, "success")
}

func (h *ProviderHandler) DropInstanceModels(c *gin.Context) {
	common.StartOperationLog(c, "delete_provider_models")
	defer common.FinishOperationLog(c)
	if id := c.Param("provider_id_or_name"); id != "" {
		common.SetOperationResource(c, "provider_id_or_name", id)
	}
	if id := c.Param("instance_id_or_name"); id != "" {
		common.SetOperationResource(c, "instance_id_or_name", id)
	}

	providerName := c.Param("provider_id_or_name")
	if providerName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
		return
	}
	instanceName := c.Param("instance_id_or_name")
	if instanceName == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "Instance name is required")
		return
	}

	var req service.DropInstanceModelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}
	if len(req.ModelNames) == 0 {
		common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, "model_name is required")
		return
	}

	common.SetOperationResource(c, "model_names", req.ModelNames)
	ctx := c.Request.Context()

	code, err := h.modelProviderService.DropInstanceModels(ctx, providerName, instanceName, req.ModelNames)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}

	common.RespondSuccess(c, nil, "success")
}

type ChatToModelRequest struct {
	Question     string                   `json:"question,omitempty"`
	Query        string                   `json:"query,omitempty"`
	ProviderName *string                  `json:"provider_name"`
	InstanceName *string                  `json:"instance_name"`
	ModelName    *string                  `json:"model_name"`
	ModelID      *string                  `json:"model_id"`
	Messages     []map[string]interface{} `json:"messages"`
	Stream       bool                     `json:"stream"`
	Thinking     bool                     `json:"thinking"`
	Effort       *string                  `json:"effort"`
	Verbosity    *string                  `json:"verbosity"`
}

func (h *ProviderHandler) ChatToModel(c *gin.Context) {
	ctx := c.Request.Context()
	var req ChatToModelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		println("JSON bind error: %v (type: %T)", err, err)
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	question, err := service.ResolveCompletionQuestion(req.Question, req.Query, req.Messages)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}
	if req.Question != "" || req.Query != "" {
		req.Messages = []map[string]interface{}{{"role": "user", "content": question}}
	}
	if len(req.Messages) > 0 {
		req.Messages = req.Messages[len(req.Messages)-1:]
	}
	if req.ModelID == nil {
		if req.ProviderName == nil || *req.ProviderName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
			return
		}

		if req.InstanceName == nil || *req.InstanceName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Instance name is required")
			return
		}

		if req.ModelName == nil || *req.ModelName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Model name is required")
			return
		}
	} else {
		if *req.ModelID == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Model ID is empty")
			return
		}
	}
	modelRef := ""
	if req.ModelID != nil {
		modelRef = *req.ModelID
	} else {
		modelRef = fmt.Sprintf("%s@%s@%s", *req.ModelName, *req.InstanceName, *req.ProviderName)
	}

	requireThinkingOff := !req.Thinking && req.Effort != nil && *req.Effort == "none"
	if !req.Thinking {
		req.Effort = nil
		req.Verbosity = nil
	}

	chatConfig := models.ChatConfig{
		Thinking:           &req.Thinking,
		RequireThinkingOff: requireThinkingOff,
		Stream:             &req.Stream,
		Vision:             nil,
		Stop:               &[]string{},
		DoSample:           nil,
		MaxTokens:          nil,
		Temperature:        nil,
		TopP:               nil,
		Effort:             req.Effort,
		Verbosity:          req.Verbosity,
	}

	email := c.GetString("email")
	modelUsage := common.ModelUsage{
		UserEmail: email,
		Type:      "chat",
		StartAt:   time.Now(),
	}
	if req.ProviderName != nil {
		modelUsage.ProviderName = *req.ProviderName
	}
	if req.ModelName != nil {
		modelUsage.ModelName = *req.ModelName
	}
	// Check if it's a stream request
	if req.Stream {
		// Set SSE headers
		clearResponseWriteDeadline(c)
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("Connection", "keep-alive")
		c.Writer.WriteHeader(http.StatusOK)
		c.Writer.Flush()

		// Create sender function that writes directly to response
		sender := func(content, reasoningContent *string) error {
			// Check for [DONE] marker (OpenAI compatible)
			if content != nil {
				if *content == "[DONE]" {
					c.SSEvent("done", "[DONE]")
					return nil
				}
				message := fmt.Sprintf("[MESSAGE]%s", *content)
				c.SSEvent("message", message)
				c.Writer.Flush()
			}

			if reasoningContent != nil {
				message := fmt.Sprintf("[REASONING]%s", *reasoningContent)
				c.SSEvent("message", message)
				c.Writer.Flush()
			}

			//logger.Info(data)
			return nil
		}

		// Convert []map[string]interface{} to []models.Message
		messages := make([]models.Message, len(req.Messages))
		for i, msg := range req.Messages {
			role, _ := msg["role"].(string)
			content := msg["content"]
			messages[i] = models.Message{Role: role, Content: content}
		}

		// Stream response using sender function (the best performance, no channel)
		errorCode, err := h.modelCallService.ChatToModelStreamWithSender(
			ctx,
			modelRef,
			messages,
			&chatConfig,
			&modelUsage,
			sender,
		)

		if errorCode != common.CodeSuccess {
			c.SSEvent("error", err.Error())
		}
		return
	}

	// Non-stream response
	var response *models.ChatResponse
	var errorCode common.ErrorCode

	// Convert []map[string]interface{} to []models.Message
	messages := make([]models.Message, len(req.Messages))
	for i, msg := range req.Messages {
		role, _ := msg["role"].(string)
		content := msg["content"]
		messages[i] = models.Message{Role: role, Content: content}
	}
	response, errorCode, err = h.modelCallService.ChatToModelWithMessages(
		ctx,
		modelRef,
		messages,
		&chatConfig,
		&modelUsage,
	)

	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":              0,
		"reasoning_content": response.ReasonContent,
		"answer":            response.Answer,
		"usage":             response.Usage,
	})
}

type EmbedTextRequest struct {
	ProviderName *string  `json:"provider_name"`
	InstanceName *string  `json:"instance_name"`
	ModelName    *string  `json:"model_name"`
	ModelID      *string  `json:"model_id"`
	Texts        []string `json:"texts"`
	Dimension    int      `json:"dimension"`
}

func (h *ProviderHandler) EmbedText(c *gin.Context) {
	ctx := c.Request.Context()
	var req EmbedTextRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		println("JSON bind error: %v (type: %T)", err, err)
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	if req.ModelID == nil {
		if req.ProviderName == nil || *req.ProviderName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
			return
		}

		if req.InstanceName == nil || *req.InstanceName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Instance name is required")
			return
		}

		if req.ModelName == nil || *req.ModelName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Model name is required")
			return
		}
	} else {
		if *req.ModelID == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Model ID is empty")
			return
		}
	}

	modelRef := ""
	if req.ModelID != nil {
		modelRef = *req.ModelID
	} else {
		modelRef = fmt.Sprintf("%s@%s@%s", *req.ModelName, *req.InstanceName, *req.ProviderName)
	}

	embeddingConfig := models.EmbeddingConfig{
		Dimension: req.Dimension,
	}

	// Non-stream response
	var response []models.EmbeddingData
	var errorCode common.ErrorCode
	var err error

	response, errorCode, err = h.modelCallService.EmbedText(ctx, modelRef, req.Texts, &embeddingConfig)
	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}

	common.RespondSuccessList(c, response, "success")
}

type RerankDocumentRequest struct {
	ProviderName *string  `json:"provider_name"`
	InstanceName *string  `json:"instance_name"`
	ModelName    *string  `json:"model_name"`
	ModelID      *string  `json:"model_id"`
	Query        string   `json:"query"`
	Documents    []string `json:"documents"`
	TopN         int      `json:"top_n"`
}

func (h *ProviderHandler) RerankDocument(c *gin.Context) {
	ctx := c.Request.Context()
	var req RerankDocumentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		println("JSON bind error: %v (type: %T)", err, err)
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	if req.ModelID == nil {
		if req.ProviderName == nil || *req.ProviderName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
			return
		}

		if req.InstanceName == nil || *req.InstanceName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Instance name is required")
			return
		}

		if req.ModelName == nil || *req.ModelName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Model name is required")
			return
		}
	} else {
		if *req.ModelID == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Model ID is empty")
			return
		}
	}

	modelRef := ""
	if req.ModelID != nil {
		modelRef = *req.ModelID
	} else {
		modelRef = fmt.Sprintf("%s@%s@%s", *req.ModelName, *req.InstanceName, *req.ProviderName)
	}

	rerankConfig := models.RerankConfig{
		TopN: req.TopN,
	}

	// Non-stream response
	var response *models.RerankResponse
	var errorCode common.ErrorCode
	var err error

	response, errorCode, err = h.modelCallService.RerankDocument(ctx, modelRef, req.Query, req.Documents, &rerankConfig)
	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}
	common.RespondSuccessList(c, response.Data, "success")
}

type TranscribeAudioRequest struct {
	ProviderName *string           `json:"provider_name"`
	InstanceName *string           `json:"instance_name"`
	ModelName    *string           `json:"model_name"`
	ModelID      *string           `json:"model_id"`
	File         *string           `json:"file"`
	Language     []string          `json:"language"`
	Prompt       int               `json:"prompt"`
	Stream       bool              `json:"stream"`
	ASRConfig    *models.ASRConfig `json:"asr_config"`
}

func (h *ProviderHandler) TranscribeAudio(c *gin.Context) {
	ctx := c.Request.Context()
	var req TranscribeAudioRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		println("JSON bind error: %v (type: %T)", err, err)
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	if req.ModelID == nil {
		if req.ProviderName == nil || *req.ProviderName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
			return
		}

		if req.InstanceName == nil || *req.InstanceName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Instance name is required")
			return
		}

		if req.ModelName == nil || *req.ModelName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Model name is required")
			return
		}
	} else {
		if *req.ModelID == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Model ID is empty")
			return
		}
	}

	modelRef := ""
	if req.ModelID != nil {
		modelRef = *req.ModelID
	} else {
		modelRef = fmt.Sprintf("%s@%s@%s", *req.ModelName, *req.InstanceName, *req.ProviderName)
	}

	asrConfig := models.ASRConfig{}
	if req.ASRConfig != nil {
		asrConfig = *req.ASRConfig
	}

	// Check if it's a stream request
	if req.Stream {
		// Set SSE headers
		clearResponseWriteDeadline(c)
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("Connection", "keep-alive")
		c.Writer.WriteHeader(http.StatusOK)
		c.Writer.Flush()

		// Create sender function that writes directly to response
		sender := func(content, reasoningContent *string) error {
			// Check for [DONE] marker (OpenAI compatible)
			if content != nil {
				if *content == "[DONE]" {
					c.SSEvent("done", "[DONE]")
					return nil
				}
				message := fmt.Sprintf("[MESSAGE]%s", *content)
				c.SSEvent("message", message)
				c.Writer.Flush()
			}

			if reasoningContent != nil {
				message := fmt.Sprintf("[REASONING]%s", *reasoningContent)
				c.SSEvent("message", message)
				c.Writer.Flush()
			}

			//logger.Info(data)
			return nil
		}

		// Stream response using sender function ( the best performance, no channel)
		errorCode, err := h.modelCallService.TranscribeAudioStream(ctx, modelRef, req.File, &asrConfig, sender)
		if errorCode != common.CodeSuccess {
			c.SSEvent("error", err.Error())
		}
		return
	}

	// Non-stream response
	var response *models.ASRResponse
	var errorCode common.ErrorCode
	var err error

	response, errorCode, err = h.modelCallService.TranscribeAudio(ctx, modelRef, req.File, &asrConfig)
	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}

	common.RespondSuccess(c, response, "success")
}

type AudioSpeechRequest struct {
	ProviderName *string           `json:"provider_name"`
	InstanceName *string           `json:"instance_name"`
	ModelName    *string           `json:"model_name"`
	ModelID      *string           `json:"model_id"`
	Text         *string           `json:"text"`
	Stream       bool              `json:"stream"`
	TTSConfig    *models.TTSConfig `json:"tts_config"`
}

func (h *ProviderHandler) AudioSpeech(c *gin.Context) {
	ctx := c.Request.Context()
	var req AudioSpeechRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		println("JSON bind error: %v (type: %T)", err, err)
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	if req.ModelID == nil {
		if req.ProviderName == nil || *req.ProviderName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
			return
		}

		if req.InstanceName == nil || *req.InstanceName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Instance name is required")
			return
		}

		if req.ModelName == nil || *req.ModelName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Model name is required")
			return
		}
	} else {
		if *req.ModelID == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Model ID is empty")
			return
		}
	}

	modelRef := ""
	if req.ModelID != nil {
		modelRef = *req.ModelID
	} else {
		modelRef = fmt.Sprintf("%s@%s@%s", *req.ModelName, *req.InstanceName, *req.ProviderName)
	}

	ttsConfig := models.TTSConfig{}
	if req.TTSConfig != nil {
		ttsConfig = *req.TTSConfig
	}

	// Check if it's a stream request
	if req.Stream {
		// Set SSE headers
		clearResponseWriteDeadline(c)
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("Connection", "keep-alive")
		c.Writer.WriteHeader(http.StatusOK)
		c.Writer.Flush()

		// Create sender function that writes directly to response
		sender := func(content, reasoningContent *string) error {
			// Check for [DONE] marker (OpenAI compatible)
			if content != nil {
				if *content == "[DONE]" {
					c.SSEvent("done", "[DONE]")
					return nil
				}
				message := fmt.Sprintf("[MESSAGE]%s", *content)
				c.SSEvent("message", message)
				c.Writer.Flush()
			}

			if reasoningContent != nil {
				message := fmt.Sprintf("[REASONING]%s", *reasoningContent)
				c.SSEvent("message", message)
				c.Writer.Flush()
			}

			//logger.Info(data)
			return nil
		}

		// Stream response using sender function ( the best performance, no channel)
		errorCode, err := h.modelCallService.AudioSpeechStream(ctx, modelRef, req.Text, &ttsConfig, sender)
		if errorCode != common.CodeSuccess {
			c.SSEvent("error", err.Error())
		}
		return
	}

	// Non-stream response
	var response *models.TTSResponse
	var errorCode common.ErrorCode
	var err error

	response, errorCode, err = h.modelCallService.AudioSpeech(ctx, modelRef, req.Text, &ttsConfig)
	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}

	common.RespondSuccess(c, response, "success")
}

type OCRFileRequest struct {
	ProviderName *string `json:"provider_name"`
	InstanceName *string `json:"instance_name"`
	ModelName    *string `json:"model_name"`
	ModelID      *string `json:"model_id"`
	Content      []byte  `json:"content"`
	URL          *string `json:"url"`
}

func (h *ProviderHandler) OCRFile(c *gin.Context) {
	ctx := c.Request.Context()
	var req OCRFileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		println("JSON bind error: %v (type: %T)", err, err)
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	if req.ModelID == nil {
		if req.ProviderName == nil || *req.ProviderName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
			return
		}

		if req.InstanceName == nil || *req.InstanceName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Instance name is required")
			return
		}

		if req.ModelName == nil || *req.ModelName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Model name is required")
			return
		}
	} else {
		if *req.ModelID == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Model ID is empty")
			return
		}
	}

	modelRef := ""
	if req.ModelID != nil {
		modelRef = *req.ModelID
	} else {
		modelRef = fmt.Sprintf("%s@%s@%s", *req.ModelName, *req.InstanceName, *req.ProviderName)
	}

	OCRConfig := models.OCRConfig{}

	// Non-stream response
	var response *models.OCRFileResponse
	var errorCode common.ErrorCode
	var err error

	response, errorCode, err = h.modelCallService.OCRFile(ctx, modelRef, req.Content, req.URL, &OCRConfig)
	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}

	common.RespondSuccess(c, response, "success")
}

type ParseFileRequest struct {
	ProviderName *string `json:"provider_name"`
	InstanceName *string `json:"instance_name"`
	ModelName    *string `json:"model_name"`
	ModelID      *string `json:"model_id"`
	Content      []byte  `json:"content"`
	URL          *string `json:"url"`
	// Optional MinerU async /file/parse overrides (setup → provider api_key JSON → env).
	Backend   *string `json:"backend"`
	ServerURL *string `json:"server_url"`
}

func (h *ProviderHandler) ParseFile(c *gin.Context) {
	ctx := c.Request.Context()
	var req ParseFileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		println("JSON bind error: %v (type: %T)", err, err)
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	if req.ModelID == nil {
		if req.ProviderName == nil || *req.ProviderName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Provider name is required")
			return
		}

		if req.InstanceName == nil || *req.InstanceName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Instance name is required")
			return
		}

		if req.ModelName == nil || *req.ModelName == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Model name is required")
			return
		}
	} else {
		if *req.ModelID == "" {
			common.Respond(c, http.StatusBadRequest, 400, nil, "Model ID is empty")
			return
		}
	}

	modelRef := ""
	if req.ModelID != nil {
		modelRef = *req.ModelID
	} else {
		modelRef = fmt.Sprintf("%s@%s@%s", *req.ModelName, *req.InstanceName, *req.ProviderName)
	}

	parseFileConfig := models.ParseFileConfig{}
	if req.Backend != nil {
		parseFileConfig.Backend = strings.TrimSpace(*req.Backend)
	}
	if req.ServerURL != nil {
		parseFileConfig.ServerURL = strings.TrimRight(strings.TrimSpace(*req.ServerURL), "/")
	}

	// Non-stream response
	var response *models.ParseFileResponse
	var errorCode common.ErrorCode
	var err error

	response, errorCode, err = h.modelCallService.ParseFile(ctx, modelRef, req.Content, req.URL, &parseFileConfig)
	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}

	common.RespondSuccess(c, response, "success")
}

// ListModelsForUserInTenant handles GET /api/v1/models for the authenticated
// user and selected tenant context.
func (h *ProviderHandler) ListModelsForUserInTenant(c *gin.Context) {
	modelType := c.Query("type")
	ownerIDs := getOwnerIDs(c)
	accessUserID := c.Query("access_user_id")
	ctx := c.Request.Context()

	models, code, err := h.modelProviderService.ListModelsForUserInTenant(ctx, "", ownerIDs, accessUserID, modelType)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}

	common.RespondSuccessList(c, models, "success")
}
