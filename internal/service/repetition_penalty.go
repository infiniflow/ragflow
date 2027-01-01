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

package service

import (
	"context"
	"errors"
	"maps"

	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/permission"
)

type modelRefResolver interface {
	ResolveInfo(ctx context.Context, modelType entity.ModelType, modelRef string) (*modelModule.ModelInfo, error)
	DefaultModelReference(ctx context.Context, modelType entity.ModelType) (string, error)
}

// ValidateRepetitionPenalty checks a penalty sent with a request.
func ValidateRepetitionPenalty(value *float64) error {
	if value != nil && *value <= 0 {
		return errors.New("`repetition_penalty` must be greater than 0.")
	}
	return nil
}

// validateGenerationLimits checks the OpenAI request fields that must be positive.
func validateGenerationLimits(maxTokens *int, repetitionPenalty *float64) error {
	if maxTokens != nil && *maxTokens <= 0 {
		return errors.New("`max_tokens` must be greater than 0.")
	}
	return ValidateRepetitionPenalty(repetitionPenalty)
}

// sameChatModel reports whether two references name one model. A model can be
// referenced by its tenant model row ID or by its composite name.
func sameChatModel(ctx context.Context, resolver modelRefResolver, a, b string) bool {
	if a == b {
		return true
	}
	if a == "" || b == "" {
		return false
	}
	resolve := func(ref string) *modelModule.ModelInfo {
		for _, modelType := range []entity.ModelType{entity.ModelTypeChat, entity.ModelTypeImage2Text} {
			if info, err := resolver.ResolveInfo(ctx, modelType, ref); err == nil && info != nil {
				return info
			}
		}
		return nil
	}
	x, y := resolve(a), resolve(b)
	switch {
	case x == nil || y == nil:
		return false
	case x.ID != "" || y.ID != "":
		return x.ID == y.ID
	default:
		return x.Name == y.Name && x.ProviderName == y.ProviderName && x.InstanceName == y.InstanceName
	}
}

func (s *ChatSessionService) modelRefs() modelRefResolver {
	if s.modelFactory == nil {
		return NewModelFactory()
	}
	return s.modelFactory
}

// usesSavedModel reports whether modelRef names the dialog's own model. A dialog
// without a model uses the tenant default.
func usesSavedModel(ctx context.Context, resolver modelRefResolver, dialog *entity.Chat, modelRef string) bool {
	ctx = permission.WithTenantID(ctx, dialog.TenantID)
	saved := dialog.LLMID
	if saved == "" {
		ref, err := resolver.DefaultModelReference(ctx, entity.ModelTypeChat)
		if err != nil {
			return false
		}
		saved = ref
	}
	return sameChatModel(ctx, resolver, saved, modelRef)
}

// overrideDialogModel switches dialog to modelRef. The saved repetition penalty
// belongs to the saved model, so a different model does not receive it.
func overrideDialogModel(ctx context.Context, resolver modelRefResolver, dialog *entity.Chat, modelRef string) {
	if _, saved := dialog.LLMSetting["repetition_penalty"]; saved && !usesSavedModel(ctx, resolver, dialog, modelRef) {
		setting := maps.Clone(dialog.LLMSetting)
		delete(setting, "repetition_penalty")
		dialog.LLMSetting = setting
	}
	dialog.LLMID = modelRef
}

// overrideSetting returns the settings for a completion that selects modelRef:
// what the caller sent, plus the saved repetition penalty when the model is
// unchanged. genConfig is not modified because it identifies the request on a
// retry.
func overrideSetting(ctx context.Context, resolver modelRefResolver, dialog *entity.Chat, modelRef string, genConfig map[string]interface{}) map[string]interface{} {
	setting := maps.Clone(genConfig)
	saved, ok := dialog.LLMSetting["repetition_penalty"]
	if _, supplied := setting["repetition_penalty"]; ok && !supplied && usesSavedModel(ctx, resolver, dialog, modelRef) {
		setting["repetition_penalty"] = saved
	}
	return setting
}
