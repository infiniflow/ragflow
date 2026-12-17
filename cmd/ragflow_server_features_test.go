package main

import (
	"reflect"
	"testing"
)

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
