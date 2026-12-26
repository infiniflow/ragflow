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

import "ragflow/internal/common"

type GMICloudModel struct {
	*OpenAIAPICompatibleModel
}

func NewGMICloudModel(baseURL map[string]string, urlSuffix URLSuffix) *GMICloudModel {
	compatible := NewOpenAIAPICompatibleModel(baseURL, urlSuffix)
	compatible.VllmModel.baseModel.httpClient = common.GetSSRFHTTPClient()
	return &GMICloudModel{OpenAIAPICompatibleModel: compatible}
}

func (m *GMICloudModel) Name() string {
	return "gmicloud"
}

func (m *GMICloudModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewGMICloudModel(baseURL, m.baseModel.URLSuffix)
}
