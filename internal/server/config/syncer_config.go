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
	"ragflow/internal/common"
	"strconv"
	"strings"

	"github.com/spf13/cast"
	"github.com/spf13/viper"
)

type SyncerConfig struct {
	Host               string `mapstructure:"host"`
	Port               int    `mapstructure:"port"`
	MaxConcurrentSyncs int    `mapstructure:"max_concurrent_syncs"`
}

func (c *Config) ParseSyncerConfig(v *viper.Viper) error {
	// Default Syncer config. The packaged desktop app runs without a
	// service_conf.yaml on some hosts, so the endpoint defaults must mirror
	// conf/service_conf.yaml instead of remaining 0 (which disables it).
	c.syncer.Host = "0.0.0.0"
	c.syncer.Port = 9384
	c.syncer.MaxConcurrentSyncs = 5

	if !v.IsSet("file_syncer") {
		return nil
	}
	sub := v.Sub("file_syncer")
	if sub == nil {
		return nil
	}

	if sub.IsSet("max_concurrent_syncs") {
		c.syncer.MaxConcurrentSyncs = sub.GetInt("max_concurrent_syncs")
	}

	if sub.IsSet("host") {
		c.syncer.Host = sub.GetString("host")
	}

	if sub.IsSet("port") {
		port, err := cast.ToIntE(sub.Get("port"))
		if err != nil {
			return fmt.Errorf("syncer.port: %w", err)
		}
		c.syncer.Port = port
	}

	return nil
}

func (c *Config) GetSyncerConfig() *SyncerConfig {
	return &c.syncer
}

func (c *Config) GetIngestorHost() (string, int, error) {
	host := c.syncer.Host
	port := c.syncer.Port
	if v := strings.TrimSpace(os.Getenv(common.EnvFileSyncerHost)); v != "" {
		host = v
	}
	if v := strings.TrimSpace(os.Getenv(common.EnvFileSyncerPort)); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return "", 0, fmt.Errorf("invalid syncer.port (%s) %q: %w",
				common.EnvFileSyncerPort, v, err)
		}
		port = n
	}
	if port != 0 && (port < MinPort || port > MaxPort) {
		return "", 0, fmt.Errorf("syncer.port %d out of range [0, %d] (0 disables the endpoint)",
			port, MaxPort)
	}

	if port == 0 {
		return "", 0, fmt.Errorf("syncer port is disabled (0)")
	}

	return host, port, nil
}
