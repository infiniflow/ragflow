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
	"fmt"
	"testing"
)

func TestModelFactoryDispatch(t *testing.T) {
	for _, tc := range []struct{ provider, driver string }{
		{"PrOtOfAcE", "*models.ProtofaceModel"},
		{"DeepDoc", "*models.DeepDocModel"},
		{"OpenAI-API-Compatible", "*models.OpenAIAPICompatibleModel"},
		{"unlimited_ocr", "*models.UnlimitedOCRModel"},
		{"unlimited-ocr-2", "*models.UnlimitedOCRModel"},
		{"xiaomiocr", "*models.xiaomiOCRModel"},
		{"unknown", "*models.DummyModel"},
		{"", "*models.DummyModel"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			driver, err := NewModelFactory().CreateModelDriver(tc.provider,
				map[string]string{"default": "https://example.invalid/v1"}, URLSuffix{Chat: "chat/completions"})
			if err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprintf("%T", driver); got != tc.driver {
				t.Errorf("driver=%s, want %s", got, tc.driver)
			}
		})
	}
}
