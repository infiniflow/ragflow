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

package connector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// restAPIOAuth2RefreshSkew is how long before expiry a token is replaced.
	restAPIOAuth2RefreshSkew = 60 * time.Second
	// restAPIOAuth2MaxLifetime caps how long a token is cached when the
	// provider sends a very large expires_in.
	restAPIOAuth2MaxLifetime = 24 * time.Hour
	// restAPIOAuth2MaxResponseBytes caps the token endpoint response.
	restAPIOAuth2MaxResponseBytes = 1 << 20
)

var errRestAPIOAuth2Redirect = errors.New("REST API OAuth2 token endpoint must not redirect")

// restAPIOAuth2Client obtains and caches access tokens with the OAuth 2.0
// client credentials grant (RFC 6749 section 4.4).
type restAPIOAuth2Client struct {
	tokenURL     string
	clientID     string
	clientSecret string
	scope        string
	params       map[string]string
	useBasicAuth bool
	now          func() time.Time

	mu        sync.Mutex
	token     string
	refreshAt time.Time // zero when the token endpoint gave no expiry
}

// newOAuth2Client reads the OAuth 2.0 settings: the token endpoint and request
// options from auth_config, client_id and client_secret from credentials.
func (c *RestAPIConnector) newOAuth2Client() (*restAPIOAuth2Client, error) {
	authConfig := c.cfg.AuthConfig
	tokenURL := strings.TrimSpace(stringConfig(authConfig["token_url"]))
	clientID := stringConfig(c.credentials["client_id"])
	clientSecret := stringConfig(c.credentials["client_secret"])
	if tokenURL == "" || clientID == "" || clientSecret == "" {
		return nil, &ConnectorMissingCredentialError{Message: "REST API (oauth2_client_credentials) requires 'token_url' in auth_config and 'client_id' and 'client_secret' in credentials"}
	}
	return &restAPIOAuth2Client{
		tokenURL:     tokenURL,
		clientID:     clientID,
		clientSecret: clientSecret,
		scope:        strings.TrimSpace(stringConfig(authConfig["scope"])),
		params:       restAPITextToDict(authConfig["token_params"]),
		useBasicAuth: strings.TrimSpace(stringConfig(authConfig["client_auth_method"])) == restAPIOAuth2ClientAuthBasic,
		now: func() time.Time {
			if c.now != nil {
				return c.now()
			}
			return time.Now()
		},
	}, nil
}

// accessToken returns a cached token, requesting a new one when none is cached,
// the cached one is near expiry, or the cached one equals rejected (a token the
// API just answered 401 for).
func (o *restAPIOAuth2Client) accessToken(ctx context.Context, rejected string) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.token != "" && o.token != rejected && (o.refreshAt.IsZero() || o.now().Before(o.refreshAt)) {
		return o.token, nil
	}
	o.token = ""
	// The token is issued after the request starts, so a deadline measured from
	// here is never later than the real expiry, however slow the response.
	requestedAt := o.now()
	token, expiresIn, err := o.requestToken(ctx)
	if err != nil {
		return "", err
	}
	lifetime, known := restAPIOAuth2Lifetime(expiresIn)
	o.token = token
	o.refreshAt = time.Time{}
	if known {
		// A zero lifetime sets refreshAt to requestedAt, so an already expired
		// token is used for this request only.
		skew := restAPIOAuth2RefreshSkew
		if lifetime < 2*skew {
			skew = lifetime / 2
		}
		o.refreshAt = requestedAt.Add(lifetime - skew)
	}
	return token, nil
}

// requestToken performs the client credentials exchange. Credential and
// configuration problems are returned as typed errors so page fetches do not
// retry them; network failures, 408, 429 and 5xx responses stay retriable.
func (o *restAPIOAuth2Client) requestToken(ctx context.Context) (string, json.RawMessage, error) {
	form := url.Values{}
	for k, v := range o.params {
		form.Set(k, v)
	}
	form.Set("grant_type", "client_credentials")
	if o.scope != "" {
		form.Set("scope", o.scope)
	}
	if o.useBasicAuth {
		// Use exactly one client authentication method.
		form.Del("client_id")
		form.Del("client_secret")
	} else {
		form.Set("client_id", o.clientID)
		form.Set("client_secret", o.clientSecret)
	}
	resp, err := connectorRequest(ctx, connectorRequestOptions{
		Method: http.MethodPost,
		RawURL: o.tokenURL,
		Body:   []byte(form.Encode()),
		Headers: map[string]string{
			"Content-Type": "application/x-www-form-urlencoded",
			"Accept":       "application/json",
		},
		Timeout: restAPIRequestTimeout,
		Prepare: func(req *http.Request, _ connectorRequestHop) error {
			if o.useBasicAuth {
				// RFC 6749 section 2.3.1: form-encode both values first.
				req.SetBasicAuth(url.QueryEscape(o.clientID), url.QueryEscape(o.clientSecret))
			}
			return nil
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errRestAPIOAuth2Redirect
		},
	})
	if err != nil {
		var unsafe *connectorUnsafeURLError
		switch {
		case errors.As(err, &unsafe):
			return "", nil, &ConnectorValidationError{Message: "Unsafe REST API OAuth2 token URL: " + unsafe.Err.Error()}
		case errors.Is(err, errRestAPIOAuth2Redirect), errors.Is(err, errConnectorCrossOriginBodyRedirect):
			return "", nil, &ConnectorMissingCredentialError{Message: errRestAPIOAuth2Redirect.Error()}
		}
		return "", nil, fmt.Errorf("REST API OAuth2 token request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, restAPIOAuth2MaxResponseBytes))
	if err != nil {
		return "", nil, fmt.Errorf("REST API OAuth2 token response read failed: %w", err)
	}
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusRequestTimeout {
		return "", nil, fmt.Errorf("REST API OAuth2 token request failed with http %d", resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		return "", nil, &ConnectorMissingCredentialError{Message: fmt.Sprintf("REST API OAuth2 token request failed with HTTP %d: %s", resp.StatusCode, oauth2TokenErrorDetail(body))}
	}
	var payload struct {
		AccessToken string          `json:"access_token"`
		TokenType   string          `json:"token_type"`
		ExpiresIn   json.RawMessage `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", nil, &ConnectorMissingCredentialError{Message: "REST API OAuth2 token response is not valid JSON"}
	}
	if payload.AccessToken == "" {
		return "", nil, &ConnectorMissingCredentialError{Message: "REST API OAuth2 token response has no access_token"}
	}
	// The token is sent as a Bearer token. Some providers omit token_type, so
	// only a different, explicit type is rejected.
	if payload.TokenType != "" && !strings.EqualFold(payload.TokenType, "bearer") {
		return "", nil, &ConnectorMissingCredentialError{Message: fmt.Sprintf("REST API OAuth2 token response has unsupported token_type %q; only Bearer tokens are supported", payload.TokenType)}
	}
	return payload.AccessToken, payload.ExpiresIn, nil
}

// restAPIOAuth2Lifetime parses expires_in, which providers send as a number or
// a numeric string. known is false when the value is absent or not a number;
// a zero or negative value is known and means the token is already expired.
// The lifetime is capped at restAPIOAuth2MaxLifetime.
func restAPIOAuth2Lifetime(raw json.RawMessage) (lifetime time.Duration, known bool) {
	text := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	seconds, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(seconds) {
		return 0, false
	}
	if seconds <= 0 {
		return 0, true
	}
	if seconds >= restAPIOAuth2MaxLifetime.Seconds() {
		return restAPIOAuth2MaxLifetime, true
	}
	return time.Duration(seconds * float64(time.Second)), true
}
