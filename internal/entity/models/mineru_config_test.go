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
	"testing"
)

func TestMinerUProviderConfigFromAPIKey(t *testing.T) {
	t.Run("plain bearer token", func(t *testing.T) {
		cfg := MinerUProviderConfigFromAPIKey("secret-token")
		if cfg.IsProviderJSON || cfg.AccessToken != "secret-token" {
			t.Fatalf("cfg = %#v, want plain token", cfg)
		}
	})

	t.Run("provider JSON without bearer", func(t *testing.T) {
		raw := `{"mineru_apiserver":"http://mineru:9987","mineru_backend":"vlm-http-client","mineru_server_url":"http://vllm:30000"}`
		cfg := MinerUProviderConfigFromAPIKey(raw)
		if !cfg.IsProviderJSON {
			t.Fatal("expected provider JSON")
		}
		if cfg.AccessToken != "" {
			t.Fatalf("AccessToken = %q, want empty", cfg.AccessToken)
		}
		if cfg.APIServer != "http://mineru:9987" || cfg.Backend != "vlm-http-client" || cfg.ServerURL != "http://vllm:30000" {
			t.Fatalf("cfg = %#v", cfg)
		}
	})

	t.Run("provider JSON with explicit token", func(t *testing.T) {
		raw := `{"mineru_apiserver":"http://mineru:9987","mineru_api_key":"bearer-secret"}`
		cfg := MinerUProviderConfigFromAPIKey(raw)
		if cfg.AccessToken != "bearer-secret" {
			t.Fatalf("AccessToken = %q", cfg.AccessToken)
		}
	})

	t.Run("provider JSON with UI mineru_api_token", func(t *testing.T) {
		raw := `{"mineru_apiserver":"https://mineru.net","mineru_api_token":"sk-ui-token","mineru_backend":"vlm-engine"}`
		cfg := MinerUProviderConfigFromAPIKey(raw)
		if !cfg.IsProviderJSON {
			t.Fatal("expected provider JSON")
		}
		if cfg.AccessToken != "sk-ui-token" {
			t.Fatalf("AccessToken = %q, want sk-ui-token", cfg.AccessToken)
		}
		if cfg.Backend != "vlm-engine" {
			t.Fatalf("Backend = %q", cfg.Backend)
		}
	})

	t.Run("mineru_api_token wins over mineru_api_key", func(t *testing.T) {
		raw := `{"mineru_api_token":"from-ui","mineru_api_key":"legacy"}`
		cfg := MinerUProviderConfigFromAPIKey(raw)
		if cfg.AccessToken != "from-ui" {
			t.Fatalf("AccessToken = %q, want from-ui", cfg.AccessToken)
		}
	})

	t.Run("access_token only JSON object", func(t *testing.T) {
		raw := `{"access_token":"secret"}`
		cfg := MinerUProviderConfigFromAPIKey(raw)
		if !cfg.IsProviderJSON {
			t.Fatal("expected provider JSON")
		}
		if cfg.AccessToken != "secret" {
			t.Fatalf("AccessToken = %q, want secret", cfg.AccessToken)
		}
	})

	t.Run("JSON object without token fields", func(t *testing.T) {
		raw := `{"other_field":"value"}`
		cfg := MinerUProviderConfigFromAPIKey(raw)
		if !cfg.IsProviderJSON {
			t.Fatal("expected provider JSON")
		}
		if cfg.AccessToken != "" {
			t.Fatalf("AccessToken = %q, want empty", cfg.AccessToken)
		}
	})
}

func TestResolveMinerUBackendAndServerURL(t *testing.T) {
	apiKey := `{"mineru_backend":"hybrid-http-client","mineru_server_url":"http://vllm:30000"}`
	if got := ResolveMinerUBackend("", apiKey); got != "hybrid-http-client" {
		t.Fatalf("backend = %q", got)
	}
	if got := ResolveMinerUServerURL("", apiKey); got != "http://vllm:30000" {
		t.Fatalf("server_url = %q", got)
	}
	if got := ResolveMinerUBackend("pipeline", apiKey); got != "pipeline" {
		t.Fatalf("setup should win, backend = %q", got)
	}
}

func TestMinerUTierFromBackend(t *testing.T) {
	cases := map[string]string{
		"pipeline":           "basic",
		"basic":              "basic",
		"vlm-engine":         "advanced",
		"vlm-http-client":    "advanced",
		"hybrid-engine":      "standard",
		"hybrid-http-client": "standard",
		"flash":              "flash",
		"standard":           "standard",
		"":                   "standard",
	}
	for in, want := range cases {
		if got := MinerUTierFromBackend(in); got != want {
			t.Errorf("MinerUTierFromBackend(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidateMinerUConfigAcceptsTiersOnV1(t *testing.T) {
	if err := ValidateMinerUConfigForAPI("standard", "", true); err != nil {
		t.Fatalf("V1 standard: %v", err)
	}
	if err := ValidateMinerUConfigForAPI("pipeline", "", true); err != nil {
		t.Fatalf("V1 pipeline: %v", err)
	}
	if err := ValidateMinerUConfigForAPI("flash", "", false); err == nil {
		t.Fatal("3.x flash tier should fail")
	}
	if err := ValidateMinerUConfig("vlm-http-client", ""); err == nil {
		t.Fatal("3.x vlm-http-client without server_url should fail")
	}
}

func TestResolveMinerUAPIServer(t *testing.T) {
	t.Setenv("MINERU_APISERVER", "http://env-mineru:8000")

	fromJSON := `{"mineru_apiserver":"http://json-mineru:8000"}`
	empty := ""
	jsonKey := fromJSON
	if got := ResolveMinerUAPIServer(&APIConfig{BaseURL: &empty, ApiKey: &jsonKey}); got != "http://json-mineru:8000" {
		t.Fatalf("api_key JSON = %q", got)
	}

	direct := "http://instance-mineru:8000"
	if got := ResolveMinerUAPIServer(&APIConfig{BaseURL: &direct, ApiKey: &jsonKey}); got != "http://instance-mineru:8000" {
		t.Fatalf("instance base_url should win, got %q", got)
	}

	if got := ResolveMinerUAPIServer(&APIConfig{BaseURL: &empty}); got != "http://env-mineru:8000" {
		t.Fatalf("env fallback = %q", got)
	}
}
