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

//go:build !ee

package config

import (
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestParseOAuthConfigRejectsReservedChannel(t *testing.T) {
	for channel, wantErr := range map[string]bool{"channels": true, "oidc": false} {
		v := viper.New()
		v.SetConfigType("yaml")
		if err := v.ReadConfig(strings.NewReader("oauth:\n  " + channel + ":\n    client_id: id\n")); err != nil {
			t.Fatal(err)
		}
		var c Config
		if err := c.ParseOAuthConfig(v); (err != nil) != wantErr {
			t.Errorf("channel %q: err = %v, want error %v", channel, err, wantErr)
		}
	}
}
