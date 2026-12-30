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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var anubisRouterSpec = compatibleProviderSpec{
	name:        "anubisrouter",
	catalogName: "Anubis Router",
	configFile:  "anubisrouter.json",
	chatModel:   "deepseek/deepseek-v4.1-flash",
	construct: func(baseURL map[string]string, urlSuffix URLSuffix) ModelDriver {
		return NewAnubisRouterModel(baseURL, urlSuffix)
	},
}

func TestAnubisRouterProvider(t *testing.T) {
	testCompatibleProvider(t, anubisRouterSpec)
}

// GET /models needs a key too, so a call without one stops in the driver.
func TestAnubisRouterRequiresAPIKey(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("%s %s was sent without an API key", r.Method, r.URL.Path)
	}))
	defer srv.Close()

	driver, empty := anubisRouterSpec.driver(srv.URL), ""
	noKey := &APIConfig{ApiKey: &empty}
	_, listErr := driver.ListModels(t.Context(), noKey)
	_, chatErr := driver.ChatWithMessages(t.Context(), anubisRouterSpec.chatModel,
		[]Message{{Role: "user", Content: "ping"}}, noKey, nil, nil)
	for call, err := range map[string]error{
		"ListModels":       listErr,
		"CheckConnection":  driver.CheckConnection(t.Context(), noKey),
		"ChatWithMessages": chatErr,
	} {
		if err == nil || !strings.Contains(err.Error(), "api key is required") {
			t.Errorf("%s: err=%v, want \"api key is required\"", call, err)
		}
	}
}
