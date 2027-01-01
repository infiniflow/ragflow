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

package sandbox

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"testing"
)

func TestCatalogOrderAndFreshSchemas(t *testing.T) {
	providers := ListProviders()
	if len(providers) != 10 {
		t.Fatalf("provider count = %d, want 10", len(providers))
	}
	for i, want := range []string{"self_managed", "ssh", "aliyun_codeinterpreter", "e2b", "tenki", "ucloud_agent_sandbox", "kosa8", "agent37", "boxd", "local"} {
		if got := providers[i]["id"]; got != want {
			t.Errorf("provider %d = %v, want %q", i, got, want)
		}
	}
	a, err := ConfigSchema("local")
	if err != nil {
		t.Fatal(err)
	}
	a["python_bin"] = nil
	b, err := ConfigSchema("local")
	if err != nil {
		t.Fatal(err)
	}
	if b["python_bin"] == nil {
		t.Fatal("ConfigSchema returned shared mutable state")
	}
}

func TestCatalogValidationBoundaries(t *testing.T) {
	baselines := map[string]map[string]any{
		"local":                  {},
		"self_managed":           {"endpoint": "http://localhost"},
		"ssh":                    {"host": "host", "username": "user", "port": 22, "password": "password", "timeout": 30, "max_output_bytes": 1024, "max_artifact_bytes": 1024},
		"aliyun_codeinterpreter": {"access_key_id": "LTAItest", "access_key_secret": "secret", "account_id": "account"},
		"e2b":                    {"api_key": "key"},
		"tenki":                  {"api_key": "key", "timeout": 30, "max_lifetime": 3600, "max_output_bytes": 1024, "max_artifact_bytes": 1024},
		"ucloud_agent_sandbox":   {"api_key": "key"},
		"kosa8":                  {"api_key": "key", "timeout": 30, "max_lifetime": 3600},
		"agent37":                {"api_key": "key", "timeout": 30, "instance_type": "vm"},
		"boxd":                   {"api_key": "key", "timeout": 30, "max_lifetime": 3600},
	}
	for provider, base := range baselines {
		t.Run(provider, func(t *testing.T) {
			if err := ValidateConfig(provider, base); err != nil {
				t.Fatalf("valid baseline rejected: %v", err)
			}
			if err := ValidateConfig(provider, nil); err == nil {
				t.Fatal("null object accepted")
			}
			schema, err := ConfigSchema(provider)
			if err != nil {
				t.Fatal(err)
			}
			for name, raw := range schema {
				field := raw.(map[string]any)
				if field["required"] == true {
					cfg := maps.Clone(base)
					delete(cfg, name)
					if err := ValidateConfig(provider, cfg); err == nil {
						t.Errorf("missing required field %s accepted", name)
					}
				}
				wrong := []any{nil, []any{}, map[string]any{}}
				switch field["type"] {
				case "string":
					wrong = append(wrong, 1, true)
				case "boolean":
					wrong = append(wrong, "false", 0)
				case "integer":
					wrong = append(wrong, true, "1", 1.5, math.Inf(1), math.NaN())
				}
				for _, value := range wrong {
					cfg := maps.Clone(base)
					cfg[name] = value
					if err := ValidateConfig(provider, cfg); err == nil {
						t.Errorf("%s accepted wrong type/value %T %v", name, value, value)
					}
				}
				if field["type"] == "integer" {
					lo, hi := integer(field["min"]), integer(field["max"])
					for _, value := range []int64{lo - 1, lo, hi, hi + 1} {
						cfg := maps.Clone(base)
						cfg[name] = float64(value)
						err := ValidateConfig(provider, cfg)
						if (err != nil) != (value < lo || value > hi) {
							t.Errorf("%s=%d error=%v", name, value, err)
						}
					}
				}
			}
			cfg := maps.Clone(base)
			cfg["unknown_setting"] = map[string]any{"nested": []any{1, "value"}}
			if err := ValidateConfig(provider, cfg); err != nil {
				t.Fatalf("unknown key rejected: %v", err)
			}
		})
	}
	if _, err := ConfigSchema("unknown"); err == nil {
		t.Fatal("unknown schema accepted")
	}
	if err := ValidateConfig("unknown", map[string]any{}); err == nil {
		t.Fatal("unknown provider accepted")
	}
}

func TestCatalogDynamicDeploymentDefaults(t *testing.T) {
	for env, field := range map[string]string{"SANDBOX_BASE_PYTHON_IMAGE": "base_python_image", "SANDBOX_BASE_NODEJS_IMAGE": "base_nodejs_image"} {
		t.Setenv(env, "custom")
		schema, err := ConfigSchema("self_managed")
		if err != nil {
			t.Fatal(err)
		}
		if schema[field].(map[string]any)["default"] != "custom" {
			t.Errorf("%s default not refreshed", field)
		}
		t.Setenv(env, "")
		schema, err = ConfigSchema("self_managed")
		if err != nil {
			t.Fatal(err)
		}
		if schema[field].(map[string]any)["default"] != "" {
			t.Errorf("%s empty env lost", field)
		}
	}
	schema, err := ConfigSchema("self_managed")
	if err != nil {
		t.Fatal(err)
	}
	providers := ListProviders()
	providers[0]["tags"].([]any)[0] = "changed"
	if fmt.Sprint(ListProviders()[0]["tags"]) == fmt.Sprint(providers[0]["tags"]) {
		t.Fatal("provider tags share mutable state")
	}
	schema["endpoint"].(map[string]any)["default"] = "changed"
	fresh, err := ConfigSchema("self_managed")
	if err != nil {
		t.Fatal(err)
	}
	if fresh["endpoint"].(map[string]any)["default"] == "changed" {
		t.Fatal("nested schema shares mutable state")
	}
}

func TestValidateConfigTypesRangesAndProviderRules(t *testing.T) {
	if err := ValidateConfig("local", map[string]any{"timeout": true}); err == nil {
		t.Fatal("boolean accepted as integer")
	} else {
		var validationErr *ValidationError
		if !errors.As(err, &validationErr) {
			t.Fatalf("error type = %T, want ValidationError", err)
		}
	}
	if err := ValidateConfig("local", map[string]any{"timeout": 1.5}); err == nil {
		t.Fatal("fractional integer accepted")
	}
	if err := ValidateConfig("ssh", map[string]any{"host": "h", "username": "u"}); err == nil {
		t.Fatal("SSH without authentication accepted")
	}
	if err := ValidateConfig("aliyun_codeinterpreter", map[string]any{
		"access_key_id": "bad", "access_key_secret": "secret", "account_id": "account",
	}); err == nil {
		t.Fatal("invalid Aliyun access key accepted")
	}
	if err := ValidateConfig("tenki", map[string]any{"api_key": "key", "timeout": 0}); err == nil {
		t.Fatal("invalid Tenki timeout accepted")
	}
	if err := ValidateConfig("ucloud_agent_sandbox", map[string]any{"api_key": "key", "template": ""}); err == nil {
		t.Fatal("empty UCloud template accepted")
	}
	if err := ValidateConfig("kosa8", map[string]any{"api_key": "key", "base_url": "http://kosa8.example.com"}); err == nil {
		t.Fatal("plain-HTTP kosa8 endpoint accepted")
	}
	if err := ValidateConfig("kosa8", map[string]any{"api_key": "key", "timeout": 601}); err == nil {
		t.Fatal("kosa8 timeout above 600 accepted")
	}
	if err := ValidateConfig("kosa8", map[string]any{"api_key": "key", "python_template": " "}); err == nil {
		t.Fatal("empty kosa8 template accepted")
	}
	if err := ValidateConfig("agent37", map[string]any{"api_key": " "}); err == nil {
		t.Fatal("blank Agent37 API key accepted")
	}
	if err := ValidateConfig("agent37", map[string]any{"api_key": "key", "instance_type": "large"}); err == nil {
		t.Fatal("unknown Agent37 instance type accepted")
	}
	if err := ValidateConfig("agent37", map[string]any{"api_key": "key", "timeout": 601}); err == nil {
		t.Fatal("Agent37 timeout above 600 accepted")
	}
	if err := ValidateConfig("boxd", map[string]any{"api_key": "key", "base_url": "http://boxd.example.com:9443"}); err == nil {
		t.Fatal("plain-HTTP boxd endpoint accepted")
	}
	if err := ValidateConfig("boxd", map[string]any{"api_key": "key", "vcpu": 3}); err == nil {
		t.Fatal("boxd vcpu 3 accepted")
	}
	if err := ValidateConfig("boxd", map[string]any{"api_key": "key", "region": "New York"}); err == nil {
		t.Fatal("invalid boxd region accepted")
	}
	if err := ValidateConfig("boxd", map[string]any{"api_key": "key", "name_prefix": "Bad_Prefix"}); err == nil {
		t.Fatal("invalid boxd name prefix accepted")
	}
	if err := ValidateConfig("boxd", map[string]any{"api_key": "key", "labels": "boxd/owner=me"}); err == nil {
		t.Fatal("reserved boxd label accepted")
	}
	if err := ValidateConfig("boxd", map[string]any{"api_key": "key", "base_url": "https://boxd.example.com/api"}); err == nil {
		t.Fatal("boxd endpoint with a path accepted")
	}
	if err := ValidateConfig("boxd", map[string]any{"api_key": "key", "region": "nyc", "base_url": "https://127.0.0.1:9443"}); err == nil {
		t.Fatal("boxd region with an IP endpoint accepted")
	}
	if err := ValidateConfig("boxd", map[string]any{"api_key": "key", "base_url": "https://127.0.0.1:9443"}); err != nil {
		t.Fatalf("boxd IP endpoint without a region rejected: %v", err)
	}
	if err := ValidateConfig("boxd", map[string]any{"api_key": "key", "timeout": 600, "max_lifetime": 600}); err == nil {
		t.Fatal("boxd max_lifetime shorter than the timeout plus start accepted")
	}
	if err := ValidateConfig("boxd", map[string]any{"api_key": "key", "timeout": 600}); err != nil {
		t.Fatalf("boxd timeout 600 with the default lifetime rejected: %v", err)
	}
	if err := ValidateConfig("boxd", map[string]any{"api_key": "key", "region": "NYC", "vcpu": 4, "labels": "team=data", "name_prefix": "rag-"}); err != nil {
		t.Fatalf("valid boxd config rejected: %v", err)
	}
}

func TestSelfManagedRetiredSettingsAreTolerated(t *testing.T) {
	schema, err := ConfigSchema("self_managed")
	if err != nil {
		t.Fatal(err)
	}
	cfg := map[string]any{"endpoint": "http://localhost", "timeout": 30, "api_token": "secret"}
	for _, key := range []string{"executor_manager_image", "executor_manager_pool_size", "executor_manager_port", "enable_seccomp", "max_memory", "container_network", "sandbox_timeout", "pool_size", "max_retries"} {
		if _, exists := schema[key]; exists {
			t.Errorf("retired field %q remains exposed", key)
		}
		cfg[key] = "retired value"
	}
	if err := ValidateConfig("self_managed", cfg); err != nil {
		t.Fatal(err)
	}
}
