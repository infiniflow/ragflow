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

package server

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"ragflow/internal/common"
	"ragflow/internal/server/config"
	"strings"
	"time"

	"github.com/spf13/viper"
	"go.uber.org/zap"
)

// DefaultConnectTimeout default connection timeout for external services
const DefaultConnectTimeout = 5 * time.Second

var (
	globalConfig *config.Config
	globalViper  *viper.Viper
)

// Init initialize configuration
func Init(configPath string) error {

	v := viper.New()

	// Set configuration file path
	if configPath != "" {
		v.SetConfigFile(configPath)
	} else {
		// Try to load service_conf.yaml from conf directory first. The desktop
		// shell runs the sidecar with a data-dir cwd and points RAGFLOW_CONF_DIR
		// at the bundled conf directory (Resources/conf on macOS), so honour it
		// before the cwd-relative and system locations.
		v.SetConfigName("service_conf")
		v.SetConfigType("yaml")
		if confDir := strings.TrimSpace(os.Getenv(common.EnvRAGFlowConfDir)); confDir != "" {
			v.AddConfigPath(confDir)
			v.AddConfigPath(filepath.Join(confDir, "conf"))
		}
		v.AddConfigPath("./conf")
		v.AddConfigPath(".")
		v.AddConfigPath("/etc/ragflow/")
	}

	// Read environment variables
	v.SetEnvPrefix("RAGFLOW")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	// Read configuration file
	if err := v.ReadInConfig(); err != nil {
		var configFileNotFoundError viper.ConfigFileNotFoundError
		if !errors.As(err, &configFileNotFoundError) {
			return fmt.Errorf("read config file error: %w", err)
		}
		common.Info("Config file not found, using environment variables only")
	}

	// Save viper instance
	globalViper = v

	globalConfig = &config.Config{}
	globalConfig.ParseServerNames(v)
	err := globalConfig.ParseGeneralConfig(v)
	if err != nil {
		return fmt.Errorf("parse general config error: %w", err)
	}

	err = globalConfig.ParseDatabaseConfig(v)
	if err != nil {
		return fmt.Errorf("parse database config error: %w", err)
	}

	err = globalConfig.ParseDocEngineConfig(v)
	if err != nil {
		return fmt.Errorf("parse doc engine config error: %w", err)
	}

	err = globalConfig.ParseCacheEngineConfig(v)
	if err != nil {
		return fmt.Errorf("parse cache engine config error: %w", err)
	}

	err = globalConfig.ParseQueueEngineConfig(v)
	if err != nil {
		return fmt.Errorf("parse queue engine config error: %w", err)
	}

	err = globalConfig.ParseAnalyticEngineConfig(v)
	if err != nil {
		return fmt.Errorf("parse analytic engine config error: %w", err)
	}

	err = globalConfig.ParseOpenTelemetryConfig(v)
	if err != nil {
		return fmt.Errorf("parse open telemetry config error: %w", err)
	}

	err = globalConfig.ParseAdminConfig(v)
	if err != nil {
		return fmt.Errorf("parse admin config error: %w", err)
	}

	err = globalConfig.ParseAPIServerConfig(v)
	if err != nil {
		return fmt.Errorf("parse API server config error: %w", err)
	}

	err = globalConfig.ParseFeaturesConfig(v)
	if err != nil {
		return fmt.Errorf("parse features config error: %w", err)
	}

	err = globalConfig.ParseIngestorConfig(v)
	if err != nil {
		return fmt.Errorf("parse ingestor config error: %w", err)
	}

	err = globalConfig.ParseSyncerConfig(v)
	if err != nil {
		return fmt.Errorf("parse syncer config error: %w", err)
	}

	err = globalConfig.ParseDeepDocConfig(v)
	if err != nil {
		return fmt.Errorf("parse deepdoc config error: %w", err)
	}

	err = globalConfig.ParseLogConfig(v)
	if err != nil {
		return fmt.Errorf("parse log config error: %w", err)
	}

	err = globalConfig.ParseSMTPConfig(v)
	if err != nil {
		return fmt.Errorf("parse SMTP config error: %w", err)
	}

	err = globalConfig.GetEnvironments()
	if err != nil {
		return fmt.Errorf("get environments error: %w", err)
	}

	err = globalConfig.ParseStorageEngineConfig(v)
	if err != nil {
		return fmt.Errorf("parse storage engine config error: %w", err)
	}

	err = globalConfig.ParseBillingConfig(v)
	if err != nil {
		return fmt.Errorf("parse billing config error: %w", err)
	}

	err = globalConfig.ParseDefaultModelsConfig(v)
	if err != nil {
		return fmt.Errorf("parse default models config error: %w", err)
	}

	err = globalConfig.ParseOAuthConfig(v)
	if err != nil {
		return fmt.Errorf("parse OAuth config error: %w", err)
	}

	err = globalConfig.ParseAuditConfig(v)
	if err != nil {
		return fmt.Errorf("parse audit log config error: %w", err)
	}

	err = globalConfig.ParseIngestLogConfig(v)
	if err != nil {
		return fmt.Errorf("parse ingestion log config error: %w", err)
	}

	err = globalConfig.ParseMemoryConfig()
	if err != nil {
		return fmt.Errorf("parse memory config error: %w", err)
	}

	return nil
}

// GetConfig gets the global configuration
func GetConfig() *config.Config {
	return globalConfig
}

// MCPAllowPrivateHosts reports whether self-hosted MCP servers on private
// networks are permitted (ALLOW_ANY_HOST). It is nil-safe:
// an uninitialized global config yields false so callers fail closed instead
// of panicking on a nil *config.Config.
func MCPAllowPrivateHosts() bool {
	if globalConfig == nil {
		return false
	}
	return globalConfig.GetMCPAllowPrivateHosts()
}

// EnableChatChannels reports whether chat channels are enabled by deployment
// configuration. An uninitialized global config defaults to true.
func EnableChatChannels() bool {
	if globalConfig == nil {
		return true
	}
	return globalConfig.EnableChatChannels()
}

// EnableDataSourceSync reports whether data source sync is enabled by
// deployment configuration. An uninitialized global config defaults to true.
func EnableDataSourceSync() bool {
	if globalConfig == nil {
		return true
	}
	return globalConfig.EnableDataSourceSync()
}

// GetAllConfigs collects backend connection settings for administrator inspection.
// ExportConfigs intentionally retains plaintext credentials; the admin configuration
// endpoint restricts access to superusers, while PrintAll masks credentials in logs.
func GetAllConfigs() ([]map[string]interface{}, error) {
	var allConfigs []map[string]interface{}

	// Database
	databaseType := globalConfig.DatabaseType()
	switch databaseType {
	case "mysql", "oceanbase":
		mysqlConfig := globalConfig.GetMySQLConfig()
		exportedMySQLConfigs := mysqlConfig.ExportConfigs()
		allConfigs = append(allConfigs, exportedMySQLConfigs)
	case "vastbase":
		vastbaseConfig := globalConfig.GetVastbaseMetaConfig()
		allConfigs = append(allConfigs, vastbaseConfig.ExportConfigs())
	default:
		return nil, fmt.Errorf("not supported database: %s", databaseType)
	}

	// Doc engine
	docEngineType := globalConfig.DocEngineType()
	switch docEngineType {
	case "elasticsearch":
		elasticConfig := globalConfig.GetElasticsearchConfig()
		exportedESConfigs := elasticConfig.ExportConfigs()
		allConfigs = append(allConfigs, exportedESConfigs)
	case "infinity":
		infinityConfig := globalConfig.GetInfinityConfig()
		exportedInfinityConfigs := infinityConfig.ExportConfigs()
		allConfigs = append(allConfigs, exportedInfinityConfigs)
	case "opensearch":
		openSearchConfig := globalConfig.GetOpenSearchConfig()
		allConfigs = append(allConfigs, openSearchConfig.ExportConfigs())
	case "oceanbase":
		oceanBaseConfig := globalConfig.GetOceanBaseConfig()
		allConfigs = append(allConfigs, oceanBaseConfig.ExportConfigs())
	case "seekdb":
		seekDBConfig := globalConfig.GetSeekDBConfig()
		allConfigs = append(allConfigs, seekDBConfig.ExportConfigs())
	case "opengauss":
		cfg := globalConfig.GetOpenGaussConfig()
		allConfigs = append(allConfigs, cfg.ExportConfigs())
	case "vastbase":
		vastbaseConfig := globalConfig.GetVastbaseConfig()
		allConfigs = append(allConfigs, vastbaseConfig.ExportConfigs())
	default:
		return nil, fmt.Errorf("not supported doc engine: %s", docEngineType)
	}

	// storage engine
	storageType := globalConfig.StorageEngineType()
	switch storageType {
	case "minio":
		minioConfig := globalConfig.GetMinioConfig()
		exportedMinioConfigs := minioConfig.ExportConfigs()
		allConfigs = append(allConfigs, exportedMinioConfigs)
	case "s3":
		s3Config := globalConfig.GetS3Config()
		exportedS3Configs := s3Config.ExportConfigs()
		allConfigs = append(allConfigs, exportedS3Configs)
	case "oss":
		ossConfig := globalConfig.GetOSSConfig()
		exportedOSSConfigs := ossConfig.ExportConfigs()
		allConfigs = append(allConfigs, exportedOSSConfigs)
	case "gcs":
		gcsConfig := globalConfig.GetGCSConfig()
		exportedGCSConfigs := gcsConfig.ExportConfigs()
		allConfigs = append(allConfigs, exportedGCSConfigs)
	default:
		return nil, fmt.Errorf("not supported storage engine: %s", storageType)
	}

	// cache engine
	cacheType := globalConfig.CacheEngineType()
	switch cacheType {
	// The Go stack talks to Kvrocks. "redis" is accepted for backwards
	// compatibility with the shared service_conf.yaml.template; both map to
	// the same Kvrocks backend, so export the same connection settings.
	case "redis", "kvrocks":
		redisConfig := globalConfig.GetKvrocksConfig()
		exportedRedisConfigs := redisConfig.ExportConfigs()
		allConfigs = append(allConfigs, exportedRedisConfigs)
	default:
		return nil, fmt.Errorf("not supported cache engine: %s", cacheType)
	}

	// message queue
	messageQueueType := globalConfig.QueueEngineType()
	switch messageQueueType {
	case "nats":
		natsConfig := globalConfig.GetNATSConfig()
		exportedNatsConfigs := natsConfig.ExportConfigs()
		allConfigs = append(allConfigs, exportedNatsConfigs)
	default:
		return nil, fmt.Errorf("not supported message queue: %s", messageQueueType)
	}

	// analytical engine
	olapType := globalConfig.AnalyticEngineType()
	switch olapType {
	case "clickhouse":
		clickhouseConfig := globalConfig.GetClickhouseConfig()
		exportedClickhouseConfigs := clickhouseConfig.ExportConfigs()
		allConfigs = append(allConfigs, exportedClickhouseConfigs)
	default:
		return nil, fmt.Errorf("not supported analytical engine: %s", olapType)
	}

	// tracing engine
	oTelConfig := globalConfig.GetOpenTelemetryConfig()
	exportedOTELConfigs := oTelConfig.ExportConfigs()
	allConfigs = append(allConfigs, exportedOTELConfigs)

	return allConfigs, nil
}

var sensitiveConfigKeys = map[string]struct{}{
	"password":        {},
	"mail_password":   {},
	"secret":          {},
	"secret_key":      {},
	"client_secret":   {},
	"api_key":         {},
	"host_api_key":    {},
	"http_app_key":    {},
	"http_secret_key": {},
	"access_key":      {},
	"secret_id":       {},
	"session_token":   {},
	"sas_token":       {},

	"open_dataloader_api_key": {},
	"paddle_ocr_access_token": {},
	"somark_api_key":          {},
	"tcad_api_key":            {},
	"docling_api_key":         {},
	"mineru_api_key":          {},
	"tavily_api_key":          {},
	"querit_api_key":          {},
}

// PrintAll logs all configuration settings with credentials masked.
func PrintAll() {
	if globalViper == nil {
		common.Info("Configuration not initialized")
		return
	}

	allSettings := maskConfigCredentials(globalViper.AllSettings()).(map[string]any)
	common.Info("=== All Configurations ===")
	for key, value := range allSettings {
		common.Info("config", zap.String("key", key), zap.Any("value", value))
	}
	common.Info("=== End Configurations ===")
}

func maskConfigCredentials(value any) any {
	switch value := value.(type) {
	case map[string]any:
		settings := make(map[string]any, len(value))
		for key, child := range value {
			if _, sensitive := sensitiveConfigKeys[strings.ToLower(key)]; sensitive {
				settings[key] = "******"
				continue
			}
			settings[key] = maskConfigCredentials(child)
		}
		return settings
	case []any:
		settings := make([]any, len(value))
		for i, child := range value {
			settings[i] = maskConfigCredentials(child)
		}
		return settings
	default:
		return value
	}
}
