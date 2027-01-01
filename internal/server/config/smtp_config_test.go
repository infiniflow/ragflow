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
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestParseSMTPConfigSender(t *testing.T) {
	for _, tc := range []struct {
		name        string
		yaml        string
		wantName    string
		wantAddress string
	}{
		{
			name:     "no sender keeps the default name",
			yaml:     "smtp:\n  mail_server: smtp.example.com\n",
			wantName: "RAGFlow",
		},
		{
			name:        "mail_default_sender",
			yaml:        "smtp:\n  mail_default_sender:\n    - \"Example Team\"\n    - \"noreply@example.com\"\n",
			wantName:    "Example Team",
			wantAddress: "noreply@example.com",
		},
		{
			name:     "mail_default_sender without an address",
			yaml:     "smtp:\n  mail_default_sender:\n    - \"Example Team\"\n",
			wantName: "RAGFlow",
		},
		{
			name:        "mail_from_name and mail_from_address",
			yaml:        "smtp:\n  mail_from_name: Example Team\n  mail_from_address: noreply@example.com\n",
			wantName:    "Example Team",
			wantAddress: "noreply@example.com",
		},
		{
			name:        "mail_from_address wins over mail_default_sender",
			yaml:        "smtp:\n  mail_default_sender: [\"Example Team\", \"noreply@example.com\"]\n  mail_from_address: team@example.com\n",
			wantName:    "Example Team",
			wantAddress: "team@example.com",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := viper.New()
			v.SetConfigType("yaml")
			if err := v.ReadConfig(strings.NewReader(tc.yaml)); err != nil {
				t.Fatal(err)
			}
			var cfg Config
			if err := cfg.ParseSMTPConfig(v); err != nil {
				t.Fatal(err)
			}
			got := cfg.GetSMTPConfig()
			if got.MailFromName != tc.wantName || got.MailFromAddress != tc.wantAddress {
				t.Fatalf("sender = %q <%s>, want %q <%s>", got.MailFromName, got.MailFromAddress, tc.wantName, tc.wantAddress)
			}
		})
	}
}
