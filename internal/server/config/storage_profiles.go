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
	Engine           string `mapstructure:"engine"`
	Root             string `mapstructure:"root"`
	Host             string `mapstructure:"host"`
	User             string `mapstructure:"user"`
	Password         string `mapstructure:"password"`
	Bucket           string `mapstructure:"bucket"`
	PrefixPath       string `mapstructure:"prefix_path"`
	Secure           bool   `mapstructure:"secure"`
	Verify           bool   `mapstructure:"verify"`
	Region           string `mapstructure:"region"`
	AccessKey        string `mapstructure:"access_key"`
	SecretKey        string `mapstructure:"secret_key"`
	SessionToken     string `mapstructure:"session_token"`
	SignatureVersion string `mapstructure:"signature_version"`
	AddressingStyle  string `mapstructure:"addressing_style"`
	Endpoint         string `mapstructure:"endpoint_url"`
}

// ResourceGroupConfig is a named placement for a dataset: its own object store
// and, optionally, its own Elasticsearch cluster.
type ResourceGroupConfig struct {
	Storage       StorageProfileConfig
	Elasticsearch *ElasticsearchConfig
}

func (c *Config) parseStorageProfiles(v *viper.Viper) error {
	c.storageProfiles = map[string]StorageProfileConfig{}
	c.resourceGroups = map[string]ResourceGroupConfig{}

	if err := c.parseStorageProfileSection(v); err != nil {
		return err
	}
	return c.parseResourceGroupSection(v)
}

func (c *Config) parseStorageProfileSection(v *viper.Viper) error {
	if !v.IsSet("storage_profiles") {
		return nil
	}
	for name := range v.GetStringMap("storage_profiles") {
		key, err := normalizeGroupName("storage_profiles", name)
		if err != nil {
			return err
		}
		sub := v.Sub("storage_profiles." + name)
		if sub == nil {
			return fmt.Errorf("storage_profiles.%s: invalid profile", key)
		}
		profile, err := parseStorageProfile("storage_profiles."+key, sub)
		if err != nil {
			return err
		}
		c.resourceGroups[key] = ResourceGroupConfig{Storage: profile}
		c.storageProfiles[key] = profile
	}
	return nil
}

func (c *Config) parseResourceGroupSection(v *viper.Viper) error {
	if !v.IsSet("resource_groups") {
		return nil
	}
	for name := range v.GetStringMap("resource_groups") {
		key, err := normalizeGroupName("resource_groups", name)
		if err != nil {
			return err
		}
		if _, exists := c.resourceGroups[key]; exists {
			return fmt.Errorf("resource_groups.%s: name already used by storage_profiles", key)
		}
		group, err := parseResourceGroup(v, name, key)
		if err != nil {
			return err
		}
		c.resourceGroups[key] = group
		c.storageProfiles[key] = group.Storage
	}
	return nil
}

func normalizeGroupName(section, name string) (string, error) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		if section == "storage_profiles" {
			return "", fmt.Errorf("storage_profiles: empty profile name")
		}
		return "", fmt.Errorf("resource_groups: empty group name")
	}
	if len(key) > 64 {
		return "", fmt.Errorf("%s.%s: name exceeds 64 characters", section, key)
	}
	return key, nil
}

func parseResourceGroup(v *viper.Viper, name, key string) (ResourceGroupConfig, error) {
	sub := v.Sub("resource_groups." + name)
	if sub == nil {
		return ResourceGroupConfig{}, fmt.Errorf("resource_groups.%s: invalid group", key)
	}
	storageSub := sub.Sub("storage")
	if storageSub == nil {
		return ResourceGroupConfig{}, fmt.Errorf("resource_groups.%s: storage is required", key)
	}
	profile, err := parseStorageProfile("resource_groups."+key+".storage", storageSub)
	if err != nil {
		return ResourceGroupConfig{}, err
	}
	group := ResourceGroupConfig{Storage: profile}
	if !sub.IsSet("elasticsearch") {
		return group, nil
	}
	esSub := sub.Sub("elasticsearch")
	if esSub == nil {
		return ResourceGroupConfig{}, fmt.Errorf("resource_groups.%s.elasticsearch: invalid section", key)
	}
	hosts := strings.TrimSpace(esSub.GetString("hosts"))
	if hosts == "" {
		return ResourceGroupConfig{}, fmt.Errorf("resource_groups.%s.elasticsearch: hosts is required", key)
	}
	group.Elasticsearch = &ElasticsearchConfig{
		Hosts:    hosts,
		Username: esSub.GetString("username"),
		Password: esSub.GetString("password"),
	}
	return group, nil
}

func parseStorageProfile(path string, sub *viper.Viper) (StorageProfileConfig, error) {
	profile := StorageProfileConfig{
		Engine:           strings.ToLower(strings.TrimSpace(sub.GetString("engine"))),
		Root:             strings.TrimSpace(sub.GetString("root")),
		Host:             strings.TrimSpace(sub.GetString("host")),
		User:             sub.GetString("user"),
		Password:         sub.GetString("password"),
		Bucket:           sub.GetString("bucket"),
		PrefixPath:       sub.GetString("prefix_path"),
		Secure:           sub.GetBool("secure"),
		Verify:           sub.GetBool("verify"),
		Region:           sub.GetString("region"),
		AccessKey:        sub.GetString("access_key"),
		SecretKey:        sub.GetString("secret_key"),
		SessionToken:     sub.GetString("session_token"),
		SignatureVersion: sub.GetString("signature_version"),
		AddressingStyle:  sub.GetString("addressing_style"),
		Endpoint:         sub.GetString("endpoint_url"),
	}
	if profile.Engine == "aws_s3" {
		profile.Engine = "s3"
	}
	switch profile.Engine {
	case "fs":
		if profile.Root == "" {
			return profile, fmt.Errorf("%s: root is required for fs", path)
		}
	case "minio":
		if profile.Host == "" {
			return profile, fmt.Errorf("%s: host is required for minio", path)
		}
	case "s3":
	default:
		return profile, fmt.Errorf("%s: unsupported engine %q", path, profile.Engine)
	}
	return profile, nil
}

// GetStorageProfiles returns the object store of every named group.
func (c *Config) GetStorageProfiles() map[string]StorageProfileConfig {
	if c.storageProfiles == nil {
		return map[string]StorageProfileConfig{}
	}
	return c.storageProfiles
}

// GetResourceGroups returns the configured named resource groups.
func (c *Config) GetResourceGroups() map[string]ResourceGroupConfig {
	if c.resourceGroups == nil {
		return map[string]ResourceGroupConfig{}
	}
	return c.resourceGroups
}

// HasStorageProfile reports whether name is a configured group.
func (c *Config) HasStorageProfile(name string) bool {
	return c.HasResourceGroup(name)
}

// HasResourceGroup reports whether name is a configured resource group.
func (c *Config) HasResourceGroup(name string) bool {
	_, ok := c.resourceGroups[strings.ToLower(strings.TrimSpace(name))]
	return ok
}
