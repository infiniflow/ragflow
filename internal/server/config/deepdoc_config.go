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

package config

import (
	"strings"

	"github.com/spf13/viper"
)

type DeepDocConfig struct {
	Name string `mapstructure:"name"`
	Host string `mapstructure:"host"`
	Port int    `mapstructure:"port"`
	// DefaultInferenceURL is the startup-configured DeepDoc inference service
	// URL used when a parse request does not name a specific instance.
	DefaultInferenceURL string `mapstructure:"default_inference_url"`
	// ModelDir is the single source of truth for the deepdoc inference server's
	// weight directory. Read from deepdoc.model_dir (YAML) or, equivalently, the
	// RAGFLOW_DEEPDOC_MODEL_DIR env via viper's AutomaticEnv. Empty means the
	// server preflight must fail at startup.
	ModelDir string `mapstructure:"model_dir"`
}

func (c *Config) ParseDeepDocConfig(v *viper.Viper) error {
	c.deepdoc.Name = "deepdoc"
	c.deepdoc.Host = "localhost"
	c.deepdoc.Port = 9388

	if v.IsSet("deepdoc.name") {
		c.deepdoc.Name = v.GetString("deepdoc.name")
	}

	if v.IsSet("deepdoc.host") {
		c.deepdoc.Host = v.GetString("deepdoc.host")
	}

	if v.IsSet("deepdoc.port") {
		c.deepdoc.Port = v.GetInt("deepdoc.port")
	}

	// TrimSpace so a whitespace-only value is treated as unconfigured; the
	// instance resolver relies on this being authoritative.
	c.deepdoc.DefaultInferenceURL = strings.TrimSpace(v.GetString("deepdoc.default_inference_url"))

	// model_dir follows the repository-wide convention: viper's AutomaticEnv
	// maps the deepdoc.model_dir key to RAGFLOW_DEEPDOC_MODEL_DIR, so one read
	// honours both the config file and the env form. TrimSpace keeps a blank
	// value "unconfigured". This is the ONLY config source for the weight dir.
	c.deepdoc.ModelDir = strings.TrimSpace(v.GetString("deepdoc.model_dir"))

	return nil
}

func (c *Config) GetDeepDocServerConfig() DeepDocConfig {
	return c.deepdoc
}

func (c *Config) SetDeepDocServerPort(port int) {
	c.deepdoc.Port = port
}

// SetDeepDocModelDir overrides the resolved model directory. Used by embedded
// callers and tests that construct the server without a config file.
func (c *Config) SetDeepDocModelDir(dir string) {
	c.deepdoc.ModelDir = strings.TrimSpace(dir)
}

// GetDeepDocDefaultInferenceURL returns the startup-configured default
// inference URL (trimmed; empty means unconfigured).
func (c *Config) GetDeepDocDefaultInferenceURL() string {
	return c.deepdoc.DefaultInferenceURL
}
