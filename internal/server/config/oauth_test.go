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
	"reflect"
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

func TestParseOAuthConfigProviderFields(t *testing.T) {
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(`oauth:
  minimal:
    client_id: id
    type:
  placeholder:
    display_name: unused
  full:
    type: oauth2
    display_name: Full
    icon: sso
    client_id: id
    client_secret: secret
    issuer: https://idp.example.com
    authorization_url: https://idp.example.com/authorize
    token_url: https://idp.example.com/token
    userinfo_url: https://idp.example.com/userinfo
    scope: email
    redirect_uri: https://ragflow.example.com/callback
    trust_email_verified: true
    username_claims: [uid]
    email_claims: [mail]
    nickname_claims: [cn]
    avatar_claims: [photo]
`)); err != nil {
		t.Fatal(err)
	}
	var c Config
	if err := c.ParseOAuthConfig(v); err != nil {
		t.Fatal(err)
	}
	providers := c.GetOAuthConfig().Providers
	if len(providers) != 2 {
		t.Fatalf("got %d providers, want 2", len(providers))
	}
	if p := providers["minimal"]; p.Type != "minimal" || p.DisplayName != "minimal" || p.Scope != "openid email profile" {
		t.Errorf("defaults not applied: %+v", p)
	}
	want := &OAuthProvider{
		Channel: "full", Type: "oauth2", DisplayName: "Full", Icon: "sso",
		ClientID: "id", ClientSecret: "secret", Issuer: "https://idp.example.com",
		AuthorizationURL: "https://idp.example.com/authorize",
		TokenURL:         "https://idp.example.com/token",
		UserinfoURL:      "https://idp.example.com/userinfo",
		Scope:            "email", RedirectURI: "https://ragflow.example.com/callback",
		TrustEmailVerified: true,
		UsernameClaims:     []string{"uid"}, EmailClaims: []string{"mail"},
		NicknameClaims: []string{"cn"}, AvatarClaims: []string{"photo"},
	}
	if got := providers["full"]; !reflect.DeepEqual(got, want) {
		t.Errorf("provider = %+v, want %+v", got, want)
	}
}
