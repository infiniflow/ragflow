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

package service

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	jwt "github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/server"
)

// setupOIDCServerConfig renders the deployment config template to concrete
// values (the ${VAR:-default} placeholders viper does not expand) and appends a
// single OIDC channel, then loads it into the process-global server config via
// server.Init. The provider's discovery endpoints are overridden at runtime by
// the caller to point at the mock IdP.
func setupOIDCServerConfig(t *testing.T) {
	t.Helper()
	_, thisFile, _, _ := runtime.Caller(0)
	tmplPath := filepath.Join(filepath.Dir(thisFile), "..", "..", "docker", "service_conf.yaml.template")
	raw, err := os.ReadFile(tmplPath)
	if err != nil {
		t.Fatalf("read config template: %v", err)
	}
	reDef := regexp.MustCompile(`\$\{[A-Za-z0-9_]+:-([^}]*)\}`)
	reBare := regexp.MustCompile(`\$\{[A-Za-z0-9_]+\}`)
	rendered := reBare.ReplaceAllString(reDef.ReplaceAllString(string(raw), "$1"), "")
	rendered += `
authentication:
  enable_register: false
oauth:
  oidc:
    type: "oidc"
    display_name: "Example SSO"
    icon: "oidc"
    client_id: "placeholder-overridden-at-runtime"
    client_secret: "x"
    issuer: "https://placeholder.example"
    scope: "openid email profile"
    redirect_uri: "https://placeholder.example/api/v1/auth/oauth/oidc/callback"
`
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "service_conf.yaml")
	if err := os.WriteFile(cfgPath, []byte(rendered), 0o644); err != nil {
		t.Fatalf("write rendered config: %v", err)
	}
	if err := server.Init(cfgPath); err != nil {
		t.Fatalf("server.Init: %v", err)
	}
}

// TestOIDCFullLoopWithConfig exercises the complete service-layer login loop
// against a mock IdP and an in-memory DB, with redis=nil (the consume-once
// replay layer is defense-in-depth over the double-submit state cookie, which
// IS exercised here). It is the offline analogue of the production flow; the
// subtests run in order and share one account.
func TestOIDCFullLoopWithConfig(t *testing.T) {
	svc, m := newOIDCLoopFixture(t)
	ctx := context.Background()

	// OIDC provisioning is not gated by EnableRegister, which governs password
	// self-signup only. The rendered config disables registration, yet a
	// first-time SSO login below must still provision.
	if server.GetConfig().EnableRegister() {
		t.Fatal("test precondition: expected EnableRegister=false")
	}
	m.idTokClaim = jwt.MapClaims{
		"sub":                "user-0001",
		"preferred_username": "jd456",
		"name":               "Jane Doe",
		"email":              "jd456@example.com",
		"email_verified":     true,
	}
	m.userinfo = map[string]any{
		"sub":            "user-0001",
		"email":          "jd456@example.com",
		"email_verified": true,
		"picture":        "https://idp.example.com/avatars/jd456.png",
	}

	t.Run("login page lists the channel", func(t *testing.T) {
		assertOnlyOIDCChannel(t, svc)
	})

	t.Run("initiate redirects to the IdP", func(t *testing.T) {
		assertLoginInitiation(t, svc, m)
	})

	var firstToken string
	t.Run("first login provisions the account", func(t *testing.T) {
		res, _, err := svc.OAuthCallback(ctx, "oidc", "code-1", "state-A", "state-A", nil)
		if err != nil {
			t.Fatalf("OAuthCallback (new user): %v", err)
		}
		if !res.IsNewUser {
			t.Error("expected IsNewUser=true on first login")
		}
		if res.User.AccessToken == nil || *res.User.AccessToken == "" {
			t.Fatal("expected an access token to be minted")
		}
		firstToken = *res.User.AccessToken
		assertProvisionedSSOAccount(t, "jd456@example.com", "Jane Doe")
	})

	t.Run("returning login rotates the token", func(t *testing.T) {
		res, _, err := svc.OAuthCallback(ctx, "oidc", "code-2", "state-B", "state-B", nil)
		if err != nil {
			t.Fatalf("OAuthCallback (returning user): %v", err)
		}
		var userCount int64
		dao.DB.Model(&entity.User{}).Where("email = ?", "jd456@example.com").Count(&userCount)
		if rotated := *res.User.AccessToken != firstToken; res.IsNewUser || !rotated || userCount != 1 {
			t.Errorf("isNewUser = %v, rotated = %v, user count = %d; want false, true, 1", res.IsNewUser, rotated, userCount)
		}
	})

	t.Run("mismatched state is rejected", func(t *testing.T) {
		_, code, err := svc.OAuthCallback(ctx, "oidc", "code-3", "state-X", "state-Y", nil)
		if err == nil || code != common.CodeAuthenticationError {
			t.Errorf("code = %v, err = %v; want CodeAuthenticationError", code, err)
		}
	})
}

// assertOnlyOIDCChannel checks the channel list the login page receives.
func assertOnlyOIDCChannel(t *testing.T, svc *UserService) {
	t.Helper()
	channels, _, err := svc.GetLoginChannels()
	if err != nil {
		t.Fatalf("GetLoginChannels: %v", err)
	}
	if len(channels) != 1 || channels[0].Channel != "oidc" || channels[0].DisplayName != "Example SSO" {
		t.Fatalf("channels = %+v, want only oidc named Example SSO", channels)
	}
}

// assertLoginInitiation checks the authorize redirect and its CSRF state.
func assertLoginInitiation(t *testing.T, svc *UserService, m *mockIdP) {
	t.Helper()
	init, _, err := svc.OAuthLoginInitiate(context.Background(), "oidc", nil)
	if err != nil {
		t.Fatalf("OAuthLoginInitiate: %v", err)
	}
	if init.State == "" {
		t.Error("expected a non-empty CSRF state")
	}
	for _, want := range []string{
		m.baseURL + "/authorize",
		"client_id=" + testClientID,
		"response_type=code",
		"state=" + init.State,
	} {
		if !strings.Contains(init.AuthURL, want) {
			t.Errorf("AuthURL %q missing %q", init.AuthURL, want)
		}
	}
}

// assertProvisionedSSOAccount checks the persisted identity and the rows a
// first SSO login creates.
func assertProvisionedSSOAccount(t *testing.T, email, nickname string) {
	t.Helper()
	var u entity.User
	if err := dao.DB.Where("email = ?", email).First(&u).Error; err != nil {
		t.Fatalf("provisioned user not found: %v", err)
	}
	if u.Nickname != nickname {
		t.Errorf("nickname = %q, want %q", u.Nickname, nickname)
	}
	if u.LoginChannel == nil || *u.LoginChannel != "oidc" {
		t.Errorf("login channel = %v, want oidc", u.LoginChannel)
	}
	if u.Password != nil {
		t.Error("SSO user must not have a password")
	}
	var tenantCount, userTenantCount, fileCount int64
	dao.DB.Model(&entity.Tenant{}).Where("id = ?", u.ID).Count(&tenantCount)
	dao.DB.Model(&entity.UserTenant{}).Where("user_id = ?", u.ID).Count(&userTenantCount)
	dao.DB.Model(&entity.File{}).Where("tenant_id = ?", u.ID).Count(&fileCount)
	if tenantCount != 1 || userTenantCount != 1 || fileCount != 1 {
		t.Errorf("provisioning rows: tenant=%d userTenant=%d file=%d, want 1/1/1",
			tenantCount, userTenantCount, fileCount)
	}
}

// newOIDCLoopFixture wires server config + in-memory DB + a mock IdP and returns
// a service and the mock with its OIDC provider pointed at the mock.
func newOIDCLoopFixture(t *testing.T) (*UserService, *mockIdP) {
	t.Helper()
	setupOIDCServerConfig(t)
	resetOIDCCaches(t)
	pushServiceDB(t, setupServiceTestDB(t))
	m := newMockIdP(t)
	prov := server.GetConfig().GetOAuthConfig().Providers["oidc"]
	if prov == nil {
		t.Fatal("oidc provider not registered")
	}
	prov.Issuer = m.baseURL
	prov.ClientID = testClientID
	prov.ClientSecret = testClientSecret
	prov.RedirectURI = "https://ragflow.example.com/api/v1/auth/oauth/oidc/callback"
	prov.Scope = "openid email profile"
	return NewUserService(), m
}

// TestOIDCRejectsUnverifiedEmail: an untrusted provider that does not assert
// email_verified=true must not let a login bind to an email (account-takeover guard).
func TestOIDCRejectsUnverifiedEmail(t *testing.T) {
	svc, m := newOIDCLoopFixture(t)
	m.idTokClaim = jwt.MapClaims{"sub": "s-unverif", "preferred_username": "nover", "email": "nover@example.com"}
	m.userinfo = map[string]any{"sub": "s-unverif", "email": "nover@example.com"} // no email_verified
	_, code, err := svc.OAuthCallback(context.Background(), "oidc", "c", "s", "s", nil)
	if err == nil {
		t.Fatal("expected unverified email to be rejected")
	}
	if code != common.CodeForbidden {
		t.Errorf("code = %v, want CodeForbidden", code)
	}
}

// TestOIDCTrustEmailVerifiedAllowsUnverified: when the provider is marked
// trust_email_verified, a login is accepted when email_verified is false.
func TestOIDCTrustEmailVerifiedAllowsUnverified(t *testing.T) {
	svc, m := newOIDCLoopFixture(t)
	server.GetConfig().GetOAuthConfig().Providers["oidc"].TrustEmailVerified = true
	m.idTokClaim = jwt.MapClaims{"sub": "s-trust", "preferred_username": "tuser", "email": "tuser@example.com"}
	m.userinfo = map[string]any{"sub": "s-trust", "email": "tuser@example.com", "email_verified": false}
	res, _, err := svc.OAuthCallback(context.Background(), "oidc", "c", "s", "s", nil)
	if err != nil {
		t.Fatalf("trusted provider should accept unverified email: %v", err)
	}
	if !res.IsNewUser {
		t.Error("expected a new user to be provisioned")
	}
}

// TestOIDCRejectsSubMismatch: userinfo sub differing from the ID-token sub is a
// protocol violation (OIDC Core §5.3.2) and must fail.
func TestOIDCRejectsSubMismatch(t *testing.T) {
	svc, m := newOIDCLoopFixture(t)
	m.idTokClaim = jwt.MapClaims{"sub": "id-sub", "email": "x@example.com", "email_verified": true}
	m.userinfo = map[string]any{"sub": "different-sub", "email": "x@example.com", "email_verified": true}
	_, _, err := svc.OAuthCallback(context.Background(), "oidc", "c", "s", "s", nil)
	if err == nil {
		t.Fatal("expected sub mismatch between id_token and userinfo to be rejected")
	}
}

// TestOIDCRejectsDeactivatedUser checks that an account an administrator
// deactivated cannot sign in through SSO.
func TestOIDCRejectsDeactivatedUser(t *testing.T) {
	svc, m := newOIDCLoopFixture(t)
	ctx := context.Background()
	m.idTokClaim = jwt.MapClaims{"sub": "s-off", "email": "off@example.com", "email_verified": true}
	m.userinfo = map[string]any{"sub": "s-off", "email": "off@example.com", "email_verified": true}
	if _, _, err := svc.OAuthCallback(ctx, "oidc", "c1", "s", "s", nil); err != nil {
		t.Fatalf("first login: %v", err)
	}
	if err := dao.DB.Model(&entity.User{}).Where("email = ?", "off@example.com").Update("is_active", "0").Error; err != nil {
		t.Fatalf("deactivate user: %v", err)
	}
	_, code, err := svc.OAuthCallback(ctx, "oidc", "c2", "s", "s", nil)
	if err == nil || code != common.CodeForbidden {
		t.Fatalf("deactivated login: code = %v, err = %v; want CodeForbidden", code, err)
	}
}

// TestOIDCRejectsCollationEmailMatch checks that an account the database
// returns for a differently accented address is not signed in.
func TestOIDCRejectsCollationEmailMatch(t *testing.T) {
	svc, m := newOIDCLoopFixture(t)
	ctx := context.Background()
	m.idTokClaim = jwt.MapClaims{"sub": "s-accent", "email": "jose@example.com", "email_verified": true}
	m.userinfo = map[string]any{"sub": "s-accent", "email": "jose@example.com", "email_verified": true}
	first, _, err := svc.OAuthCallback(ctx, "oidc", "c1", "s", "s", nil)
	if err != nil {
		t.Fatalf("first login: %v", err)
	}

	// SQLite has no accent-insensitive collation, so the query result carries
	// the accented address MySQL would return.
	if err := dao.DB.Callback().Query().After("gorm:query").Register("test:accent", func(tx *gorm.DB) {
		if u, ok := tx.Statement.Dest.(*entity.User); ok {
			u.Email = "josé@example.com"
		}
	}); err != nil {
		t.Fatal(err)
	}
	_, code, err := svc.OAuthCallback(ctx, "oidc", "c2", "s", "s", nil)
	if err == nil || code != common.CodeForbidden {
		t.Fatalf("code = %v, err = %v; want CodeForbidden", code, err)
	}
	var stored entity.User
	if err := dao.DB.First(&stored, "id = ?", first.User.ID).Error; err != nil {
		t.Fatal(err)
	}
	if *stored.AccessToken != *first.User.AccessToken {
		t.Error("rejected login rotated the account's access token")
	}
}

// TestOIDCProvisioningValidatesIdentity checks that a first login stores a
// valid nickname and a normalized email, and rejects a malformed email.
func TestOIDCProvisioningValidatesIdentity(t *testing.T) {
	long := strings.Repeat("名", common.NicknameLimit+1)
	for _, tc := range []struct {
		name, nickname, username, email string
		wantNickname                    string
		wantCode                        common.ErrorCode
	}{
		{"trimmed nickname", " Jane ", "jd", " Jane@Example.com ", "Jane", common.CodeSuccess},
		{"long nickname falls back to username", long, "jd", "jane@example.com", "jd", common.CodeSuccess},
		{"blank names fall back to email", "  ", "  ", "jane@example.com", "jane", common.CodeSuccess},
		{"malformed email", "Jane", "jd", "not-an-email", "", common.CodeDataError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, m := newOIDCLoopFixture(t)
			m.idTokClaim = jwt.MapClaims{"sub": "s1", "email_verified": true,
				"nickname": tc.nickname, "username": tc.username, "email": tc.email}
			m.userinfo = map[string]any{"sub": "s1"}
			_, code, err := svc.OAuthCallback(context.Background(), "oidc", "c", "s", "s", nil)
			if code != tc.wantCode || (err != nil) != (tc.wantCode != common.CodeSuccess) {
				t.Fatalf("code = %v, err = %v, want code %v", code, err, tc.wantCode)
			}
			if err == nil {
				assertProvisionedSSOAccount(t, "jane@example.com", tc.wantNickname)
			}
		})
	}
}
