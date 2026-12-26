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

type RuAPIModel struct {
	*OpenAIAPICompatibleModel
}

func NewRuAPIModel(baseURL map[string]string, urlSuffix URLSuffix) *RuAPIModel {
	return &RuAPIModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *RuAPIModel) Name() string {
	return "ruapi"
}

func (m *RuAPIModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewRuAPIModel(baseURL, m.baseModel.URLSuffix)
}
