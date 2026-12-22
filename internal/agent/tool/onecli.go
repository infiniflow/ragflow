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

package tool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

const onecliToolName = "onecli_request"

const onecliToolDescription = `Send one HTTPS request to an API through the OneCLI gateway, which adds the credential from the user's vault. Use it to call an API that needs a key the agent does not hold.
   - Never add an Authorization header or an API key yourself.
   - Only hosts of the services this agent session was given work. Any other host is refused, and the answer says how a person can add it.
   - The answer carries the HTTP status and the response body.`

// OneCLIDefaultAPIURL is the OneCLI Cloud API. A self-hosted OneCLI sets the
// node's api_url instead.
const OneCLIDefaultAPIURL = "https://api.onecli.sh"

const onecliSessionPath = "/v2/agent-sessions/me"

// onecliServiceIDHeader names the service to use when several of the
// session's services serve the same host.
const onecliServiceIDHeader = "x-onecli-service-id"

const onecliTokenPrefix = "oc_agent_"

// The response body is handed to the model, so it is capped well below the
// search tools' limits.
const onecliMaxResponseBytes = 100_000

const onecliMaxRequestBytes = 1 << 20

const onecliMaxSessionReplyBytes = 64 << 10

const onecliRedacted = "[redacted]"

var onecliMethods = []string{
	http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead,
}

// onecliRefusedHeaders are the headers a caller may not set: the gateway owns
// the credential, and the route owns where the request goes.
var onecliRefusedHeaders = []string{
	"authorization", "proxy-authorization", "cookie", "host", "content-length", onecliServiceIDHeader,
}

// onecliGatewayErrors are the codes of an error body the gateway writes
// itself, as opposed to the upstream API's own error.
var onecliGatewayErrors = map[string]struct{}{
	"multiple_services": {}, "service_not_found": {}, "service_host_mismatch": {},
	"service_needs_reconnect": {}, "not_in_session": {}, "permission_not_set": {},
	"permission_never": {}, "no_service": {}, "credential_unavailable": {},
	"github_org_access_required": {}, "cleartext_refused": {}, "blocked_by_policy": {},
	"blocked_by_default_policy": {}, "method_override_refused": {}, "rate_limited": {},
	"manual_approval_denied": {}, "approval_no_longer_valid": {}, "gateway_restarting": {},
	"approval_store_unavailable": {}, "destination_not_allowed": {}, "destination_lookup_timeout": {},
	"upstream_unreachable": {}, "upstream_timeout": {}, "resolution_failed": {}, "bad_gateway": {},
	"commit_trailer_failed": {}, "invalid_proxy_target": {}, "proxy_not_served": {}, "use_tls": {},
	"unauthenticated": {}, "session_over": {}, "session_paused": {}, "throttled": {},
	"credits_exhausted": {}, "app_unavailable": {}, "resource_access_denied": {},
}

var (
	onecliTokenPattern       = regexp.MustCompile(`^oc_agent_[A-Za-z0-9_-]+$`)
	onecliAnyTokenPattern    = regexp.MustCompile(`oc_[a-z]+_[A-Za-z0-9_-]{20,}`)
	onecliGatewayAddrPattern = regexp.MustCompile(`^[A-Za-z0-9.-]+:[0-9]{1,5}$`)
	onecliHeaderNamePattern  = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
	onecliServiceIDPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
)

// onecliArgs is the JSON shape the model sends into InvokableRun and the
// source of the model-visible schema. The session token is node configuration
// and is not part of it. Headers is declared as text, since some model
// providers reject an object argument that lists no properties; an object is
// accepted all the same.
type onecliArgs struct {
	Method    string `json:"method,omitempty" doc:"HTTP method. Defaults to GET." enum:"GET,POST,PUT,PATCH,DELETE,HEAD"`
	URL       string `json:"url" doc:"Full address of the API call, starting with https://, with any query string." required:"true"`
	Headers   any    `json:"headers,omitempty" doc:"Extra request headers as the text of a JSON object, for example {\"Accept\": \"application/json\"}. Never include Authorization or an API key." type:"string"`
	Body      string `json:"body,omitempty" doc:"Request body as text, for example a JSON document. Sent as application/json unless headers set Content-Type."`
	ServiceID string `json:"service_id,omitempty" doc:"Id of the service to use. Set it only after an answer with the error multiple_services, to one of the ids that answer lists."`
}

type onecliEnvelope struct {
	Status    int    `json:"status,omitempty"`
	Location  string `json:"location,omitempty"`
	Body      string `json:"body"`
	Truncated bool   `json:"truncated,omitempty"`
	Error     string `json:"_ERROR,omitempty"`
}

// OneCLITool sends a request through a OneCLI gateway, which injects the
// credential of the matching vault service. The node holds an agent session's
// token and no API key: the token is sent to the OneCLI API and gateway only,
// stays outside the model's argument schema, and is removed from answers.
type OneCLITool struct {
	helper *HTTPHelper
	token  string
	apiURL string
	// resolve validates a URL against the SSRF guard and returns the IP to
	// dial. It is a field so tests can point the tool at httptest servers;
	// production always uses ResolveAndValidate.
	resolve func(rawURL string) (string, net.IP, error)
}

// NewOneCLITool returns a OneCLITool for the given session token. A blank
// apiURL means OneCLI Cloud.
func NewOneCLITool(token, apiURL string) *OneCLITool {
	return newOneCLITool(nil, token, apiURL, nil)
}

func newOneCLITool(h *HTTPHelper, token, apiURL string, resolve func(string) (string, net.IP, error)) *OneCLITool {
	if h == nil {
		h = NewHTTPHelper()
	}
	if resolve == nil {
		resolve = ResolveAndValidate
	}
	apiURL = strings.TrimRight(strings.TrimSpace(apiURL), "/")
	if apiURL == "" {
		apiURL = OneCLIDefaultAPIURL
	}
	return &OneCLITool{helper: h, token: strings.TrimSpace(token), apiURL: apiURL, resolve: resolve}
}

// Info returns the tool's metadata for the chat model.
func (o *OneCLITool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return BuildToolInfo(onecliToolName, onecliToolDescription, onecliArgs{})
}

// InvokableRun sends one request through the gateway.
//
// Recoverable errors (bad arguments, a session that no longer works, a gateway
// refusal, network failures) are returned as a JSON envelope with an _ERROR
// field and a nil Go error, so the ReAct agent feeds them back to the model
// instead of failing the run. An HTTP error status from the API itself is an
// answer, not an error: it comes back as status and body.
func (o *OneCLITool) InvokableRun(ctx context.Context, argsJSON string, _ ...tool.Option) (string, error) {
	var args onecliArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return onecliErrJSON(fmt.Errorf("onecli: parse arguments: %w", err)), nil
	}
	if o.token == "" {
		return onecliErrJSON(errors.New("onecli: a session token is required; set it on the node")), nil
	}
	if !onecliTokenPattern.MatchString(o.token) {
		// Checked before any request is built, so nothing that is not an agent
		// session's token is ever sent to the OneCLI API.
		return onecliErrJSON(errors.New("onecli: the node's token is not an agent session token; it starts with " + onecliTokenPrefix)), nil
	}

	method := strings.ToUpper(strings.TrimSpace(args.Method))
	if method == "" {
		method = http.MethodGet
	}
	if !slices.Contains(onecliMethods, method) {
		return onecliErrJSON(fmt.Errorf("onecli: method must be one of %s", strings.Join(onecliMethods, ", "))), nil
	}
	upstream, rest, err := onecliTarget(args.URL)
	if err != nil {
		return onecliErrJSON(err), nil
	}
	headers, err := onecliHeaders(args.Headers)
	if err != nil {
		return onecliErrJSON(err), nil
	}
	if len(args.Body) > onecliMaxRequestBytes {
		return onecliErrJSON(fmt.Errorf("onecli: body exceeds %d bytes", onecliMaxRequestBytes)), nil
	}
	if serviceID := strings.TrimSpace(args.ServiceID); serviceID != "" {
		if !onecliServiceIDPattern.MatchString(serviceID) {
			return onecliErrJSON(errors.New("onecli: service_id is not a service id")), nil
		}
		headers[onecliServiceIDHeader] = serviceID
	}
	if args.Body != "" && !onecliHasHeader(headers, "Content-Type") {
		headers["Content-Type"] = "application/json"
	}
	headers["Authorization"] = "Bearer " + o.token

	base, err := o.gatewayBase(ctx)
	if err != nil {
		return onecliErrJSON(err), nil
	}
	resp, err := o.send(ctx, method, base+"/r/"+upstream+rest, args.Body, headers)
	if err != nil {
		return onecliErrJSON(onecliTransportError("the OneCLI gateway", err)), nil
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, onecliMaxResponseBytes+1))
	if err != nil {
		return onecliErrJSON(errors.New("onecli: could not read the response; the agent session may have ended or been paused")), nil
	}
	truncated := len(raw) > onecliMaxResponseBytes
	if truncated {
		raw = raw[:onecliMaxResponseBytes]
	}
	env := onecliEnvelope{
		Status:    resp.StatusCode,
		Body:      o.redact(onecliBodyText(raw, resp.Header.Get("Content-Type"))),
		Truncated: truncated,
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		// Redirects are not followed; the model decides whether to call the
		// new address. The gateway rewrites a redirect to its own route, so
		// turn that back into the API's address.
		location := resp.Header.Get("Location")
		if upstreamLocation, ok := strings.CutPrefix(location, base+"/r/"); ok {
			location = "https://" + upstreamLocation
		}
		env.Location = o.redact(location)
	}
	if refusal := onecliRefusal(resp.StatusCode, raw); refusal != "" {
		// The body stays: a multiple_services refusal lists the service ids
		// to choose from there, and an API error that happens to look like a
		// refusal is still returned in full.
		env.Error = o.redact(refusal)
	}
	return onecliJSON(env), nil
}

// gatewayBase asks the OneCLI API which gateway serves this session, and
// returns that gateway's base URL. The same call tells a session that has
// ended from one that is paused.
func (o *OneCLITool) gatewayBase(ctx context.Context) (string, error) {
	resp, err := o.send(ctx, http.MethodGet, o.apiURL+onecliSessionPath, "", map[string]string{
		"Authorization": "Bearer " + o.token,
		"Accept":        "application/json",
	})
	if err != nil {
		return "", onecliTransportError("the OneCLI API", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, onecliMaxSessionReplyBytes))
	if err != nil {
		return "", errors.New("onecli: could not read the OneCLI API's answer; retry")
	}
	if resp.StatusCode != http.StatusOK {
		return "", onecliSessionError(resp.StatusCode, raw)
	}
	var session struct {
		Gateway struct {
			Address string `json:"address"`
			Scheme  string `json:"scheme"`
		} `json:"gateway"`
	}
	if err := json.Unmarshal(raw, &session); err != nil || !onecliGatewayAddrPattern.MatchString(session.Gateway.Address) {
		return "", errors.New("onecli: the OneCLI API's answer named no gateway; check the node's API address")
	}
	scheme, standardPort := "http", ":80"
	if session.Gateway.Scheme == "https" {
		scheme, standardPort = "https", ":443"
	}
	return scheme + "://" + strings.TrimSuffix(session.Gateway.Address, standardPort), nil
}

// errOnecliCleartext marks a request that would send the session token over
// plain http to a public address.
var errOnecliCleartext = errors.New("onecli: cleartext to a public address")

// send performs one request to OneCLI. The URL passes the SSRF guard and the
// connection is pinned to the validated IP. Redirects are never followed, so
// the session token cannot be forwarded to another host, and nothing is
// retried: a write is sent at most once.
func (o *OneCLITool) send(ctx context.Context, method, rawURL, body string, headers map[string]string) (*http.Response, error) {
	_, pinnedIP, err := o.resolve(rawURL)
	if err != nil {
		return nil, err
	}
	// Plain http would carry the session token in cleartext, so it is allowed
	// only toward a non-public address (a self-hosted OneCLI, which the SSRF
	// guard admits only with ALLOW_ANY_HOST). The check uses the pinned IP,
	// the address that is actually dialed.
	if !strings.HasPrefix(strings.ToLower(rawURL), "https://") && !isNonGlobalIP(pinnedIP) {
		return nil, errOnecliCleartext
	}
	client := o.helper.pinnedClient(pinnedIP)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, method, rawURL, bytes.NewReader([]byte(body)))
	if err != nil {
		return nil, err
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	return client.Do(req)
}

// redact removes the session token, and anything shaped like a OneCLI token,
// from text on its way to the model.
func (o *OneCLITool) redact(text string) string {
	if o.token != "" {
		text = strings.ReplaceAll(text, o.token, onecliRedacted)
	}
	return onecliAnyTokenPattern.ReplaceAllString(text, onecliRedacted)
}

// onecliTarget splits the API's address into the host for the gateway route
// and the rest of the address. Only https addresses without user info are
// accepted.
func onecliTarget(rawURL string) (upstream, rest string, err error) {
	u, perr := url.Parse(strings.TrimSpace(rawURL))
	if perr != nil || u.Scheme != "https" {
		return "", "", errors.New("onecli: url must start with https://")
	}
	if u.Hostname() == "" || u.User != nil {
		return "", "", errors.New("onecli: url must name a host and carry no user name or password")
	}
	upstream = strings.ToLower(u.Hostname())
	if strings.ContainsAny(upstream, ":/@") {
		return "", "", errors.New("onecli: url must name a host by its DNS name")
	}
	if port := u.Port(); port != "" && port != "443" {
		upstream += ":" + port
	}
	rest = u.EscapedPath()
	if rest == "" {
		rest = "/"
	}
	if u.RawQuery != "" {
		rest += "?" + u.RawQuery
	}
	return upstream, rest, nil
}

// onecliHeaders reads the model's headers, given as a JSON object or as the
// text of one. The credential is never the caller's to set.
func onecliHeaders(value any) (map[string]string, error) {
	headers := map[string]string{}
	var given map[string]any
	switch v := value.(type) {
	case nil:
		return headers, nil
	case map[string]any:
		given = v
	case string:
		if strings.TrimSpace(v) == "" {
			return headers, nil
		}
		if err := json.Unmarshal([]byte(v), &given); err != nil {
			return nil, errors.New(`onecli: headers must be a JSON object, for example {"Accept": "application/json"}`)
		}
	default:
		return nil, errors.New(`onecli: headers must be a JSON object, for example {"Accept": "application/json"}`)
	}
	for name, raw := range given {
		name = strings.TrimSpace(name)
		var text string
		switch v := raw.(type) {
		case string:
			text = v
		case float64:
			text = fmt.Sprint(v)
		default:
			return nil, errors.New("onecli: each header needs a text value")
		}
		if !onecliHeaderNamePattern.MatchString(name) {
			return nil, errors.New("onecli: a header name contains characters that are not allowed")
		}
		if slices.Contains(onecliRefusedHeaders, strings.ToLower(name)) {
			return nil, fmt.Errorf("onecli: do not set the %s header; the gateway adds the credential itself", name)
		}
		if strings.ContainsFunc(text, func(r rune) bool { return (r < 0x20 && r != '\t') || r == 0x7f }) {
			return nil, errors.New("onecli: a header value contains control characters")
		}
		headers[name] = text
	}
	return headers, nil
}

func onecliHasHeader(headers map[string]string, name string) bool {
	for key := range headers {
		if strings.EqualFold(key, name) {
			return true
		}
	}
	return false
}

// onecliBodyText renders the response body for the model. Binary data is
// described, not dumped.
func onecliBodyText(raw []byte, contentType string) string {
	contentType = strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	textual := strings.HasPrefix(contentType, "text/") || strings.Contains(contentType, "json") || strings.Contains(contentType, "xml")
	if !textual && bytes.IndexByte(raw, 0) >= 0 {
		if contentType == "" {
			contentType = "binary data"
		}
		return fmt.Sprintf("[%d bytes of %s not shown]", len(raw), contentType)
	}
	return strings.ToValidUTF8(string(raw), "\uFFFD")
}

// onecliRefusal returns a message when the answer is the gateway's own
// refusal, and "" when it is the API's answer. A gateway body always has a
// known error code and a message, so an API body that only shares a code name
// is not taken for one. The gateway sets no header that marks every refusal,
// so an API error with the same two fields cannot be told apart; the caller
// keeps the body for that reason.
func onecliRefusal(status int, raw []byte) string {
	if status < 400 {
		return ""
	}
	var body struct {
		Error   any `json:"error"`
		Message any `json:"message"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return ""
	}
	code, _ := body.Error.(string)
	message, _ := body.Message.(string)
	if _, known := onecliGatewayErrors[code]; !known || message == "" {
		return ""
	}
	switch code {
	case "session_over":
		return "onecli: the agent session has ended or expired; a person must start a new one and update the node's session token"
	case "session_paused":
		return "onecli: the agent session is paused; the same token works again once a person restores it in OneCLI"
	case "multiple_services":
		return "onecli: the gateway refused the call (multiple_services): more than one service of this agent session serves this request; call again with service_id set to the id of one of the services listed in body"
	}
	return fmt.Sprintf("onecli: the gateway refused the call (%s): %s", code, message)
}

// onecliSessionError turns a failed session lookup into a fixed message the
// model can act on. The API's own text is not echoed.
func onecliSessionError(status int, raw []byte) error {
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &body)
	switch {
	case body.Error.Code == "session_over":
		return errors.New("onecli: the agent session has ended or expired; a person must start a new one and update the node's session token")
	case body.Error.Code == "session_paused":
		return errors.New("onecli: the agent session is paused; the same token works again once a person restores it in OneCLI")
	case status == http.StatusUnauthorized:
		return errors.New("onecli: OneCLI did not accept the session token (401); check the node's token and API address")
	case status == http.StatusTooManyRequests:
		return errors.New("onecli: the OneCLI API returned 429 (rate limited); retry later")
	}
	return fmt.Errorf("onecli: the OneCLI API returned HTTP %d; check the node's API address", status)
}

// onecliTransportError maps a failed round trip to a fixed message that never
// includes the address or the transport error text.
func onecliTransportError(what string, err error) error {
	switch {
	case errors.Is(err, errOnecliCleartext):
		return fmt.Errorf("onecli: %s is at a public address without https, so the session token would be sent unencrypted; use an https:// address", what)
	case errors.Is(err, ErrSSRFBlocked):
		return fmt.Errorf("onecli: %s is at a private address, which is blocked; set ALLOW_ANY_HOST to reach a self-hosted OneCLI", what)
	case errors.Is(err, context.Canceled):
		return errors.New("onecli: the call was canceled")
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("onecli: %s gave no answer in time; retry", what)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("onecli: %s gave no answer in time; retry", what)
	}
	return fmt.Errorf("onecli: could not reach %s; check network access and the node's API address", what)
}

func onecliJSON(env onecliEnvelope) string {
	b, _ := json.Marshal(env)
	return string(b)
}

func onecliErrJSON(err error) string {
	return onecliJSON(onecliEnvelope{Error: err.Error()})
}
