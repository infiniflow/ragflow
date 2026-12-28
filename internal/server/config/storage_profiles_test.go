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
