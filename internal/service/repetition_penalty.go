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
	"maps"

	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
)

type modelRefResolver interface {
	ResolveInfo(ctx context.Context, modelType entity.ModelType, modelRef string) (*modelModule.ModelInfo, error)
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

// overrideDialogModel switches dialog to modelRef. The saved repetition penalty
// belongs to the saved model, so a different model does not receive it.
func overrideDialogModel(ctx context.Context, resolver modelRefResolver, dialog *entity.Chat, modelRef string) {
	if !sameChatModel(ctx, resolver, dialog.LLMID, modelRef) {
		setting := maps.Clone(dialog.LLMSetting)
		delete(setting, "repetition_penalty")
		dialog.LLMSetting = setting
	}
	dialog.LLMID = modelRef
}
