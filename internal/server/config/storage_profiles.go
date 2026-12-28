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
	"strings"

	"github.com/spf13/viper"
)

// StorageProfileConfig is a named object store that a dataset can select.
type StorageProfileConfig struct {
	Engine     string `mapstructure:"engine"`
	Root       string `mapstructure:"root"`
	Host       string `mapstructure:"host"`
	User       string `mapstructure:"user"`
	Password   string `mapstructure:"password"`
	Bucket     string `mapstructure:"bucket"`
	PrefixPath string `mapstructure:"prefix_path"`
	Secure     bool   `mapstructure:"secure"`
	Verify     bool   `mapstructure:"verify"`
	Region     string `mapstructure:"region"`
	AccessKey  string `mapstructure:"access_key"`
	SecretKey  string `mapstructure:"secret_key"`
	Endpoint   string `mapstructure:"endpoint_url"`
}

func (c *Config) parseStorageProfiles(v *viper.Viper) error {
	c.storageProfiles = map[string]StorageProfileConfig{}
	if !v.IsSet("storage_profiles") {
		return nil
	}
	raw := v.GetStringMap("storage_profiles")
	for name := range raw {
		key := strings.TrimSpace(name)
		if key == "" {
			return fmt.Errorf("storage_profiles: empty profile name")
		}
		sub := v.Sub("storage_profiles." + name)
		if sub == nil {
			return fmt.Errorf("storage_profiles.%s: invalid profile", key)
		}
		profile := StorageProfileConfig{
			Engine:     strings.ToLower(strings.TrimSpace(sub.GetString("engine"))),
			Root:       strings.TrimSpace(sub.GetString("root")),
			Host:       strings.TrimSpace(sub.GetString("host")),
			User:       sub.GetString("user"),
			Password:   sub.GetString("password"),
			Bucket:     sub.GetString("bucket"),
			PrefixPath: sub.GetString("prefix_path"),
			Secure:     sub.GetBool("secure"),
			Verify:     sub.GetBool("verify"),
			Region:     sub.GetString("region"),
			AccessKey:  sub.GetString("access_key"),
			SecretKey:  sub.GetString("secret_key"),
			Endpoint:   sub.GetString("endpoint_url"),
		}
		if profile.Engine == "aws_s3" {
			profile.Engine = "s3"
		}
		switch profile.Engine {
		case "fs":
			if profile.Root == "" {
				return fmt.Errorf("storage_profiles.%s: root is required for fs", key)
			}
		case "minio":
			if profile.Host == "" {
				return fmt.Errorf("storage_profiles.%s: host is required for minio", key)
			}
		case "s3":
		default:
			return fmt.Errorf("storage_profiles.%s: unsupported engine %q", key, profile.Engine)
		}
		c.storageProfiles[key] = profile
	}
	return nil
}

// GetStorageProfiles returns the configured named storage profiles.
func (c *Config) GetStorageProfiles() map[string]StorageProfileConfig {
	if c.storageProfiles == nil {
		return map[string]StorageProfileConfig{}
	}
	return c.storageProfiles
}

// HasStorageProfile reports whether name is a configured profile.
func (c *Config) HasStorageProfile(name string) bool {
	_, ok := c.storageProfiles[strings.TrimSpace(name)]
	return ok
}
