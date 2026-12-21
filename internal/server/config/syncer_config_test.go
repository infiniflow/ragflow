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

//  Unless required by applicable law or agreed to in writing,

package config

import (
	"testing"

	"github.com/spf13/viper"
)

func TestParseSyncerConfigDefaultsEndpoint(t *testing.T) {
	t.Setenv("RAGFLOW_SYNCER_HOST", "")
	t.Setenv("RAGFLOW_SYNCER_PORT", "")

	c := &Config{}
	if err := c.ParseSyncerConfig(viper.New()); err != nil {
		t.Fatalf("ParseSyncerConfig: %v", err)
	}
	host, port, err := c.GetIngestorHost()
	if err != nil {
		t.Fatalf("GetIngestorHost: %v", err)
	}
	if host != "0.0.0.0" || port != 9384 {
		t.Fatalf("default endpoint = %s:%d, want 0.0.0.0:9384", host, port)
	}
}
