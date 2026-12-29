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

// The factory lower-cases a provider name before it looks the driver up, so a
// constructor registered under a name with an upper-case letter could never be
// reached.
func TestModelDriverConstructorsAreKeyedInLowerCase(t *testing.T) {
	if len(modelDriverConstructors) == 0 {
		t.Fatal("no model driver is registered")
	}
	for name := range modelDriverConstructors {
		if name != strings.ToLower(name) {
			t.Errorf("driver %q is registered under a name the factory never looks up", name)
		}
	}
}

// A provider is found whatever the case of its name, and a name no driver is
// registered under gets the dummy driver.
func TestCreateModelDriverLooksTheProviderUpIgnoringCase(t *testing.T) {
	want := map[string]string{
		"openai":           "*models.OpenAIModel",
		"OpenAI":           "*models.OpenAIModel",
		"AMD Token Lab":    "*models.AMDTokenLabModel",
		"DeepDoc":          "*models.DeepDocModel",
		"no-such-provider": "*models.DummyModel",
		"":                 "*models.DummyModel",
	}
	for name, driverType := range want {
		driver, err := NewModelFactory().CreateModelDriver(name, map[string]string{"default": "http://unused"}, URLSuffix{})
		if err != nil {
			t.Errorf("CreateModelDriver(%q): %v", name, err)
			continue
		}
		if got := fmt.Sprintf("%T", driver); got != driverType {
			t.Errorf("CreateModelDriver(%q) type=%s, want %s", name, got, driverType)
		}
	}
}
