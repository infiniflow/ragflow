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

package common

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

const (
	redactedLogValue      = "[REDACTED]"
	maxLoggedVectorFloats = 3

	// DefaultMaxJSONRequestBodyBytes is the default limit for non-multipart requests.
	DefaultMaxJSONRequestBodyBytes int64 = 1 << 20
	// DefaultMaxMultipartRequestBodyBytes is the default total limit for multipart uploads.
	DefaultMaxMultipartRequestBodyBytes int64 = 1 << 30
	// DefaultMaxDocumentUploadBytes is the default per-file limit for dataset document uploads.
	DefaultMaxDocumentUploadBytes int64 = 128 << 20
	// MaxWebhookRequestBodyBytes is the default and maximum request body size for agent webhooks.
	MaxWebhookRequestBodyBytes int64 = 10 * 1_000_000

	ssrfResponseHeaderTimeoutDefault       = 20 * time.Minute
	schemeSafeResponseHeaderTimeoutDefault = 20 * time.Minute
)

// GetMaxJSONRequestBodyBytes returns the configured non-multipart request-body
// limit in bytes, defaulting to 1 MiB.
func GetMaxJSONRequestBodyBytes() int64 {
	return getMaxConfiguredBytes(EnvMaxJSONContentLength, "", DefaultMaxJSONRequestBodyBytes)
}

// RequestBodyLimitMiddleware bounds request bodies before handlers read them.
// A nil routeLimit or a zero result selects the configured JSON limit.
func RequestBodyLimitMiddleware(routeLimit func(*gin.Context) int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body == nil || c.Request.Body == http.NoBody {
			c.Next()
			return
		}

		var limit int64
		if routeLimit != nil {
			limit = routeLimit(c)
		}
		if limit <= 0 {
			limit = GetMaxJSONRequestBodyBytes()
		}
		if c.Request.ContentLength > limit {
			Respond(c, http.StatusRequestEntityTooLarge, CodeBadRequest, nil, "request body too large")
			c.Abort()
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Next()
	}
}

// GetMaxMultipartRequestBodyBytes returns the configured multipart upload
// request-body limit in bytes, defaulting to 1 GiB. MAX_CONTENT_LENGTH remains
// a fallback for existing deployments when the new variable is unset.
func GetMaxMultipartRequestBodyBytes() int64 {
	return getMaxConfiguredBytes(EnvMaxMultipartContentLength, EnvMaxContentLength, DefaultMaxMultipartRequestBodyBytes)
}

// GetMaxDocumentUploadBytes returns the configured per-file limit for dataset document uploads,
// defaulting to 128 MiB.
func GetMaxDocumentUploadBytes() int64 {
	return getMaxConfiguredBytes(EnvMaxDocumentUploadSize, "", DefaultMaxDocumentUploadBytes)
}

func getMaxConfiguredBytes(envName, fallbackEnvName string, defaultBytes int64) int64 {
	raw := strings.TrimSpace(GetEnv(envName))
	if raw == "" && fallbackEnvName != "" {
		raw = strings.TrimSpace(GetEnv(fallbackEnvName))
	}
	if raw == "" {
		return defaultBytes
	}

	limit, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || limit <= 0 {
		return defaultBytes
	}
	return limit
}

var (
	ssrfHTTPClient               = sync.OnceValue(newSSRFHTTPClient)
	schemeSafeHTTPClient         = sync.OnceValue(newSchemeSafeHTTPClient)
	schemeSafeLongCallHTTPClient = sync.OnceValue(newSchemeSafeLongCallHTTPClient)
)

// ProviderResponseHeaderTimeout lets a deployment shorten the wait for response
// headers, which is what a hung provider endpoint spends on every retry. Each
// client keeps its own default while the override is unset.
func ProviderResponseHeaderTimeout(def time.Duration) time.Duration {
	return getEnvDuration(EnvLLMHTTPResponseHeaderTimeout, def)
}

func GetSSRFHTTPClient() *http.Client {
	return ssrfHTTPClient()
}

// NewSSRFHTTPClient constructs a fresh *http.Client reusing the shared SSRF
// transport with the given timeout and CheckSSRFRedirect policy. Because it
// returns a new http.Client struct, callers never mutate the shared singleton.
func NewSSRFHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Transport:     GetSSRFHTTPClient().Transport,
		Timeout:       timeout,
		CheckRedirect: CheckSSRFRedirect,
	}
}

// CheckSSRFRedirect enforces the shared outbound redirect policy:
//   - caps redirect chains at 10 hops (matching Go's default),
//   - refuses HTTPS -> HTTP downgrades,
//   - refuses cross-origin redirects when credential headers are present, and
//   - validates each redirect target against AssertURLSafeWithContext.
func CheckSSRFRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if len(via) > 0 {
		prev := via[len(via)-1]
		if (strings.EqualFold(via[0].URL.Scheme, "https") || strings.EqualFold(prev.URL.Scheme, "https")) &&
			strings.EqualFold(req.URL.Scheme, "http") {
			return fmt.Errorf("refusing HTTPS to HTTP redirect to %s://%s", req.URL.Scheme, req.URL.Host)
		}
		if (hasOutboundCredentialHeader(req.Header) || hasOutboundCredentialHeader(via[0].Header) || hasOutboundCredentialHeader(prev.Header)) &&
			(!sameOutboundOrigin(req.URL, via[0].URL) || !sameOutboundOrigin(req.URL, prev.URL)) {
			return fmt.Errorf("refusing redirect to %s://%s with credentials", req.URL.Scheme, req.URL.Host)
		}
	}
	if _, _, err := AssertURLSafeWithContext(req.Context(), req.URL.String()); err != nil {
		return err
	}
	return nil
}

func hasOutboundCredentialHeader(h http.Header) bool {
	for _, key := range []string{
		"Authorization",
		"Proxy-Authorization",
		"X-Api-Key",
		"Api-Key",
		"X-Auth-Token",
		"Cookie",
	} {
		if strings.TrimSpace(h.Get(key)) != "" {
			return true
		}
	}
	return false
}

func sameOutboundOrigin(a, b *url.URL) bool {
	if a == nil || b == nil || a.Hostname() == "" || b.Hostname() == "" {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Hostname(), b.Hostname()) &&
		outboundOriginPort(a) == outboundOriginPort(b)
}

func outboundOriginPort(u *url.URL) string {
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err == nil && n > 0 && n <= 65535 {
			return strconv.Itoa(n)
		}
		return p
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

type redactedOutboundError struct {
	msg   string
	cause error
}

func (e *redactedOutboundError) Error() string { return e.msg }
func (e *redactedOutboundError) Unwrap() error { return e.cause }

// RedactSecret replaces non-empty secret occurrences with "[redacted]".
// An empty or whitespace-only secret is a no-op.
func RedactSecret(s, secret string) string {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return s
	}
	return strings.ReplaceAll(s, secret, "[redacted]")
}

func sanitizeOutboundURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "<invalid-url>"
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func isLocationParseError(err error) bool {
	if err == nil {
		return false
	}
	if strings.Contains(err.Error(), "Location header") {
		return true
	}
	var nestedURL *url.Error
	return errors.As(err, &nestedURL) && nestedURL.Op == "parse"
}

// FormatSSRFRequestError returns an actionable error for blocked private
// destinations (guiding operators to ALLOW_ANY_HOST) and strips URL userinfo,
// query parameters, and any non-empty secret from transport errors.
func FormatSSRFRequestError(subject string, err error, secret string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.URL != "" {
		sanitized := *urlErr
		sanitized.URL = sanitizeOutboundURL(urlErr.URL)
		if sanitized.Err != nil && isLocationParseError(sanitized.Err) {
			sanitized.Err = errors.New("invalid redirect location")
		}
		if raw := urlErr.Error(); strings.Contains(msg, raw) {
			msg = strings.ReplaceAll(msg, raw, sanitized.Error())
		} else {
			msg = sanitized.Error()
		}
	}
	msg = RedactSecret(msg, secret)

	var blocked *NonPublicAddressError
	if errors.As(err, &blocked) {
		return &redactedOutboundError{
			msg:   fmt.Sprintf("%s blocked (%s); set %s=1 to authorize trusted self-hosted endpoints", subject, msg, EnvAllowAnyHost),
			cause: err,
		}
	}
	if msg == err.Error() {
		return err
	}
	return &redactedOutboundError{msg: msg, cause: err}
}

func newSSRFHTTPClient() *http.Client {
	t := newSSRFTransport()

	var rt http.RoundTripper = t
	rt = &strictSSRFTransport{base: rt}
	rt = NewProviderLoggingTransport(rt)
	return &http.Client{Transport: rt}
}

// newSSRFTransport builds the transport the SSRF client uses: the standard
// dialer with the address check in its Control hook, and no proxy, because a
// proxy resolves the target itself.
func newSSRFTransport() *http.Transport {
	var t *http.Transport
	if dt, ok := http.DefaultTransport.(*http.Transport); ok {
		t = dt.Clone()
	} else {
		t = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	t.MaxIdleConns = 100
	t.MaxIdleConnsPerHost = 10
	t.IdleConnTimeout = 90 * time.Second
	t.DisableCompression = false
	t.ResponseHeaderTimeout = ProviderResponseHeaderTimeout(ssrfResponseHeaderTimeoutDefault)
	t.TLSHandshakeTimeout = 30 * time.Second

	// Validate the address the socket is about to reach. net.Dialer.Control runs
	// after the hostname is resolved and before the connect, so the IP checked
	// there is the IP dialed: a hostname that resolves differently between the
	// request-level check and the connect cannot reach an address the guard
	// refuses. The standard dialer keeps its own family scheduling, dial budget
	// and socket ownership, so nothing here reimplements it.
	t.DialContext = (&net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
		Control:   ssrfDialControl,
	}).DialContext
	// A proxied request is dialed to the proxy, which resolves the target
	// itself, so the hook would never see the address the request ends up at.
	// Clearing the proxy changes the egress of every caller of this client, so
	// say once which variable was ignored rather than switching silently.
	if proxyVar := ssrfProxyVariable(); proxyVar != "" {
		noteSSRFProxyBypass(proxyVar)
	}
	t.Proxy = nil

	return t
}

var noteSSRFProxyBypassOnce sync.Once

// ssrfProxyVariable names the environment variable that would have supplied a
// proxy for this client, so the warning can say what was ignored.
func ssrfProxyVariable() string {
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if strings.TrimSpace(os.Getenv(name)) != "" {
			return name
		}
	}
	return ""
}

// noteSSRFProxyBypass logs once that a configured proxy does not apply to the
// SSRF client, which is the price of validating the address that is dialed.
func noteSSRFProxyBypass(name string) {
	noteSSRFProxyBypassOnce.Do(func() {
		logSSRFProxyBypass(name)
	})
}

// logSSRFProxyBypass writes the warning through the logger InitLogger sets up.
// zap.L() is not wired in this service, so a message sent there would never be
// seen; the global is kept only as a fallback for a caller that runs before
// InitLogger.
func logSSRFProxyBypass(name string) {
	const msg = "SSRF HTTP client dials directly: the configured proxy is not used, so the address checked is the address dialed"
	if Logger != nil {
		Logger.Warn(msg, zap.String("variable", name))
		return
	}
	zap.L().Warn(msg, zap.String("variable", name))
}

func GetSchemeSafeHTTPClient() *http.Client {
	return schemeSafeHTTPClient()
}

func newSchemeSafeHTTPClient() *http.Client {
	return buildSchemeSafeHTTPClient(ProviderResponseHeaderTimeout(schemeSafeResponseHeaderTimeoutDefault))
}

// GetSchemeSafeLongCallHTTPClient returns the scheme-safe client for endpoints
// that answer only when the work is done, such as a synchronous OCR parse. It
// sets no response-header timeout and ignores LLM_HTTP_RESPONSE_HEADER_TIMEOUT,
// so every request must carry a context deadline.
func GetSchemeSafeLongCallHTTPClient() *http.Client {
	return schemeSafeLongCallHTTPClient()
}

func newSchemeSafeLongCallHTTPClient() *http.Client {
	return buildSchemeSafeHTTPClient(0)
}

func buildSchemeSafeHTTPClient(responseHeaderTimeout time.Duration) *http.Client {
	var t *http.Transport
	if dt, ok := http.DefaultTransport.(*http.Transport); ok {
		t = dt.Clone()
	} else {
		t = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	t.MaxIdleConns = 5000
	t.MaxIdleConnsPerHost = 500
	t.IdleConnTimeout = 90 * time.Second
	t.DisableCompression = false
	t.ResponseHeaderTimeout = responseHeaderTimeout
	t.TLSHandshakeTimeout = 30 * time.Second

	var rt http.RoundTripper = t
	rt = &schemeSafeTransport{base: rt}
	rt = NewProviderLoggingTransport(rt)
	return &http.Client{Transport: rt}
}

// NewProviderLoggingTransport wraps base with provider payload and timing logging
// when LLM_DEBUG is enabled. Otherwise it returns base directly.
// A nil base uses http.DefaultTransport.
func NewProviderLoggingTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	if !IsLLMDebugEnabled() {
		return base
	}
	return &providerLoggingTransport{base: base, now: time.Now}
}

type providerLoggingTransport struct {
	base http.RoundTripper
	now  func() time.Time
}

type skipProviderLoggingKey struct{}

// WithoutProviderLogging keeps sensitive requests and responses out of
// LLM_DEBUG without changing the shared client's transport or URL checks.
func WithoutProviderLogging(ctx context.Context) context.Context {
	return context.WithValue(ctx, skipProviderLoggingKey{}, true)
}

func (t *providerLoggingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Context().Value(skipProviderLoggingKey{}) == true {
		return t.base.RoundTrip(req)
	}
	providerURL := redactProviderURL(req.URL)
	payload, err := readAndRestoreRequestBody(req)
	if err != nil {
		return nil, err
	}
	logPayload := redactProviderPayload(req.Header.Get("Content-Type"), payload)

	startedAt := t.now()
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		logProviderCall(providerURL, logPayload, 0, "", t.now().Sub(startedAt), 0, err)
		return nil, err
	}
	if resp.Body == nil {
		logProviderCall(providerURL, logPayload, resp.StatusCode, "", t.now().Sub(startedAt), 0, nil)
		return resp, nil
	}

	resp.Body = &providerResponseBody{
		ReadCloser: resp.Body,
		startedAt:  startedAt,
		now:        t.now,
		log: func(body []byte, took, firstToken time.Duration) {
			logProviderCall(providerURL, logPayload, resp.StatusCode, redactProviderBody(body), took, firstToken, nil)
		},
	}
	return resp, nil
}

// providerResponseBody captures bytes while callers consume them, preserving
// streaming delivery instead of eagerly reading the entire provider response.
type providerResponseBody struct {
	io.ReadCloser
	body       bytes.Buffer
	startedAt  time.Time
	now        func() time.Time
	firstToken time.Duration
	firstOnce  sync.Once
	logOnce    sync.Once
	log        func([]byte, time.Duration, time.Duration)
}

func (b *providerResponseBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.firstOnce.Do(func() {
			b.firstToken = b.now().Sub(b.startedAt)
		})
		_, _ = b.body.Write(p[:n])
	}
	if err == io.EOF {
		b.writeLogOnce()
	}
	return n, err
}

func (b *providerResponseBody) Close() error {
	err := b.ReadCloser.Close()
	b.writeLogOnce()
	return err
}

func (b *providerResponseBody) writeLogOnce() {
	b.logOnce.Do(func() {
		b.log(b.body.Bytes(), b.now().Sub(b.startedAt), b.firstToken)
	})
}

func readAndRestoreRequestBody(req *http.Request) ([]byte, error) {
	if req.Body == nil {
		return nil, nil
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read provider request body for logging: %w", err)
	}
	_ = req.Body.Close()
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.ContentLength = int64(len(body))
	return body, nil
}

func redactProviderURL(requestURL *url.URL) string {
	if requestURL == nil {
		return ""
	}
	redacted := *requestURL
	if redacted.User != nil {
		redacted.User = url.User(redacted.User.Username())
	}
	redacted.RawQuery = redactFormValues(redacted.Query())
	return redacted.String()
}

func redactFormValues(form url.Values) string {
	for key := range form {
		if isSensitiveLogKey(key) {
			form.Set(key, redactedLogValue)
		}
	}
	return form.Encode()
}

// multipartTextField matches a field of a multipart form: what leads to its
// value, its name, and its value.
var multipartTextField = regexp.MustCompile(`((?i:content-disposition): form-data; name="([^"]*)"(?:\r\n[^\r\n]+)*\r\n\r\n)([^\r\n]*)`)

// redactProviderPayload redacts the body of a request. Forms carry credentials
// too, and only the content type tells them from text.
func redactProviderPayload(contentType string, body []byte) string {
	mediaType, _, _ := mime.ParseMediaType(contentType)
	switch mediaType {
	case "application/x-www-form-urlencoded":
		form, err := url.ParseQuery(string(body))
		if err != nil {
			return redactedLogValue
		}
		return redactFormValues(form)
	case "multipart/form-data":
		return multipartTextField.ReplaceAllStringFunc(string(body), func(field string) string {
			if part := multipartTextField.FindStringSubmatch(field); isSensitiveLogKey(part[2]) {
				return part[1] + redactedLogValue
			}
			return field
		})
	default:
		return redactProviderBody(body)
	}
}

func redactProviderBody(body []byte) string {
	if len(body) == 0 {
		return ""
	}

	var value any
	if err := json.Unmarshal(body, &value); err == nil {
		redactProviderValue(value)
		if redacted, err := json.Marshal(value); err == nil {
			return string(redacted)
		}
	}

	lines := strings.Split(string(body), "\n")
	redactedAny := false
	for i, line := range lines {
		prefix, data, ok := strings.Cut(line, "data:")
		if !ok || strings.TrimSpace(data) == "[DONE]" {
			continue
		}
		var event any
		if err := json.Unmarshal([]byte(strings.TrimSpace(data)), &event); err != nil {
			continue
		}
		redactProviderValue(event)
		redacted, err := json.Marshal(event)
		if err != nil {
			continue
		}
		lines[i] = prefix + "data: " + string(redacted)
		redactedAny = true
	}
	if redactedAny {
		return strings.Join(lines, "\n")
	}
	return string(body)
}

func redactProviderValue(value any) {
	switch value := value.(type) {
	case map[string]any:
		for key, child := range value {
			if isSensitiveLogKey(key) {
				value[key] = redactedLogValue
				continue
			}
			if isVectorLogKey(key) {
				child = truncateLoggedVectors(child)
				value[key] = child
			}
			redactProviderValue(child)
		}
	case []any:
		for _, child := range value {
			redactProviderValue(child)
		}
	}
}

func isVectorLogKey(key string) bool {
	switch strings.ToLower(key) {
	case "embedding", "embeddings", "vector", "vectors":
		return true
	default:
		return false
	}
}

func truncateLoggedVectors(value any) any {
	switch value := value.(type) {
	case []any:
		if isNumericVector(value) {
			if len(value) > maxLoggedVectorFloats {
				return value[:maxLoggedVectorFloats]
			}
			return value
		}
		for i, child := range value {
			value[i] = truncateLoggedVectors(child)
		}
	case map[string]any:
		for key, child := range value {
			value[key] = truncateLoggedVectors(child)
		}
	}
	return value
}

func isNumericVector(value []any) bool {
	if len(value) == 0 {
		return false
	}
	for _, item := range value {
		if _, ok := item.(float64); !ok {
			return false
		}
	}
	return true
}

func isSensitiveLogKey(key string) bool {
	normalized := strings.NewReplacer("-", "", "_", "", ".", "").Replace(strings.ToLower(key))
	switch normalized {
	case "apikey", "authorization", "accesstoken", "refreshtoken", "devicecode", "password", "secret", "token", "key":
		return true
	default:
		return false
	}
}

func logProviderCall(providerURL, payload string, statusCode int, responseBody string, took, firstToken time.Duration, err error) {
	request := fmt.Sprintf("url=%s payload=%s", providerURL, payload)
	response := fmt.Sprintf("response_code=%d took=%s first-token=%s response_body=%s", statusCode, took, firstToken, responseBody)
	if err != nil {
		response += " error=" + err.Error()
	}
	logRequestResponseWarn(request, response, err == nil && statusCode >= 200 && statusCode < 300)
}

// schemeSafeTransport wraps an http.RoundTripper so every outgoing request is
// validated by the lenient SSRF guard (http/https scheme + non-empty host).
// Private and loopback hosts are permitted. Used only by local-inference
// drivers that may target a user's own network.
type schemeSafeTransport struct{ base http.RoundTripper }

func (t *schemeSafeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := AssertURLSchemeSafe(req.URL.String()); err != nil {
		return nil, err
	}
	return t.base.RoundTrip(req)
}

// strictSSRFTransport wraps an http.RoundTripper so every outgoing request is
// validated by the SSRF guard (scheme + host + globally routable IP unless
// ALLOW_ANY_HOST is enabled).
// This is the default for cloud-hosted model drivers and blocks private hosts,
// loopback, link-local, and cloud metadata endpoints unless explicitly enabled.
type strictSSRFTransport struct{ base http.RoundTripper }

func (t *strictSSRFTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if _, _, err := AssertURLSafeWithContext(req.Context(), req.URL.String()); err != nil {
		return nil, err
	}
	return t.base.RoundTrip(req)
}

var AllowedURLSchemes = []string{"http", "https"}

// LookupHost is the indirection used to resolve hostnames. Tests override it.
var LookupHost = net.LookupHost

// allowAnyHost reads the shared environment opt-in. Scheme, host, and DNS
// validation still apply when private addresses are permitted.
func allowAnyHost() bool {
	return AllowConfiguredPrivateHost()
}

// AssertURLSchemeSafe is a lenient SSRF guard for drivers that may legitimately
// target private networks or loopback addresses (e.g. self-hosted Ollama, vLLM,
// Xinference). It only rejects dangerous schemes and empty hosts; it does not
// resolve DNS and does not require public routability. Use this only where
// private hosts are explicitly permitted; cloud-hosted drivers must use AssertURLSafe.
var AssertURLSchemeSafe = func(rawURL string) error {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("invalid url")
	}

	scheme := strings.ToLower(parsed.Scheme)
	if !slices.Contains(AllowedURLSchemes, scheme) {
		sorted := append([]string(nil), AllowedURLSchemes...)
		sort.Strings(sorted)
		return fmt.Errorf("disallowed URL scheme: '%s'. Only %v are allowed", scheme, sorted)
	}

	if parsed.Hostname() == "" {
		return fmt.Errorf("URL is missing a host")
	}

	return nil
}

var AssertURLSafe = func(rawURL string) (hostname, resolvedIP string, err error) {
	return assertURLSafe(rawURL, LookupHost)
}

// NonPublicAddressError is the guard's refusal of a URL that resolves to an
// address which is not publicly routable.
//
// It is a type rather than only a message because the caller's advice differs
// by cause: a rejected private address means the deployment forbids dialling it
// (nothing is wrong with the endpoint), while any other failure means the
// endpoint itself did not answer. Matching on message text made that
// distinction depend on wording.
type NonPublicAddressError struct {
	Address string
}

func (e *NonPublicAddressError) Error() string {
	return fmt.Sprintf("URL resolves to a non-public address (%s), which is not allowed", e.Address)
}

// AssertURLSafeWithContext validates every resolved address while allowing
// cancellation and deadlines to interrupt DNS resolution.
var AssertURLSafeWithContext = func(ctx context.Context, rawURL string) (hostname, resolvedIP string, err error) {
	return assertURLSafe(rawURL, func(host string) ([]string, error) {
		return net.DefaultResolver.LookupHost(ctx, host)
	})
}

// ssrfDialControl validates the concrete address a dial is about to connect to.
// net.Dialer calls it after the hostname is resolved and before the connect,
// which is the one point where the checked address and the dialed address are
// the same by construction.
func ssrfDialControl(_, address string, _ syscall.RawConn) error {
	if allowAnyHost() {
		return nil
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("ssrf guard: cannot read the dial address %q: %w", address, err)
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return fmt.Errorf("ssrf guard: the dial address %q is not an IP address", address)
	}
	if !IsGlobalIP(effectiveIP(ip)) {
		return fmt.Errorf("ssrf guard: refusing to connect to a non-public address (%s)", ip.String())
	}
	return nil
}

func assertURLSafe(rawURL string, lookup func(string) ([]string, error)) (hostname, resolvedIP string, err error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", "", fmt.Errorf("invalid url")
	}

	scheme := strings.ToLower(parsed.Scheme)
	if !slices.Contains(AllowedURLSchemes, scheme) {
		sorted := append([]string(nil), AllowedURLSchemes...)
		sort.Strings(sorted)
		return "", "", fmt.Errorf("disallowed URL scheme: '%s'. Only %v are allowed", scheme, sorted)
	}

	hostname = parsed.Hostname()
	if hostname == "" {
		return "", "", fmt.Errorf("URL is missing a host")
	}

	allowAny := allowAnyHost()
	addresses, err := lookup(hostname)
	if err != nil {
		return "", "", fmt.Errorf("could not resolve hostname '%s': %w", hostname, err)
	}
	if len(addresses) == 0 {
		return "", "", fmt.Errorf("hostname '%s' resolved to no addresses", hostname)
	}

	for _, addr := range addresses {
		ip := net.ParseIP(addr)
		if ip == nil {
			return "", "", fmt.Errorf("could not parse resolved address '%s' for hostname '%s'", addr, hostname)
		}
		if !allowAny && !IsGlobalIP(effectiveIP(ip)) {
			return "", "", &NonPublicAddressError{Address: ip.String()}
		}
		if resolvedIP == "" {
			resolvedIP = ip.String()
		}
	}
	return hostname, resolvedIP, nil
}

// AssertHostSafe validates a bare host (a hostname or a literal IP, with no
// scheme or port) and returns the first validated IP. It is the
// host-type counterpart of AssertURLSafe: every resolved address must be
// globally routable unless ALLOW_ANY_HOST is enabled (private, loopback,
// link-local, metadata, multicast and reserved ranges are otherwise rejected).
// Callers dial the returned IP directly so DNS cannot rebind the connection
// to an internal address between validation and the TCP connect.
//
// Used by host-based data sources (IMAP/MySQL/PostgreSQL) and by the ExeSQL /
// test_db_connection host guards.
var AssertHostSafe = func(host string) (resolvedIP string, err error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", fmt.Errorf("host is missing")
	}

	allowAny := allowAnyHost()
	if ip := net.ParseIP(host); ip != nil {
		if !allowAny && !IsGlobalIP(effectiveIP(ip)) {
			return "", fmt.Errorf("host is not a public address (%s), which is not allowed", ip.String())
		}
		return ip.String(), nil
	}

	addresses, err := LookupHost(host)
	if err != nil {
		return "", fmt.Errorf("could not resolve hostname '%s': %w", host, err)
	}
	if len(addresses) == 0 {
		return "", fmt.Errorf("hostname '%s' resolved to no addresses", host)
	}

	for _, addr := range addresses {
		ip := net.ParseIP(addr)
		if ip == nil {
			return "", fmt.Errorf("could not parse resolved address '%s' for hostname '%s'", addr, host)
		}
		if !allowAny && !IsGlobalIP(effectiveIP(ip)) {
			return "", fmt.Errorf("hostname '%s' resolves to a non-public address (%s), which is not allowed", host, ip.String())
		}
		if resolvedIP == "" {
			resolvedIP = ip.String()
		}
	}
	return resolvedIP, nil
}

// effectiveIP unwraps IPv4-mapped IPv6 addresses (e.g. ::ffff:127.0.0.1) so
// the routability check sees the IPv4 form. Without this, an attacker could
// bypass the guard with an IPv4-mapped IPv6 representation of a private host.
func effectiveIP(ip net.IP) net.IP {
	if v4 := ip.To4(); v4 != nil {
		return v4
	}
	return ip
}

// IsGlobalIP reports address routability without consulting ALLOW_ANY_HOST.
// An address is global if it is none of {unspecified, loopback, multicast, link-local,
// private (including CGNAT and IPv6 ULA), benchmarking, documentation,
// reserved}.
func IsGlobalIP(ip net.IP) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsPrivate() {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		// 0.0.0.0/8 — "this network"; 0.x.y.z routes to localhost on Linux.
		if v4[0] == 0 {
			return false
		}
		// CGNAT 100.64.0.0/10 — not flagged by IsPrivate in older Go versions.
		if v4[0] == 100 && v4[1]&0xC0 == 64 {
			return false
		}
		// 192.0.0.0/24 reserved for IETF protocol assignments.
		if v4[0] == 192 && v4[1] == 0 && v4[2] == 0 {
			return false
		}
		// 192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24 documentation (TEST-NET-1/2/3).
		if v4[0] == 192 && v4[1] == 0 && v4[2] == 2 {
			return false
		}
		if v4[0] == 198 && v4[1] == 51 && v4[2] == 100 {
			return false
		}
		if v4[0] == 203 && v4[1] == 0 && v4[2] == 113 {
			return false
		}
		// 198.18.0.0/15 benchmarking.
		if v4[0] == 198 && (v4[1] == 18 || v4[1] == 19) {
			return false
		}
		// 240.0.0.0/4 reserved (excluding 255.255.255.255 which IsUnspecified misses).
		if v4[0] >= 240 {
			return false
		}
	} else if v6 := ip.To16(); v6 != nil {
		// 2001:db8::/32 documentation prefix.
		if v6[0] == 0x20 && v6[1] == 0x01 && v6[2] == 0x0d && v6[3] == 0xb8 {
			return false
		}
		// 100::/64 discard-only address block.
		if v6[0] == 0x01 && v6[1] == 0x00 && allZero(v6[2:8]) {
			return false
		}
		// IPv6 transition addresses (6to4, NAT64, Teredo, IPv4-compatible) embed
		// an arbitrary IPv4 address that none of the checks above look at. Unwrap
		// and re-check it so 2002:7f00:1::1 is treated as 127.0.0.1.
		for _, inner := range embeddedIPv4(v6) {
			if !IsGlobalIP(inner) {
				return false
			}
		}
	}
	return true
}

// embeddedIPv4 returns the IPv4 addresses carried inside an IPv6 transition
// address, or nil when it carries none. Teredo yields two: the relay server and
// the (obfuscated) client.
func embeddedIPv4(v6 net.IP) []net.IP {
	switch {
	// 6to4 — RFC 3056, 2002::/16, IPv4 in bytes 2-6.
	case v6[0] == 0x20 && v6[1] == 0x02:
		return []net.IP{net.IPv4(v6[2], v6[3], v6[4], v6[5])}

	// NAT64 well-known prefix — RFC 6052, 64:ff9b::/96, IPv4 in the low 32 bits.
	case v6[0] == 0x00 && v6[1] == 0x64 && v6[2] == 0xff && v6[3] == 0x9b && allZero(v6[4:12]):
		return []net.IP{net.IPv4(v6[12], v6[13], v6[14], v6[15])}

	// NAT64 local-use prefix — RFC 8215, 64:ff9b:1::/48. The embedded IPv4
	// position depends on the operator's prefix length, so block the range.
	case v6[0] == 0x00 && v6[1] == 0x64 && v6[2] == 0xff && v6[3] == 0x9b && v6[4] == 0x00 && v6[5] == 0x01:
		return []net.IP{net.IPv4zero}

	// Teredo — RFC 4380, 2001::/32. Server IPv4 in bytes 4-8, client IPv4 in
	// bytes 12-16 obfuscated by XOR with 0xff.
	case v6[0] == 0x20 && v6[1] == 0x01 && v6[2] == 0x00 && v6[3] == 0x00:
		return []net.IP{
			net.IPv4(v6[4], v6[5], v6[6], v6[7]),
			net.IPv4(v6[12]^0xff, v6[13]^0xff, v6[14]^0xff, v6[15]^0xff),
		}

	// IPv4-compatible — deprecated ::a.b.c.d, not unwrapped by net.IP.To4.
	case allZero(v6[0:12]):
		return []net.IP{net.IPv4(v6[12], v6[13], v6[14], v6[15])}
	}
	return nil
}

func allZero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}

func ParseRequestIntPositive(c *gin.Context, parameter, parameterName string, defaultValue int) (int, error) {
	var parameterInt int
	var err error
	if parameter == "" {
		parameterInt = defaultValue
	} else {
		parameterInt, err = strconv.Atoi(parameter)
		if err != nil {
			return defaultValue, fmt.Errorf("%w: %s must be an integer", err, parameterName)
		}
	}

	if parameterInt < 0 {
		return defaultValue, fmt.Errorf("%s must be a positive integer or zero", parameterName)
	}
	return parameterInt, nil
}
