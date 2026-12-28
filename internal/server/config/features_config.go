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

import "github.com/spf13/viper"

// FeaturesConfig holds deployment-time capability toggles.
// Nil pointer fields default to true so omitted settings preserve default behavior.
type FeaturesConfig struct {
	ChatChannels   *bool `mapstructure:"chat_channels"`
	DataSourceSync *bool `mapstructure:"data_source_sync"`
}

func (c *Config) ParseFeaturesConfig(v *viper.Viper) error {
	c.features = FeaturesConfig{}

	if v.IsSet("features.chat_channels") {
		val := v.GetBool("features.chat_channels")
		c.features.ChatChannels = &val
	}
	if v.IsSet("features.data_source_sync") {
		val := v.GetBool("features.data_source_sync")
		c.features.DataSourceSync = &val
	}
	return nil
}

// EnableChatChannels reports whether chat channels are enabled by deployment configuration.
func (c *Config) EnableChatChannels() bool {
	if c == nil {
		return true
	}
	if c.environments.EnableChatChannels != nil {
		return *c.environments.EnableChatChannels
	}
	if c.features.ChatChannels != nil {
		return *c.features.ChatChannels
	}
	return true
}

// EnableDataSourceSync reports whether data source sync (connectors) is enabled by deployment configuration.
func (c *Config) EnableDataSourceSync() bool {
	if c == nil {
		return true
	}
	if c.environments.EnableDataSourceSync != nil {
		return *c.environments.EnableDataSourceSync
	}
	if c.features.DataSourceSync != nil {
		return *c.features.DataSourceSync
	}
	return true
}
