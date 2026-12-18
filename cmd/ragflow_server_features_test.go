package main

import (
	"reflect"
	"testing"

	"ragflow/internal/common"
)

func TestValidateModeEnabled(t *testing.T) {
	if err := validateModeEnabled(common.ServerTypeFileSyncer, false, true); err == nil {
		t.Fatalf("expected error for syncer mode when data source sync is disabled")
	}
	if err := validateModeEnabled(common.ServerTypeFileSyncer, true, false); err != nil {
		t.Fatalf("unexpected error for syncer mode when enabled: %v", err)
	}
	if err := validateModeEnabled(common.ServerTypeChatter, true, false); err == nil {
		t.Fatalf("expected error for chatter mode when chat channels are disabled")
	}
	if err := validateModeEnabled(common.ServerTypeChatter, false, true); err != nil {
		t.Fatalf("unexpected error for chatter mode when enabled: %v", err)
	}
	if err := validateModeEnabled(common.ServerTypeAPI, false, false); err != nil {
		t.Fatalf("API mode should stay enabled when optional features are disabled: %v", err)
	}
}

func TestFilterStandaloneModes(t *testing.T) {
	allModes := []string{"admin", "api", "ingestor", "syncer", "chatter"}

	cases := []struct {
		name          string
		enableSyncer  bool
		enableChatter bool
		want          []string
	}{
		{
			name:          "both enabled",
			enableSyncer:  true,
			enableChatter: true,
			want:          []string{"admin", "api", "ingestor", "syncer", "chatter"},
		},
		{
			name:          "syncer disabled only",
			enableSyncer:  false,
			enableChatter: true,
			want:          []string{"admin", "api", "ingestor", "chatter"},
		},
		{
			name:          "chatter disabled only",
			enableSyncer:  true,
			enableChatter: false,
			want:          []string{"admin", "api", "ingestor", "syncer"},
		},
		{
			name:          "both disabled",
			enableSyncer:  false,
			enableChatter: false,
			want:          []string{"admin", "api", "ingestor"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := filterStandaloneModes(allModes, tc.enableSyncer, tc.enableChatter)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("filterStandaloneModes() = %v, want %v", got, tc.want)
			}
		})
	}
}
