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

type LunomiModel struct {
	*OpenAIAPICompatibleModel
}

func NewLunomiModel(baseURL map[string]string, urlSuffix URLSuffix) *LunomiModel {
	return &LunomiModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *LunomiModel) Name() string {
	return "lunomi"
}

func (m *LunomiModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewLunomiModel(baseURL, m.baseModel.URLSuffix)
}
