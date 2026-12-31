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
	"testing"

	"github.com/spf13/viper"
)

func TestParseStorageProfilesFS(t *testing.T) {
	v := viper.New()
	v.Set("general.storage_engine", "minio")
	v.Set("minio.host", "localhost:9000")
	v.Set("storage_profiles.local.engine", "fs")
	v.Set("storage_profiles.local.root", t.TempDir())

	cfg := &Config{}
	cfg.general.StorageEngine = "minio"
	if err := cfg.ParseStorageEngineConfig(v); err != nil {
		t.Fatal(err)
	}
	if !cfg.HasStorageProfile("local") {
		t.Fatal("expected local profile")
	}
	if cfg.GetStorageProfiles()["local"].Engine != "fs" {
		t.Fatalf("engine = %q", cfg.GetStorageProfiles()["local"].Engine)
	}
}

func TestParseResourceGroupMinioAndElasticsearch(t *testing.T) {
	v := viper.New()
	v.Set("general.storage_engine", "minio")
	v.Set("minio.host", "localhost:9000")
	v.Set("resource_groups.ictihat.storage.engine", "minio")
	v.Set("resource_groups.ictihat.storage.host", "minio-ictihat:9000")
	v.Set("resource_groups.ictihat.storage.bucket", "ictihat")
	v.Set("resource_groups.ictihat.elasticsearch.hosts", "http://es-ictihat:9200")
	v.Set("resource_groups.ictihat.elasticsearch.username", "elastic")

	cfg := &Config{}
	cfg.general.StorageEngine = "minio"
	if err := cfg.ParseStorageEngineConfig(v); err != nil {
		t.Fatal(err)
	}
	group, ok := cfg.GetResourceGroups()["ictihat"]
	if !ok {
		t.Fatal("expected ictihat group")
	}
	if group.Storage.Engine != "minio" || group.Storage.Host != "minio-ictihat:9000" || group.Storage.Bucket != "ictihat" {
		t.Fatalf("storage = %+v", group.Storage)
	}
	if group.Elasticsearch == nil || group.Elasticsearch.Hosts != "http://es-ictihat:9200" {
		t.Fatalf("elasticsearch = %+v", group.Elasticsearch)
	}
}
