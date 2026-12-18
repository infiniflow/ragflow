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

package handler

import (
	"net/http"
	"net/url"

	"ragflow/internal/common"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/server"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// oauthStateCookiePrefix namespaces the per-channel CSRF state cookie set at
// login-initiate time and verified (double-submit) at callback time.
const oauthStateCookiePrefix = "ragflow_oauth_state_"

func oauthStateCookieName(channel string) string {
	return oauthStateCookiePrefix + channel
}

// setOAuthStateCookie stores the opaque CSRF state on the browser that started
// the flow. Unlike the post-login auth cookie this one is HttpOnly: the SPA
// never reads it, and it only has to survive the round-trip to the IdP. A
// negative maxAgeSeconds deletes the cookie.
func setOAuthStateCookie(c *gin.Context, channel, state string, maxAgeSeconds int) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     oauthStateCookieName(channel),
		Value:    state,
		Path:     "/",
		MaxAge:   maxAgeSeconds,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   c.Request.TLS != nil,
	})
}

// Error codes the SSO flow passes to the SPA login page, which maps each to a
// localized message. Raw service and IdP errors stay in the server log.
const (
	oauthErrorFailed         = "sso_failed"
	oauthErrorCancelled      = "sso_cancelled"
	oauthErrorSessionExpired = "sso_session_expired"
	oauthErrorNotPermitted   = "sso_not_permitted"
)

// loginErrorURL builds a redirect back to the SPA login page carrying one of
// the oauthError* codes. OAuth callbacks are top-level browser navigations, so
// errors are surfaced as a redirect, not a JSON body.
func loginErrorURL(errorCode string) string {
	return "/login?error=" + url.QueryEscape(errorCode)
}

// genericLoginError maps an internal error code to an oauthError* code.
func genericLoginError(code common.ErrorCode) string {
	switch code {
	case common.CodeAuthenticationError:
		return oauthErrorSessionExpired
	case common.CodeForbidden:
		return oauthErrorNotPermitted
	default:
		return oauthErrorFailed
	}
}

// GetLoginChannels returns the configured SSO channels for the login page.
func (h *UserHandler) GetLoginChannels(c *gin.Context) {
	channels, code, err := h.userService.GetLoginChannels()
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}
	common.RespondSuccess(c, channels, "success")
}

// OAuthLogin starts an SSO login for the channel named in the path by
// redirecting the browser to the provider's authorization endpoint. A CSRF
// state value is both stored server-side (consume-once) and set as an HttpOnly
// cookie for a double-submit check on callback.
func (h *UserHandler) OAuthLogin(c *gin.Context) {
	channel := c.Param("channel")

	init, code, err := h.userService.OAuthLoginInitiate(c.Request.Context(), channel, kvrocks.Get())
	if err != nil {
		common.Error("oauth login initiate failed", err, zap.String("channel", channel))
		c.Redirect(http.StatusFound, loginErrorURL(genericLoginError(code)))
		return
	}

	setOAuthStateCookie(c, channel, init.State, int(init.CookieMaxAge.Seconds()))
	c.Redirect(http.StatusFound, init.AuthURL)
}

// OAuthChannelCallback completes the SSO flow: it verifies the CSRF state,
// exchanges the authorization code, provisions or updates the user, mints the
// signed access token into the ragflow_auth cookie, and redirects into the SPA
// with the ?sso_login=1 marker. The token never appears in a URL.
func (h *UserHandler) OAuthChannelCallback(c *gin.Context) {
	ctx := c.Request.Context()
	channel := c.Param("channel")

	// The state is single-use. The deletion header goes out before any redirect
	// writes the response; the request still carries the cookie value read below.
	expectedState, _ := c.Cookie(oauthStateCookieName(channel))
	setOAuthStateCookie(c, channel, "", -1)

	if idpErr := c.Query("error"); idpErr != "" {
		common.Warn("oauth provider returned error",
			zap.String("channel", channel),
			zap.String("error", idpErr),
			zap.String("error_description", c.Query("error_description")))
		errorCode := oauthErrorFailed
		if idpErr == "access_denied" {
			errorCode = oauthErrorCancelled
		}
		c.Redirect(http.StatusFound, loginErrorURL(errorCode))
		return
	}

	result, errCode, err := h.userService.OAuthCallback(ctx, channel, c.Query("code"), c.Query("state"), expectedState, kvrocks.Get())
	if err != nil {
		common.Error("oauth callback failed", err, zap.String("channel", channel))
		c.Redirect(http.StatusFound, loginErrorURL(genericLoginError(errCode)))
		return
	}

	secretKey, err := server.GetSecretKey(ctx, kvrocks.Get())
	if err != nil {
		common.Error("oauth callback cannot load secret key", err)
		c.Redirect(http.StatusFound, loginErrorURL(oauthErrorFailed))
		return
	}
	authToken, err := issueUserAccessToken(ctx, result.User, secretKey)
	if err != nil {
		common.Error("oauth callback cannot sign access token", err)
		c.Redirect(http.StatusFound, loginErrorURL(oauthErrorFailed))
		return
	}

	setOAuthAuthCookie(c, authToken)
	c.Redirect(http.StatusFound, "/?sso_login=1")
}
