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
	"fmt"
	"os"
	"strconv"
	"strings"

	"ragflow/internal/common"

	"github.com/spf13/cast"
	"github.com/spf13/viper"
)

type IngestLogConfig struct {
	Type       string `mapstructure:"type"`        // file, database; default "file"
	Format     string `mapstructure:"format"`      // json, text (reserved for future use); default "json"
	Path       string `mapstructure:"path"`        // per-binary file override; empty = use cmd/* hardcoded default
	MaxSize    int    `mapstructure:"max_size"`    // MB before rotation; default 1000
	MaxBackups int    `mapstructure:"max_backups"` // retained rotated files; default 20
	MaxAge     int    `mapstructure:"max_age"`     // days; default 60
}

type IngestorConfig struct {
	// ConcurrentWorkers bounds how many ingestion tasks the ingestor runs in
	// parallel — it is the NATS consumer worker count. Valid range [1, 256],
	// enforced at startup by the env/config resolver (GetIngestor*); a
	// value outside that range is a fatal startup error. Default 1.
	ConcurrentWorkers int `mapstructure:"concurrent_workers"`
	// ConcurrentWorkersSet is true when concurrent_workers was explicitly
	// present in the config file. It lets the server distinguish "unset" (fall
	// back to the default of 1) from an explicit value such as 0 or a negative
	// number, which is invalid for the worker count and must be rejected rather
	// than silently defaulted.
	ConcurrentWorkersSet bool

	// Host / Port configure the ingestor HTTP endpoint. Port 0 disables it.
	Host string `mapstructure:"host"`
	Port int    `mapstructure:"port"`

	// PageConcurrency bounds the total number of PDF pages parsed concurrently
	// across the whole process (it sizes the single shared page worker pool that
	// all ingestor workers submit to), not a per-document or per-worker limit.
	// Valid range [1, 16], enforced at startup by the env/config resolver; a
	// value outside that range is a fatal startup error. Default 2.
	PageConcurrency int `mapstructure:"page_concurrency"`
	// PageConcurrencySet is true when page_concurrency was explicitly present in
	// the config file, mirroring ConcurrentWorkersSet.
	PageConcurrencySet bool
	// CompilerPoolSize bounds the process-wide knowledge-compilation worker
	// pool that drives the cross-doc KNN / LLM-merge / write stages. 0/negative
	// falls back to runtime.NumCPU() (or KC_COMPILE_CONCURRENCY if set).
	CompilerPoolSize int `mapstructure:"compiler_pool_size"`
	// EnableVectorStaging keeps final embeddings out of the pipeline output
	// and loads them one index batch at a time. Default false.
	EnableVectorStaging bool `mapstructure:"enable_vector_staging"`
	// deepDocInferenceConcurrency bounds how many DeepDoc ONNX Runs this process
	// may have in flight at once (K). Each Run opens with
	// max(1, deepDocInferenceCPUCores / deepDocInferenceConcurrency) intra-op
	// threads (see internal/deepdoc/native/inference_config.go), so the total
	// cores inference may occupy is at most deepDocInferenceCPUCores. K must be a
	// positive integer and may not exceed the machine's CPU core count. Default
	// 1. Read from the file-only ingestor.inference_concurrency key; env/CLI
	// precedence is applied later by GetDeepDocInferenceConcurrency.
	deepDocInferenceConcurrency int
	// deepDocInferenceConcurrencySet is true when inference_concurrency was
	// explicitly present in the config file. It lets the server distinguish
	// "unset" (fall back to the default of 1) from an explicit value such as 0
	// (which is invalid for K and must be rejected).
	deepDocInferenceConcurrencySet bool
	// deepDocInferenceCPUCores is the CPU-core budget N for DeepDoc in-process
	// inference. A value of 0 means "use all available cores" (resolved to
	// runtime.NumCPU() at startup). The per-Run intra-op thread count is
	// max(1, N/K); N may not exceed the machine's CPU core count. Default 0,
	// which (when unset) is derived from K so each Run stays single-threaded by
	// default, preserving the prior single-core-per-run behaviour; an explicit
	// 0 opts into "all cores".
	deepDocInferenceCPUCores int
	// deepDocInferenceCPUCoresSet is true when inference_cpu_cores was present.
	deepDocInferenceCPUCoresSet bool

	logConfig IngestLogConfig
}

// Ingestor concurrency bounds, shared by the env/config resolver so the
// configured values can be validated against a single source of truth.
const (
	// MinIngestorWorkers / MaxIngestorWorkers are the inclusive bounds for
	// ingestor.concurrent_workers (the NATS consumer count K).
	MinIngestorWorkers = common.MinIngestorWorkers
	MaxIngestorWorkers = common.MaxIngestorWorkers
	// MinPageConcurrency / MaxPageConcurrency are the inclusive bounds for
	// ingestor.page_concurrency (process-wide page parallelism N).
	MinPageConcurrency = 1
	MaxPageConcurrency = 16
)

func (c *Config) ParseIngestorConfig(v *viper.Viper) error {
	// Default Ingestor config.
	c.ingestor.ConcurrentWorkers = 1
	c.ingestor.Host = "0.0.0.0"
	c.ingestor.Port = 9383
	c.ingestor.PageConcurrency = 2
	c.ingestor.CompilerPoolSize = 0
	c.ingestor.deepDocInferenceConcurrency = 1
	c.ingestor.deepDocInferenceConcurrencySet = false
	c.ingestor.deepDocInferenceCPUCores = 0
	c.ingestor.deepDocInferenceCPUCoresSet = false

	// Read the full key so AutomaticEnv also works without an ingestor section.
	staging, err := cast.ToStringE(v.Get("ingestor.enable_vector_staging"))
	staging = strings.ToLower(strings.TrimSpace(staging))
	if err != nil || (staging != "" && staging != "false" && staging != "true") {
		return fmt.Errorf("ingestor.enable_vector_staging must be true or false")
	}
	c.ingestor.EnableVectorStaging = staging == "true"

	if !v.IsSet("ingestor") {
		return nil
	}
	sub := v.Sub("ingestor")
	if sub == nil {
		return nil
	}

	if sub.IsSet("concurrent_workers") {
		c.ingestor.ConcurrentWorkers = sub.GetInt("concurrent_workers")
		c.ingestor.ConcurrentWorkersSet = true
	}
	if sub.IsSet("page_concurrency") {
		c.ingestor.PageConcurrency = sub.GetInt("page_concurrency")
		c.ingestor.PageConcurrencySet = true
	}
	if sub.IsSet("compiler_pool_size") {
		c.ingestor.CompilerPoolSize = sub.GetInt("compiler_pool_size")
	}
	if sub.IsSet("host") {
		c.ingestor.Host = sub.GetString("host")
	}
	if sub.IsSet("port") {
		port, err := cast.ToIntE(sub.Get("port"))
		if err != nil {
			return fmt.Errorf("ingestor.port: %w", err)
		}
		c.ingestor.Port = port
	}
	// Read the DeepDoc inference keys from FILE-ONLY data. sub inherits
	// AutomaticEnv (viper's Sub copies the parent's env settings), so a plain
	// sub.GetInt would also consult the auto-derived env vars
	// RAGFLOW_INGESTOR_INFERENCE_CONCURRENCY / RAGFLOW_INGESTOR_INFERENCE_CPU_CORES
	// and could override or (on a non-integer value) clobber the YAML setting.
	// Env precedence belongs exclusively to GetDeepDocInferenceConcurrency /
	// GetDeepDocInferenceCPUCores (os.Getenv), so the config tier must be
	// the raw file value. Repoint the env prefix at an impossible token to
	// deterministically disable AutomaticEnv for this read. A present-but
	// non-integer value is a hard error (cast.ToIntE) rather than a silent 0.
	sub.SetEnvPrefix("__DISABLED__")
	if sub.IsSet("inference_concurrency") {
		n, err := cast.ToIntE(sub.Get("inference_concurrency"))
		if err != nil {
			return fmt.Errorf("invalid ingestor.inference_concurrency: %w", err)
		}
		c.ingestor.deepDocInferenceConcurrency = n
		c.ingestor.deepDocInferenceConcurrencySet = true
	}
	if sub.IsSet("inference_cpu_cores") {
		n, err := cast.ToIntE(sub.Get("inference_cpu_cores"))
		if err != nil {
			return fmt.Errorf("invalid ingestor.inference_cpu_cores: %w", err)
		}
		c.ingestor.deepDocInferenceCPUCores = n
		c.ingestor.deepDocInferenceCPUCoresSet = true
	}

	if sub.IsSet("log") {
		err := c.ingestor.logConfig.ParseIngestLogConfig(sub.Sub("log"))
		if err != nil {
			return fmt.Errorf("invalid ingestor.log: %w", err)
		}
	}

	return nil
}

// GetDeepDocInferenceConcurrency resolves the effective DeepDoc inference
// concurrency K. Precedence (highest wins): CLI flag > environment variable
// RAGFLOW_DEEPDOC_INFERENCE_CONCURRENCY > ingestor.inference_concurrency
// (config file) > default (1). It returns the resolved value, whether it was
// explicitly set by any layer (config, env, or CLI) as opposed to the built-in
// default, and any error. An explicit value that is non-integer, non-positive,
// or otherwise invalid is reported as an error rather than silently ignored.
func (c *Config) GetDeepDocInferenceConcurrency(argValue *int) (int, bool, error) {
	val := c.ingestor.deepDocInferenceConcurrency
	explicit := c.ingestor.deepDocInferenceConcurrencySet
	if explicit && val <= 0 {
		return 0, false, fmt.Errorf("invalid ingestor.inference_concurrency %d: must be a positive integer", val)
	}
	if val <= 0 {
		val = 1
		explicit = false
	}
	if v := strings.TrimSpace(os.Getenv(common.EnvDeepDocInferenceConcurrency)); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return 0, false, fmt.Errorf("invalid %s %q: %w", common.EnvDeepDocInferenceConcurrency, v, err)
		}
		if n < 1 {
			return 0, false, fmt.Errorf("invalid %s %d: must be a positive integer", common.EnvDeepDocInferenceConcurrency, n)
		}
		val = n
		explicit = true
	}
	// The CLI parser rejects a non-positive --deepdoc-inference-concurrency up
	// front, so the parsed value is already positive; no extra >0 guard needed.
	if argValue != nil && *argValue > 0 {
		val = *argValue
		explicit = true
	}
	return val, explicit, nil
}

// GetDeepDocInferenceCPUCores resolves the requested CPU-core budget N for
// DeepDoc in-process inference. Precedence (highest wins): CLI flag > environment
// variable RAGFLOW_DEEPDOC_INFERENCE_CPU_CORES > ingestor.inference_cpu_cores
// (config file) > default (0, meaning "derive from K"). It returns the raw value
// (0 still means "all cores" when explicit), whether N was explicitly set by any
// layer, and any error. A non-integer or negative value is reported as an error;
// an explicit 0 is valid and means "use all available cores".
func (c *Config) GetDeepDocInferenceCPUCores(argValue *int) (int, bool, error) {
	val := c.ingestor.deepDocInferenceCPUCores
	explicit := c.ingestor.deepDocInferenceCPUCoresSet
	if explicit && val < 0 {
		return 0, false, fmt.Errorf("invalid ingestor.inference_cpu_cores %d: must be >= 0 (0 means all cores)", val)
	}
	if v := strings.TrimSpace(os.Getenv(common.EnvDeepDocInferenceCPUCores)); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return 0, false, fmt.Errorf("invalid %s %q: %w", common.EnvDeepDocInferenceCPUCores, v, err)
		}
		if n < 0 {
			return 0, false, fmt.Errorf("invalid %s %d: must be >= 0 (0 means all cores)", common.EnvDeepDocInferenceCPUCores, n)
		}
		val = n
		explicit = true
	}
	// The CLI parser accepts a non-negative --deepdoc-inference-cpu-cores (0 =
	// all cores), so the parsed value is already >= 0.
	if argValue != nil {
		val = *argValue
		explicit = true
	}
	return val, explicit, nil
}

// GetIngestorConcurrentWorkers applies the precedence
// environment variable > config file > default(1) and returns
// the resolved ingestor worker count (K), validating it against the
// inclusive range [MinIngestorWorkers, MaxIngestorWorkers]. An out-of-range
// or noninteger value at any layer is a fatal startup error. An explicitly
// configured zero or negative value is rejected (not silently defaulted):
// the config-layer presence is tracked by ConcurrentWorkersSet so an absent
// key falls back to the default while an explicit 0/-N fails fast.
func (c *Config) GetIngestorConcurrentWorkers() (int, error) {
	val := c.ingestor.ConcurrentWorkers
	set := c.ingestor.ConcurrentWorkersSet
	if v := strings.TrimSpace(os.Getenv(common.EnvIngestorConcurrentWorkers)); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return 0, fmt.Errorf("invalid %s %q: %w", common.EnvIngestorConcurrentWorkers, v, err)
		}
		val, set = n, true
	}
	if !set {
		val = MinIngestorWorkers
	}
	if val < MinIngestorWorkers || val > MaxIngestorWorkers {
		return 0, fmt.Errorf("ingestor concurrent_workers %d out of range [%d, %d]",
			val, MinIngestorWorkers, MaxIngestorWorkers)
	}
	return val, nil
}

// GetIngestorPageConcurrency applies the precedence
// environment variable > config file > default(2) and returns
// the resolved per-document page concurrency (N), validating it against
// the inclusive range [MinPageConcurrency, MaxPageConcurrency]. An
// out-of-range or noninteger value at any layer is a fatal startup error.
// As with GetIngestorConcurrentWorkers, an explicitly configured zero or
// negative page_concurrency is rejected rather than silently defaulted.
func (c *Config) GetIngestorPageConcurrency() (int, error) {
	val := c.ingestor.PageConcurrency
	set := c.ingestor.PageConcurrencySet
	if v := strings.TrimSpace(os.Getenv(common.EnvIngestorPageConcurrency)); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return 0, fmt.Errorf("invalid %s %q: %w", common.EnvIngestorPageConcurrency, v, err)
		}
		val, set = n, true
	}
	if !set {
		val = 2 // default page concurrency
	}
	if val < MinPageConcurrency || val > MaxPageConcurrency {
		return 0, fmt.Errorf("ingestor page_concurrency %d out of range [%d, %d]",
			val, MinPageConcurrency, MaxPageConcurrency)
	}
	return val, nil
}

func (c *Config) GetIngestorConfig() *IngestorConfig {
	return &c.ingestor
}

// GetIngestorTier resolves the ingestor tier (which lanes the ingestor consumes)
// with precedence CLI flag > environment variable RAGFLOW_INGESTOR_TIER >
// default (TierDefault). It validates the value through common.ParseIngestorTier,
// which is edition-specific: the community build accepts only the default (low)
// lane, while the enterprise build accepts its full high/medium/low set. An
// invalid value at any layer is a fatal startup error.
func (c *Config) GetIngestorTier(argValue *string) (common.Tier, error) {
	tier := common.TierDefault
	if v := strings.TrimSpace(os.Getenv(common.EnvIngestorTier)); v != "" {
		parsed, err := common.ParseIngestorTier(v)
		if err != nil {
			return "", err
		}
		tier = parsed
	}
	if argValue != nil {
		if v := strings.TrimSpace(*argValue); v != "" {
			parsed, err := common.ParseIngestorTier(v)
			if err != nil {
				return "", err
			}
			tier = parsed
		}
	}
	return tier, nil
}

func (c *Config) GetIngestLogConfig() *IngestLogConfig {
	return &c.ingestor.logConfig
}

func (c *Config) GetIngestorHostConfig() (string, int, error) {
	host := c.ingestor.Host
	port := c.ingestor.Port
	if v := strings.TrimSpace(os.Getenv(common.EnvIngestorHost)); v != "" {
		host = v
	}
	if v := strings.TrimSpace(os.Getenv(common.EnvIngestorPort)); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return "", 0, fmt.Errorf("invalid ingestor.port (%s) %q: %w",
				common.EnvIngestorPort, v, err)
		}
		port = n
	}
	if port != 0 && (port < MinPort || port > MaxPort) {
		return "", 0, fmt.Errorf("ingestor.port %d out of range [0, %d] (0 disables the endpoint)",
			port, MaxPort)
	}

	if port == 0 {
		return "", 0, fmt.Errorf("ingestor port is disabled (0)")
	}

	return host, port, nil
}
