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
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"

	"gorm.io/gorm"
)

// tenantPDFParserEngine identifies parser backends, not generic ModelDrivers.
// Their tenant records are resolved directly through the existing DAOs because
// SoMark and OpenDataLoader do not have a chat/OCR driver in conf/models.
func tenantPDFParserEngine(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "somark":
		return "somark"
	case "opendataloader":
		return "opendataloader"
	}
	return ""
}

// These whole-page OCR drivers require an explicit engine and a separate
// model selector. A stale layout_recognizer alone must not activate them.
func explicitPDFOCRProvider(name string) string {
	switch strings.ToLower(name) {
	case "xiaomiocr":
		return "XiaomiOCR"
	case "ovisocr3":
		return "OvisOCR3"
	}
	return ""
}

func dispatchExplicitPageOCR(ctx context.Context, db *gorm.DB, filename string, binary []byte, tenantID, provider string, setup schema.ParserSetup) (parser.ParseResult, error) {
	selector := strings.TrimSpace(getStringOr(setup, "layout_recognizer", ""))
	if selector == "" {
		return parser.ParseResult{}, fmt.Errorf("parser: %s requires layout_recognizer", provider)
	}
	if db == nil {
		return parser.ParseResult{}, fmt.Errorf("parser: %s model resolution requires a database", provider)
	}
	return dispatchSelectedOCRPDF(ctx, db, filename, binary, tenantID, selector, provider, setup)
}

var errStalePDFLayout = errors.New("parser: deleted layout model for plain text")

// maybeDispatchTenantPDFParser resolves an explicit model at execution time.
// Bare engine names retain setup/environment-based parsing. A selected tenant
// reference never falls back to another instance, environment settings or VLM.
func maybeDispatchTenantPDFParser(ctx context.Context, db *gorm.DB, filename string, binary []byte, tenantID string, setup schema.ParserSetup) (parser.ParseResult, bool, error) {
	method := strings.TrimSpace(getStringOr(setup, "parse_method", ""))
	if engine, _ := monkeyOCRSelection(method, ""); engine != "" {
		if _, ok := setup[keyLayoutRecognizer].(string); !ok && setup[keyLayoutRecognizer] != nil {
			return parser.ParseResult{}, true, fmt.Errorf("parser: %s layout_recognizer must be a string", engine)
		}
		// A conflicting SoMark/OpenDataLoader instance must not take over.
		return parser.ParseResult{}, false, nil
	}
	if provider := explicitPDFOCRProvider(method); provider != "" {
		res, err := dispatchExplicitPageOCR(ctx, db, filename, binary, tenantID, provider, setup)
		return res, true, err
	}
	selector, selected := resolvePDFVisionModelID(setup)
	if !selected {
		return parser.ParseResult{}, false, nil
	}
	var selection *tenantPDFParserSelection
	var err error
	if strings.Contains(selector, "@") {
		selection, err = tenantPDFParserByName(ctx, db, tenantID, selector)
	} else {
		selection, err = tenantPDFParserByID(ctx, db, tenantID, selector, method)
	}
	if err != nil {
		return parser.ParseResult{}, true, err
	}
	if selection == nil {
		return parser.ParseResult{}, false, nil
	}
	pdf, err := selection.newParser(ctx, db, tenantID, setup)
	if err != nil {
		return parser.ParseResult{}, true, err
	}
	result := pdf.ParseWithResult(ctx, filename, binary)
	if result.Err != nil {
		return result, true, result.Err
	}
	if result.File == nil {
		result.File = make(map[string]any)
	}
	result.File["parse_method"] = selector
	return result, true, nil
}

// A nil selection without an error leaves the reference for another backend.
type tenantPDFParserSelection struct {
	engine   string
	model    *entity.TenantModel
	provider *entity.TenantModelProvider
	instance *entity.TenantModelInstance
}

func tenantPDFParserByName(ctx context.Context, db *gorm.DB, tenantID, selector string) (*tenantPDFParserSelection, error) {
	modelName, instanceName, providerName, err := common.ParseCompositeModelName(selector)
	engine := tenantPDFParserEngine(providerName)
	if engine == "" {
		return nil, nil
	}
	if err != nil || strings.TrimSpace(modelName) == "" || strings.TrimSpace(instanceName) == "" {
		return nil, fmt.Errorf("parser: invalid %s model reference", engine)
	}
	if db == nil {
		return nil, fmt.Errorf("parser: %s model resolution requires a database", engine)
	}
	if engine == "somark" {
		providerName = "SoMark"
	} else {
		providerName = "OpenDataLoader"
	}
	owner, err := dao.NewUserTenantDAO().GetOwnerByTenantID(ctx, db, tenantID)
	if err != nil {
		return nil, fmt.Errorf("parser: tenant owner lookup: %w", err)
	}
	s := &tenantPDFParserSelection{engine: engine}
	s.provider, err = dao.NewTenantModelProviderDAO().GetByTenantIDAndUserIDAndProviderName(ctx, db, tenantID, owner.UserID, providerName)
	if err == nil {
		_, err = authorizeTenantModelProviderDispatch(ctx, db, tenantID, s.provider)
	}
	if err == nil {
		s.instance, err = dao.NewTenantModelInstanceDAO().GetByProviderIDAndInstanceName(ctx, db, s.provider.ID, instanceName)
	}
	if err == nil {
		s.model, err = dao.NewTenantModelDAO().GetByProviderIDAndInstanceIDAndModelTypeAndModelName(
			ctx, db, s.provider.ID, s.instance.ID, int(entity.ModelTypeOCR), modelName)
	}
	if err != nil {
		return nil, fmt.Errorf("parser: tenant PDF model lookup: %w", err)
	}
	return s, nil
}

func tenantPDFParserByID(ctx context.Context, db *gorm.DB, tenantID, selector, method string) (*tenantPDFParserSelection, error) {
	// Let the dedicated PaddleOCR resolver authorize the ID before any model lookup.
	if strings.EqualFold(method, "paddleocr") || db == nil {
		return nil, nil
	}
	model, err := dao.NewTenantModelDAO().GetByID(ctx, db, selector)
	// Changing only parse_method can leave a deleted model ID in
	// layout_recognizer. A live layout model can still select OCR or VLM.
	if errors.Is(err, gorm.ErrRecordNotFound) && parser.IsPlainTextPDFMethod(method) {
		return nil, errStalePDFLayout
	}
	s := &tenantPDFParserSelection{model: model}
	if err == nil {
		s.provider, err = dao.NewTenantModelProviderDAO().GetByID(ctx, db, model.ProviderID)
	}
	if err == nil {
		s.engine = tenantPDFParserEngine(s.provider.ProviderName)
		if s.engine == "" {
			return nil, nil
		}
		_, err = authorizeTenantModelProviderDispatch(ctx, db, tenantID, s.provider)
	}
	if err == nil {
		s.instance, err = dao.NewTenantModelInstanceDAO().GetByID(ctx, db, model.InstanceID)
	}
	if err != nil {
		return nil, fmt.Errorf("parser: tenant PDF model lookup: %w", err)
	}
	return s, nil
}

func (s *tenantPDFParserSelection) newParser(ctx context.Context, db *gorm.DB, tenantID string, setup schema.ParserSetup) (*parser.PDFParser, error) {
	if err := authorizeTenantModelDispatch(ctx, db, tenantID, s.model, s.provider, s.instance); err != nil {
		return nil, fmt.Errorf("parser: selected PDF model is not accessible: %w", err)
	}
	if s.model.Status != "active" || s.instance.Status != "active" || !entity.ModelType(s.model.ModelType).Has(entity.ModelTypeOCR) {
		return nil, fmt.Errorf("parser: selected PDF model and instance must be active OCR configuration")
	}
	baseURL, apiKey, err := tenantPDFParserCredentials(s.engine, s.instance)
	if err != nil {
		return nil, err
	}
	options := maps.Clone(setup)
	if s.engine == "somark" && strings.TrimSpace(s.model.Extra) != "" {
		if err := applySoMarkModelOptions(options, s.model.Extra); err != nil {
			return nil, err
		}
	}
	pdf := parser.NewPDFParser()
	pdf.ConfigureFromSetup(options)
	pdf.ParseMethod = s.engine
	pdf.RemoveTOC = false // maybeDispatchPDFVision removes it from the whole document
	pdf.UseTenantModelConfig = true
	if s.engine == "somark" {
		pdf.SoMarkBaseURL, pdf.SoMarkAPIKey = baseURL, apiKey
	} else {
		pdf.OpenDataLoaderAPIServer, pdf.OpenDataLoaderAPIKey = baseURL, apiKey
	}
	return pdf, nil
}

func applySoMarkModelOptions(options schema.ParserSetup, raw string) error {
	var extra map[string]any
	if err := json.Unmarshal([]byte(raw), &extra); err != nil {
		return fmt.Errorf("parser: invalid selected PDF model options")
	}
	// Only non-secret parser options belong here. Explicit pipeline options
	// win; credentials and endpoint always come from the selected instance.
	for _, key := range []string{
		"somark_image_format", "somark_formula_format", "somark_table_format", "somark_cs_format",
		"somark_enable_text_cross_page", "somark_enable_table_cross_page",
		"somark_enable_title_level_recognition", "somark_enable_inline_image",
		"somark_enable_table_image", "somark_enable_image_understanding", "somark_keep_header_footer",
		"somark_enable_page_rotate",
	} {
		value, ok := extra[key]
		if _, explicit := options[key]; !ok || explicit {
			continue
		}
		_, valid := value.(bool)
		if strings.HasSuffix(key, "_format") {
			_, valid = value.(string)
		}
		if !valid {
			return fmt.Errorf("parser: invalid selected PDF model option %s", key)
		}
		options[key] = value
	}
	return nil
}

// tenantPDFParserCredentials accepts instance-card JSON and ordinary key/base
// URL storage. Missing optional keys stay empty, never borrowing a global key.
func tenantPDFParserCredentials(engine string, instance *entity.TenantModelInstance) (string, string, error) {
	var extra struct {
		BaseURL string `json:"base_url"`
	}
	if strings.TrimSpace(instance.Extra) != "" {
		if err := json.Unmarshal([]byte(instance.Extra), &extra); err != nil {
			return "", "", fmt.Errorf("parser: invalid selected PDF instance settings")
		}
	}
	baseURL := strings.TrimSpace(extra.BaseURL)
	key := instance.APIKey
	if strings.HasPrefix(strings.TrimSpace(key), "{") {
		var config map[string]any
		if err := json.Unmarshal([]byte(key), &config); err != nil {
			return "", "", fmt.Errorf("parser: invalid selected PDF instance credentials")
		}
		if nested, ok := config["api_key"].(map[string]any); ok {
			config = nested
		}
		for _, field := range []string{
			engine + "_apiserver", engine + "_base_url", strings.ToUpper(engine) + "_APISERVER",
			strings.ToUpper(engine) + "_BASE_URL", "base_url", engine + "_api_key",
			strings.ToUpper(engine) + "_API_KEY", "api_key",
		} {
			if value, ok := config[field]; ok && value != nil {
				if _, ok := value.(string); !ok {
					return "", "", fmt.Errorf("parser: invalid selected PDF instance credential field %s", field)
				}
			}
		}
		if baseURL == "" {
			baseURL = modelModule.ProviderJSONConfigValue(key,
				engine+"_apiserver", engine+"_base_url", strings.ToUpper(engine)+"_APISERVER",
				strings.ToUpper(engine)+"_BASE_URL", "base_url")
		}
		key = modelModule.ProviderJSONConfigValue(key, engine+"_api_key", strings.ToUpper(engine)+"_API_KEY", "api_key")
	}
	if baseURL == "" {
		return "", "", fmt.Errorf("parser: selected %s instance requires an endpoint", engine)
	}
	return baseURL, strings.TrimSpace(key), nil
}
