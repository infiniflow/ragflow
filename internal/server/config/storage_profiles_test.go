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
