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
	"strings"
	"testing"
)

// Every registered name is in lower case (CreateModelDriver looks names up that
// way) and creates a driver; other names get the dummy driver.
func TestCreateModelDriver(t *testing.T) {
	factory := NewModelFactory()
	for name := range modelDrivers {
		if name != strings.ToLower(name) {
			t.Errorf("provider %q is not registered in lower case", name)
		}
		driver, err := factory.CreateModelDriver(strings.ToUpper(name), nil, URLSuffix{})
		if err != nil || driver == nil {
			t.Errorf("%s: driver = %v, error = %v", name, driver, err)
		}
		if _, ok := driver.(*DummyModel); ok {
			t.Errorf("%s got the dummy driver", name)
		}
	}
	for name, want := range map[string]string{
		"Gemini":         "*models.GoogleModel",
		"Google Cloud":   "*models.VertexAIModel",
		"OvisOCR3":       "*models.pageOCRModel",
		"not-a-provider": "*models.DummyModel",
	} {
		driver, err := factory.CreateModelDriver(name, nil, URLSuffix{})
		if got := fmt.Sprintf("%T", driver); err != nil || got != want {
			t.Errorf("%s: driver = %s, error = %v, want %s", name, got, err, want)
		}
	}
}
