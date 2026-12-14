package main

import "testing"

func TestPublishedMigrationFiles(t *testing.T) {
	for name, want := range map[string]bool{
		"v000008_normalize_xiaomiocr_parser_config.go":      true,
		"v000008_normalize_xiaomiocr_parser_config_test.go": false,
		"v000009_feature_ee.go":                             true,
		"v000009_feature_ee_stub.go":                        true,
		"v000009_feature_ee_test.go":                        false,
	} {
		if got := isVersionFile(migrationDir + name); got != want {
			t.Errorf("isVersionFile(%q) = %t, want %t", name, got, want)
		}
	}
}
