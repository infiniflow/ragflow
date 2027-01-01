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
	"slices"
	"testing"

	"ragflow/internal/common"
)

var scrokroadSpec = compatibleProviderSpec{
	name: "scrokroad", configFile: "scrokroad.json", chatModel: "glm-5.4-uncensored",
	construct: registerDriver(NewScrokroadModel),
}

func TestScrokroadProvider(t *testing.T) {
	testCompatibleProvider(t, scrokroadSpec)
}

// Every shipped model is listed with the tool feature the model settings page
// reads.
func TestScrokroadCatalogueListsToolFeature(t *testing.T) {
	dir, restore := setupProviderTestDir(t, scrokroadSpec.configFile)
	t.Cleanup(restore)
	if err := InitProviderManager(dir); err != nil {
		t.Fatal(err)
	}
	list, err := GetProviderManager().ListModels("Scrokroad")
	if err != nil || len(list) == 0 {
		t.Fatalf("models=%v err=%v", list, err)
	}
	for _, m := range list {
		if features, _ := m["features"].([]string); !slices.Contains(features, FeatureTools) {
			t.Errorf("%v features=%v, want %s", m["name"], m["features"], FeatureTools)
		}
	}
}

func TestScrokroadRefusesEmptyKey(t *testing.T) {
	key := ""
	gateway := newCompatibleGateway(t, scrokroadSpec)
	if err := gateway.driver.CheckConnection(t.Context(), &APIConfig{ApiKey: &key}); err == nil {
		t.Error("CheckConnection accepted an empty key")
	}
}

func TestScrokroadRefusesPrivateHosts(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "")
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer srv.Close()

	if _, err := scrokroadSpec.driver(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil || called {
		t.Fatalf("private host was reached: called=%v err=%v", called, err)
	}
}
