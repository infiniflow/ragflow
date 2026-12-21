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

package models

import (
	"context"
)

// OXRModel drives OXR-1.0 (Optical Everything Recognition), SoMark's
// open-source document parsing model. OXR implements the SoMark-compatible
// /parse/async and /parse/async_check endpoints, so this driver shares the
// SoMark request and polling mechanics while sending only the subset of
// options OXR supports (output_formats=json and feature_config.keep_header_footer).
type OXRModel struct {
	*SoMarkModel
}

func NewOXRModel(baseURL map[string]string, urlSuffix URLSuffix) *OXRModel {
	return &OXRModel{SoMarkModel: newSoMarkModel("oxr", baseURL, urlSuffix)}
}

func (m *OXRModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewOXRModel(baseURL, m.baseModel.URLSuffix)
}

func (m *OXRModel) Name() string {
	return "oxr"
}

func (m *OXRModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	return []ListModelResponse{{
		Name:       "OXR-1.0",
		ModelTypes: []string{"ocr"},
	}}, nil
}
