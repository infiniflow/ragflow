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

// Package component — Invoke component (T3).
//
// Invoke is the canvas HTTP client node. It supports GET/POST/
// PUT/DELETE with custom headers, optional proxy, and per-request
// timeout, and wraps the underlying net/http.Transport with
// go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp
// .NewTransport so outbound calls automatically propagate W3C
// traceparent headers.
//
// SSRF guard: every outbound URL is validated against
// the shared common.AssertURLSafe before any network I/O, unless
// ALLOW_ANY_HOST permits private hosts. Both the target URL and
// an optional proxy URL are checked — the proxy
// vector matters because the Go transport hands the request to the
// proxy host, which would otherwise re-resolve the original host
// and re-open the rebinding window the SSRF guard just closed. To
// defeat DNS rebinding the transport dials the validated IP
// directly (utility.PinnedHTTPClient) and we disable redirect
// following so a 30x to a private host cannot bypass the guard.
package component

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/utility"
)

const (
	componentNameInvoke = "Invoke"

	defaultInvokeTimeout   = 30 * time.Second
	defaultInvokeUserAgent = "ragflow-agent/1.0 (Invoke component)"
	defaultInvokeContentCT = "application/json"
	maxInvokeResponseBody  = 16 << 20 // 16 MiB; hard cap to avoid OOM
)

// invokeClockOrigin gives Invoke's _created_time monotonic-clock
// semantics. Its absolute value is process-local; only elapsed
// durations are meaningful.
var invokeClockOrigin = time.Now()

// InvokeComponent is the HTTP client node. Its node configuration is immutable
// across invocations.
type InvokeComponent struct {
	name   string
	params map[string]any
}

// NewInvokeComponent constructs an Invoke component.
func NewInvokeComponent(params map[string]any) (Component, error) {
	if err := validateInvokeVariables(componentNameInvoke, params, false); err != nil {
		return nil, runtime.NewUserFacingError(err.Error())
	}
	return &InvokeComponent{name: componentNameInvoke, params: cloneInvokeParams(params)}, nil
}

// Name returns the registered component name.
func (i *InvokeComponent) Name() string { return i.name }

// Invoke executes a single HTTP request and returns its response text as
// `result`, matching the Python Invoke component. See Inputs() for the
// param
//
// SSRF flow:
//  1. Validate the target URL (private addresses are rejected unless
//     ALLOW_ANY_HOST is enabled; scheme and DNS checks always apply).
//  2. Validate the optional proxy URL the same way (the proxy
//     re-resolves the target host; an unsafe proxy would defeat
//     step 1).
//  3. Use utility.PinnedHTTPClient to dial the validated IP
//     for the target host — closing the TOCTOU window between
//     validation and connect.
//  4. Disable redirect following so a 30x to a private host cannot
//     silently bypass the guard.
//
// On any of those checks failing the function returns an `_ERROR`
// output (no Go error) so the canvas can route around the failure
// the same way the Python fix does, instead of crashing the node.
func (i *InvokeComponent) Invoke(ctx context.Context, db *gorm.DB, inputs map[string]any) (output map[string]any, invokeErr error) {
	startedAt := time.Now()
	defer func() {
		if output == nil {
			return
		}
		output["_created_time"] = startedAt.Sub(invokeClockOrigin).Seconds()
		output["_elapsed_time"] = time.Since(startedAt).Seconds()
	}()

	inputs = i.mergeInputs(inputs)
	method, _ := inputs["method"].(string)
	method = strings.ToUpper(strings.TrimSpace(method))
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete:
	default:
		return nil, fmt.Errorf("Invoke: invalid method %q (want GET/POST/PUT/DELETE)", method)
	}
	rawURL, _ := inputs["url"].(string)
	if rawURL == "" {
		return nil, errors.New("Invoke: url is required")
	}
	// Only the node's own URL is a template; one supplied by upstream is data.
	if _, configured := i.params["url"]; configured {
		resolved, err := resolveInvokeURL(ctx, rawURL)
		if err != nil {
			return nil, fmt.Errorf("Invoke: url: %w", err)
		}
		rawURL = resolved
	}
	// Bare hostnames (no scheme) are rejected — the Python fix
	// prefixes "http://" before validating, but the Go side treats
	// the absence of a scheme as a programmer error so a canvas
	// author must be explicit.
	if _, err := url.Parse(rawURL); err != nil {
		// The error quotes parts of the URL, which can hold resolved variables.
		return nil, errors.New("Invoke: url is not valid")
	}

	// Step 1: SSRF guard for the target URL. The validated
	// hostname + resolved IP are reused for DNS pinning.
	host, pinnedIP, err := validateInvokeURL(rawURL)
	if err != nil {
		return invokeSSRFError("url", rawURL, err), nil
	}

	// Step 2: SSRF guard for the proxy URL (if configured).
	// Mirrors the Python assert_url_is_safe(proxy_url) check.
	var (
		proxyURL *url.URL
		proxyIP  string
	)
	proxyStr, _ := inputs["proxy"].(string)
	if proxyStr != "" {
		proxyStr = strings.TrimSpace(proxyStr)
		// Fail-closed target check.
		//
		// When a proxy is configured, Go dials the proxy host and then
		// forwards the request URL — including the target hostname —
		// through the proxy. Go does NOT dial the target itself, so
		// our pinned-IP DialContext only protects the proxy→us hop.
		// The proxy performs its own DNS resolution for the target
		// hostname at connect time, which re-opens the
		// SSRF/DNS-rebinding window the SSRF guard just closed.
		//
		// The safe fix is to refuse hostname targets in proxy mode:
		// a literal-IP target cannot rebind (there is nothing to
		// resolve), so the proxy either relays the IP as-is or
		// refuses — either way we have not given it a window to
		// mis-resolve. Hostname targets must be sent direct (no
		// proxy) so our PinnedHTTPClient can pin the dial.
		//
		// The Python reference accepts this trade-off for proxy mode
		// (it also has no way to constrain the proxy's resolution);
		// we make it explicit at the Invoke layer so a caller cannot
		// accidentally rely on the guard for a hostname+proxy combination.
		if net.ParseIP(host) == nil {
			return invokeSSRFError("url", rawURL,
				fmt.Errorf("Invoke: proxy mode requires a literal-IP target URL (hostnames are unsafe because the proxy re-resolves them)")), nil
		}
		proxyURL, err = url.Parse(proxyStr)
		if err != nil {
			// Parse errors include the raw URL, which may contain credentials.
			return invokeSSRFError("proxy", proxyStr, errors.New("invalid proxy URL")), nil
		}
		_, proxyIP, err = validateInvokeURL(proxyStr)
		if err != nil {
			return invokeSSRFError("proxy", proxyStr, err), nil
		}
	}

	timeout := defaultInvokeTimeout
	if v, ok := inputs["timeout"].(int); ok && v > 0 {
		timeout = time.Duration(v) * time.Second
	} else if v, ok := inputs["timeout"].(float64); ok && v > 0 {
		timeout = time.Duration(v) * time.Second
	}

	contentType, _ := inputs["content_type"].(string)
	if contentType == "" && (method == http.MethodPost || method == http.MethodPut) {
		contentType = defaultInvokeContentCT
	}

	// Form variables supply request fields unless an explicit body is configured.
	if _, explicit := inputs["body"]; !explicit {
		fields := map[string]any{}
		// fromRef records which fields were resolved through a
		// variable ref. Only ref-resolved values may carry
		// upstream JSON text that needs structural embedding;
		// a literal string stays a string even when its text
		// happens to parse as a JSON array.
		fromRef := map[string]bool{}
		// explicitString records rows declaring type "string": their
		// ref-resolved JSON-array text stays a string instead of
		// embedding structurally (the parameter-type contract).
		explicitString := map[string]bool{}
		variables, _ := inputs["variables"].([]any)
		for _, raw := range variables {
			variable, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			key, _ := variable["key"].(string)
			value := variable["value"]
			// Provenance follows the winning row: a later row
			// with the same key replaces both the value and its
			// provenance, so a literal that overwrites a
			// ref-resolved value stays a literal.
			ref, _ := variable["ref"].(string)
			fromRef[key] = ref != ""
			explicitString[key] = variable["type"] == "string"
			if ref != "" {
				// Presence-based resolution: an explicit input wins
				// (even an explicit null), then a value present in
				// canvas state (again, explicit null included), and
				// only a ref absent from both falls back to the
				// configured static value.
				if inputValue, found := inputs[ref]; found {
					value = inputValue
				} else if state, err := runtime.GetStateFromContext(ctx); err == nil && state != nil && invokeStateHasRef(state, ref) {
					value, err = state.GetVar(ref)
					if err != nil {
						return nil, fmt.Errorf("Invoke: variable %q: %w", key, err)
					}
				} else if _, hasStatic := variable["value"]; !hasStatic {
					return nil, fmt.Errorf("Invoke: cannot resolve variable %q", key)
				}
				// Otherwise value already holds the static fallback.
			}
			if variable["type"] == "object" {
				if text, ok := value.(string); ok {
					var object map[string]any
					if err := json.Unmarshal([]byte(text), &object); err != nil || object == nil {
						return nil, fmt.Errorf("Invoke: parameter %q must be a valid JSON object", key)
					}
					value = object
				}
				if object, ok := value.(map[string]any); !ok || object == nil {
					return nil, fmt.Errorf("Invoke: parameter %q must be a valid JSON object", key)
				}
			}
			fields[key] = value
		}
		if len(fields) > 0 {
			if method == http.MethodGet || method == http.MethodDelete {
				u, _ := url.Parse(rawURL)
				query := u.Query()
				for key, value := range fields {
					// Slice values expand to repeated parameters; the
					// first scalar replaces any pre-existing parameter
					// of the same name.
					for i, scalar := range invokeScalarStrings(value) {
						if i == 0 {
							query.Set(key, scalar)
						} else {
							query.Add(key, scalar)
						}
					}
				}
				u.RawQuery = query.Encode()
				rawURL = u.String()
			} else if strings.EqualFold(strings.TrimSpace(invokeStringParam(inputs["datatype"])), "form") {
				// datatype "form": variables travel as an
				// application/x-www-form-urlencoded body, slice
				// values as repeated fields.
				form := url.Values{}
				for key, value := range fields {
					for _, scalar := range invokeScalarStrings(value) {
						form.Add(key, scalar)
					}
				}
				inputs["body"] = form.Encode()
				// An empty configured Content-Type is unspecified,
				// not an override: the JSON default selected above
				// must not ride on a form-encoded body.
				if strings.TrimSpace(invokeStringParam(inputs["content_type"])) == "" {
					contentType = "application/x-www-form-urlencoded"
				}
			} else {
				// JSON body: structured values keep their types
				// instead of being stringified into opaque strings.
				payload := make(map[string]any, len(fields))
				for key, value := range fields {
					if fromRef[key] && !explicitString[key] {
						payload[key] = invokeJSONValue(value)
					} else {
						payload[key] = value
					}
				}
				encoded, err := json.Marshal(payload)
				if err != nil {
					return nil, fmt.Errorf("Invoke: encode variables: %w", err)
				}
				inputs["body"] = string(encoded)
			}
		}
	}

	var body io.Reader
	if s, ok := inputs["body"].(string); ok != false && s != "" {
		body = bytes.NewReader([]byte(s))
	}

	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, fmt.Errorf("Invoke: build request: %w", withoutURL(err))
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("User-Agent", defaultInvokeUserAgent)
	headers, err := invokeHeaders(inputs["headers"])
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		if s, ok := v.(string); ok {
			req.Header.Set(k, s)
		}
	}

	// Step 3: build the client. When a proxy is configured, the
	// Go transport dials the proxy host using its own dialer,
	// which would re-resolve the proxy hostname at connect time
	// and re-open the rebinding window the SSRF guard just
	// closed. We pin the proxy dial by wrapping a custom
	// DialContext that intercepts the proxy-host dial and
	// replaces the target with the validated proxy IP. The
	// underlying TCP connection thus goes to the IP we
	// validated, even if a subsequent DNS lookup returns a
	// different answer (TOCTOU). The validated IP is captured
	// from the proxy SSRF check above (proxyIP).
	var client *http.Client
	if proxyURL != nil {
		pinnedProxyDialer := &net.Dialer{
			Timeout:   timeout,
			KeepAlive: 30 * time.Second,
		}
		client = &http.Client{
			Timeout: timeout,
			Transport: otelhttp.NewTransport(&http.Transport{
				Proxy: http.ProxyURL(proxyURL),
				DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
					// When the transport dials the proxy, addr is
					// "<proxy_host>:<proxy_port>". Replace the
					// host with the validated IP while
					// keeping the original port. Any other dial
					// (e.g. a redirect hop the no-redirect policy
					// would have blocked) falls through to the
					// default dialer.
					host, port, splitErr := net.SplitHostPort(addr)
					if splitErr != nil || host != proxyURL.Hostname() || proxyIP == "" {
						return pinnedProxyDialer.DialContext(ctx, network, addr)
					}
					return pinnedProxyDialer.DialContext(ctx, network, net.JoinHostPort(proxyIP, port))
				},
				TLSHandshakeTimeout:   timeout,
				ResponseHeaderTimeout: timeout,
				ExpectContinueTimeout: 1 * time.Second,
				ForceAttemptHTTP2:     false,
			}),
			CheckRedirect: noRedirects,
		}
	} else {
		// Direct path: pin to the validated IP, disable
		// redirects, and apply the OTel transport. PinnedHTTPClient
		// sets its own timeout; we re-wrap with otelhttp so the
		// request gets a child span + W3C traceparent injected.
		pinned := utility.PinnedHTTPClient(host, pinnedIP, timeout)
		pinned.Transport = otelhttp.NewTransport(pinned.Transport)
		pinned.CheckRedirect = noRedirects
		client = pinned
	}
	// a generic HTTP client node in the canvas DSL — operators wire it
	// to arbitrary endpoints. SSRF surface is limited to operators
	// (not end users), and outbound traffic is rate-limited by the
	// client timeout + maxInvokeResponseBody cap above.
	// codeql[go/request-forgery] Intentional: the Invoke component is
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Invoke: request to %s: %w", sanitizeLogURL(rawURL), withoutURL(err))
	}
	defer resp.Body.Close()

	// Cap the response body to keep a hostile server from streaming
	// infinite bytes into memory. Reading one byte past the cap
	// distinguishes "exactly at the limit" from "too large", so an
	// oversized body is reported instead of silently cut: a truncated
	// body is indistinguishable from a complete one to every
	// downstream canvas step, which is the same reason the agent
	// tools reject an oversized HTTP response rather than return it.
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxInvokeResponseBody+1))
	if err != nil {
		return nil, fmt.Errorf("Invoke: read body: %w", err)
	}
	if len(bodyBytes) > maxInvokeResponseBody {
		return nil, fmt.Errorf("Invoke: response too large (over %d bytes)", maxInvokeResponseBody)
	}

	bodyStr := string(bodyBytes)
	if resp.StatusCode >= http.StatusBadRequest {
		return map[string]any{"result": bodyStr}, fmt.Errorf("Invoke: HTTP %d: %s", resp.StatusCode, bodyStr)
	}

	// Clean HTML from response body when clean_html input is set.
	if cleanHTML, _ := inputs["clean_html"].(bool); cleanHTML {
		bodyStr = stripHTMLTags(bodyStr)
	}

	return map[string]any{
		"result": bodyStr,
	}, nil
}

// resolveInvokeURL substitutes the variable references in a configured URL.
func resolveInvokeURL(ctx context.Context, rawURL string) (string, error) {
	refs := runtime.VarRefPattern.FindAllStringIndex(rawURL, -1)
	if len(refs) == 0 {
		return rawURL, nil
	}
	state, err := runtime.GetStateFromContext(ctx)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	end := 0
	for _, ref := range refs {
		value, err := runtime.ResolveTemplate(rawURL[ref[0]:ref[1]], state)
		if err != nil {
			return "", err
		}
		out.WriteString(rawURL[end:ref[0]])
		out.WriteString(escapeURLValue(value, endsInQueryValue(out.String())))
		end = ref[1]
	}
	out.WriteString(rawURL[end:])
	return out.String(), nil
}

// endsInQueryValue reports whether text appended to the URL prefix would belong
// to the value of a query parameter, as in "/search?q=".
func endsInQueryValue(prefix string) bool {
	_, query, found := strings.Cut(prefix, "?")
	return found && strings.Contains(query[strings.LastIndexByte(query, '&')+1:], "=")
}

// escapeURLValue percent-encodes the bytes that may not appear in a URL.
// Delimiters are kept, so a variable can supply a base URL or a path, except
// for "&", "#" and ";" in a query value, which would end it, and "+", which
// servers read as a space there. Existing %XX escapes are kept as well.
func escapeURLValue(value string, inQueryValue bool) string {
	var out strings.Builder
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case inQueryValue && strings.IndexByte("&#;+", c) >= 0:
			fmt.Fprintf(&out, "%%%02X", c)
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			strings.IndexByte("-._~:/?#[]@!$&'()*+,;=", c) >= 0:
			out.WriteByte(c)
		case c == '%' && i+2 < len(value) && isHexDigit(value[i+1]) && isHexDigit(value[i+2]):
			out.WriteByte(c)
		default:
			fmt.Fprintf(&out, "%%%02X", c)
		}
	}
	return out.String()
}

func isHexDigit(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// GetInputForm returns the variables an Invoke node accepts from the
// surrounding canvas: the references in its URL and its variables. The HTTP
// method, headers, and timeout are node configuration.
func (i *InvokeComponent) GetInputForm() map[string]any {
	form := make(map[string]any)
	for ref, element := range getInputElementsFromText(stringParam(i.params["url"])) {
		form[ref] = map[string]any{"type": "line", "name": element["name"]}
	}
	variables, _ := i.params["variables"].([]any)
	for _, raw := range variables {
		variable, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		ref := strings.TrimSpace(stringParam(variable["ref"]))
		if ref == "" {
			continue
		}
		name := strings.TrimSpace(stringParam(variable["key"]))
		if name == "" {
			name = ref
		}
		form[ref] = map[string]any{"type": "line", "name": name}
	}
	return form
}

func (i *InvokeComponent) mergeInputs(inputs map[string]any) map[string]any {
	merged := cloneInvokeParams(i.params)
	for key, value := range inputs {
		if _, configured := merged[key]; !configured {
			merged[key] = value
		}
	}
	return merged
}

func cloneInvokeParams(params map[string]any) map[string]any {
	if params == nil {
		return map[string]any{}
	}
	return maps.Clone(params)
}

func invokeHeaders(raw any) (map[string]any, error) {
	if raw == nil {
		return nil, nil
	}
	if headers, ok := raw.(map[string]any); ok {
		return headers, nil
	}
	text, ok := raw.(string)
	if !ok {
		zap.L().Warn("Invoke headers ignored: unsupported type", zap.String("type", fmt.Sprintf("%T", raw)))
		return nil, nil
	}
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	var decoded any
	if err := json.Unmarshal([]byte(text), &decoded); err != nil {
		zap.L().Warn("Invoke headers ignored: invalid JSON", zap.Error(err))
		return nil, nil
	}
	headers, ok := decoded.(map[string]any)
	if !ok {
		zap.L().Warn("Invoke headers ignored: decoded type", zap.String("type", fmt.Sprintf("%T", decoded)))
		return nil, nil
	}
	return headers, nil
}

func validateInvokeURL(rawURL string) (hostname, resolvedIP string, err error) {
	if !common.AllowConfiguredPrivateHost() {
		return common.AssertURLSafe(rawURL)
	}
	if err := common.AssertURLSchemeSafe(rawURL); err != nil {
		return "", "", err
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", "", err
	}
	hostname = parsed.Hostname()
	resolvedIP, err = common.ResolveHostPin(hostname)
	return hostname, resolvedIP, err
}

// invokeSSRFError builds the _ERROR output the canvas uses to route
// around a refused URL. We mirror the Python message verbatim
// ("URL not valid") so downstream consumers that key on the string
// keep working after the port.
func invokeSSRFError(kind, raw string, err error) map[string]any {
	zap.L().Warn("Invoke SSRF guard blocked request",
		zap.String("kind", kind),
		zap.String("url", sanitizeLogURL(raw)),
		zap.Error(err),
	)
	return map[string]any{
		"_ERROR": "URL not valid",
		"result": nil,
	}
}

// noRedirects is the http.Client.CheckRedirect value that matches
// the python requests `allow_redirects=False` semantics — a 30x is
// returned to the caller as a normal response (with the Location
// header) instead of being followed. Without this, a 302 to a
// private host would silently bypass the SSRF guard above.
func noRedirects(_ *http.Request, _ []*http.Request) error {
	return http.ErrUseLastResponse
}

// withoutURL removes the URL that net/url and net/http add to their errors,
// because it can hold resolved variables such as an API key.
func withoutURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}

// sanitizeLogURL redacts the path / query from a URL so error logs
// don't echo operator-configured tokens (e.g. an API key passed as
// a path component).
func sanitizeLogURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "<invalid-url>"
	}
	return u.Scheme + "://" + u.Host
}

// Stream is a synchronous facade over Invoke. Real streaming
// (chunked transfer as it arrives) is a future enhancement.
func (i *InvokeComponent) Stream(ctx context.Context, db *gorm.DB, inputs map[string]any) (<-chan map[string]any, error) {
	out, err := i.Invoke(ctx, db, inputs)
	if err != nil {
		return nil, err
	}
	ch := make(chan map[string]any, 1)
	ch <- out
	close(ch)
	return ch, nil
}

// invokeStateHasRef reports whether ref is present in canvas state,
// distinguishing an explicitly stored null from an absent ref (GetVar
// returns (nil, nil) for both). It mirrors getVarLocked's ref forms:
// cpn_id@param[.path], sys.x[.path], env.x[.path], and the item/index
// iteration aliases. Unrecognized forms report present so GetVar
// surfaces its invalid-reference error.
func invokeStateHasRef(state *runtime.CanvasState, ref string) bool {
	sys, env, globals := state.SnapshotNamespaces()
	switch {
	case ref == "item":
		_, ok := globals["__item__"]
		return ok
	case ref == "index":
		_, ok := globals["__index__"]
		return ok
	case strings.HasPrefix(ref, "sys."):
		return invokePathPresent(sys, strings.TrimPrefix(ref, "sys."))
	case strings.HasPrefix(ref, "env."):
		return invokePathPresent(env, strings.TrimPrefix(ref, "env."))
	case strings.Contains(ref, "@"):
		idx := strings.Index(ref, "@")
		outputs, ok := state.Snapshot()[ref[:idx]]
		if !ok {
			return false
		}
		return invokePathPresent(outputs, ref[idx+1:])
	default:
		return true
	}
}

// invokePathPresent walks a dot-path with the same intermediate-type
// rules as the runtime's dotTraverse (maps by key, JSON text parsed,
// lists by index), reporting presence rather than the value so an
// explicit null at the leaf counts as present.
func invokePathPresent(root any, path string) bool {
	if path == "" {
		return true
	}
	cur := root
	for _, part := range strings.Split(path, ".") {
		switch v := cur.(type) {
		case map[string]any:
			next, ok := v[part]
			if !ok {
				return false
			}
			cur = next
		case string:
			var parsed any
			if err := json.Unmarshal([]byte(v), &parsed); err != nil {
				return false
			}
			// Re-walk this segment against the parsed value.
			if !invokePathPresent(parsed, part) {
				return false
			}
			// Recover the parsed child for the remaining segments.
			switch pv := parsed.(type) {
			case map[string]any:
				cur = pv[part]
			case []any:
				i, _ := strconv.Atoi(part)
				cur = pv[i]
			default:
				return false
			}
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(v) {
				return false
			}
			cur = v[i]
		case []map[string]any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(v) {
				return false
			}
			cur = v[i]
		default:
			return false
		}
	}
	return true
}

// invokeStringParam reads a string input, returning "" for absent or
// non-string values.
func invokeStringParam(value any) string {
	s, _ := value.(string)
	return s
}

// invokeJSONValue preserves structured values in a JSON variable body: a
// string holding a JSON array is embedded as that array, since variables
// have no array type channel and JSON text is how array outputs arrive.
// Callers pass only ref-resolved values here, so a literal string that
// happens to parse as a JSON array is never rewritten. JSON objects stay
// strings unless the variable declares type "object" (handled during
// variable resolution), and plain strings (including numeric-looking
// ones) stay strings.
func invokeJSONValue(value any) any {
	s, ok := value.(string)
	if !ok {
		return value
	}
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return s
	}
	var decoded any
	if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
		return s
	}
	if _, isArray := decoded.([]any); isArray {
		// Embed the validated text verbatim: decoding into any
		// would route numbers through float64 and rewrite
		// large integers (9007199254740993 -> ...992).
		return json.RawMessage(trimmed)
	}
	return s
}

// invokeScalarStrings flattens a variable value into the scalar strings
// used for URL query parameters and form fields. Slice values expand to
// repeated parameters; nil becomes one empty value so an explicit null
// stays present instead of rendering as "<nil>".
func invokeScalarStrings(value any) []string {
	switch v := value.(type) {
	case nil:
		return []string{""}
	case string:
		return []string{v}
	case []string:
		out := make([]string, 0, len(v))
		return append(out, v...)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			out = append(out, invokeScalarStrings(item)...)
		}
		return out
	default:
		if encoded, err := json.Marshal(v); err == nil {
			return []string{string(encoded)}
		}
		return []string{fmt.Sprintf("%v", v)}
	}
}

// Inputs returns the public parameter surface.
func (i *InvokeComponent) Inputs() map[string]string {
	return map[string]string{
		"method":       "HTTP method: GET, POST, PUT, or DELETE (case-insensitive).",
		"url":          "Target URL; {...} variable references are resolved before the request.",
		"headers":      "Optional map of string headers.",
		"body":         "Optional request body (string).",
		"timeout":      "Per-request timeout in seconds; default 30.",
		"proxy":        "Optional proxy URL (e.g. http://host:3128).",
		"content_type": "Optional Content-Type; default 'application/json' for POST/PUT.",
		"clean_html":   "When true, strip HTML tags from the response body.",
		"datatype":     "Expected response datatype: 'json' (default), 'text', or 'html'. Also selects the POST/PUT variable-body encoding when no raw body is set: 'form' sends variables as 'application/x-www-form-urlencoded', anything else sends them as a JSON object.",
		"variables":    "Optional template variables: sent as URL query parameters for GET/DELETE, or as a JSON/form request body for POST/PUT (a raw body takes precedence).",
	}
}

// Outputs returns the response surface.
func (i *InvokeComponent) Outputs() map[string]string {
	return map[string]string{
		"result": "Response body as text.",
	}
}

// stripHTMLTags removes HTML tags from the input string. This is a
// best-effort implementation — it uses a simple regexp to remove
// everything between < and >. It is NOT a full HTML sanitizer and
// should only be used for cleaning up response text for consumption
// by downstream LLM nodes.
func stripHTMLTags(s string) string {
	// Simple regexp-based approach: remove everything between < and >
	re := strings.NewReplacer(
		"<script", "\n<script",
		"</script>", "</script>\n",
		"<style", "\n<style",
		"</style>", "</style>\n",
	)
	s = re.Replace(s)
	for {
		start := strings.Index(s, "<")
		if start == -1 {
			break
		}
		end := strings.Index(s[start:], ">")
		if end == -1 {
			break
		}
		s = s[:start] + s[start+end+1:]
	}
	// Collapse multiple newlines
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(s)
}

// netHTTPImports is a no-op reference to keep `net` in the import set
// for go vet's unused-import check while the production code path
// doesn't otherwise need the net package (only used by the optional
// proxy path via http.ProxyURL).
var _ = net.IPv4len

func init() {
	Register(componentNameInvoke, NewInvokeComponent)
}
