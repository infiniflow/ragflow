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

package handler

// Webhook trigger handler — Go port of
// api/apps/restful_apis/agent_api.py:1563-2248
// (`/api/v1/agents/<agent_id>/webhook` and `/.../webhook/test`).
//
// Mirrors the python reference's 9-step flow:
//  1. Load canvas (IDOR-safe via loadCanvasForUser → LoadCanvasByID).
//  2. Reject DataFlow canvas category.
//  3. Parse DSL map.
//  4. Find Begin with mode=="Webhook"; capture webhook_cfg.
//  5. Validate request method against webhook_cfg.methods.
//  6. validateWebhookSecurity (max body size / IP whitelist / rate limit
//     / token / basic / jwt — strict fail-closed rate limit).
//  7. Parse request body (parseWebhookRequest).
//  8. Schema extract query/headers/body via extractBySchema.
//  9. Dispatch:
//     - execution_mode == "Immediately" → return configured status +
//       body_template synchronously; canvas runs detached in the
//       background. Trace events appended when isTest.
//     - else (streaming/aggregate) → block on canvas.run, aggregate
//       message content, return JSON.
//
// Notes on Python parity divergences:
//   - `cvs.dsl = json.loads(str(canvas)); UserCanvasService.update_by_id(...)`
//     post-run DSL writeback is NOT ported. The Go runner mutates an
//     in-memory copy, not the persisted row. UpdateAgent already persists
//     the editable DSL on the user-driven path.
//   - multipart/form-data uploads are rejected with HTTP 501
//     (ErrWebhookMultipartNotSupported) at parse time. The Python
//     upload path through canvas.get_files_async depends on
//     FileService.upload_info which is itself not in the Go port yet.
//     When FileService.upload_info lands, the 501 branch in Webhook
//     (line 162-185) becomes the dispatch entry point.
//   - content_types whitelist ENFORCES a hard reject (102 envelope)
//     when the request Content-Type does not match the configured
//     value. Mirrors python agent_api.py:1839-1842 (`raise
//     ValueError("Invalid Content-Type...")`).
//   - Webhook trace shape (webhook-trace-<id>-logs in Redis) matches
//     the python append_webhook_trace at agent_api.py:2073-2091 so the
//     eventual /webhook/logs poll PR can consume this writer
//     unchanged.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"ragflow/internal/agent/canvas"
	dslpkg "ragflow/internal/agent/dsl"
	"ragflow/internal/common"
	kvrocks "ragflow/internal/engine/kvrocks"
	"ragflow/internal/service"
	"ragflow/internal/utility"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	goredis "github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

// canvasLoader is the subset of service.AgentService the webhook handler
// needs. Defined as an interface so handler tests can inject a fake
// without standing up the full AgentService (DB DAOs, eino runner, etc).
//
// LoadCanvasByID returns the raw DAO/service error so the WEBHOOK
// handler can fold it into its own 102 envelope. We deliberately do NOT
// route through handler.mapAgentError here because that helper maps
// ErrUserCanvasNotFound to 103 "Make sure you have permission..." which
// is the chat/run contract — wrong for the webhook path.
type canvasLoader interface {
	LoadCanvasByID(ctx context.Context, canvasID string) (*entity.UserCanvas, error)
	RunAgentWithWebhook(ctx context.Context, canvasID string, payload map[string]any) (<-chan canvas.RunEvent, error)
}

type agentWebhookCredentialManager interface {
	Issue(ctx context.Context, canvas *entity.UserCanvas) (string, error)
	Resolve(ctx context.Context, canvasID, token string) (*entity.AgentWebhookCredential, error)
	Revoke(ctx context.Context, canvasID string) error
}

// Reasons carried in `data.reason` of a 102 envelope on the operator's test
// route. They name *which* gate refused the call so the panel can offer a fix
// instead of repeating the engine's sentence back at the operator.
//
// The public trigger never gets this field: `security_fail_closed` covers both
// the "no security block" and "auth_type none without allow_anonymous" branches,
// and letting an unauthenticated caller tell those apart is exactly the probe
// PR review round 5 closed (see errWebhookFailClosed).
const (
	webhookReasonBeginMissing     = "begin_missing"
	webhookReasonModeNotWebhook   = "begin_mode_not_webhook"
	webhookReasonFailClosed       = "security_fail_closed"
	webhookReasonSecurityRejected = "security_rejected"
	webhookReasonMethodNotAllowed = "method_not_allowed"
	webhookReasonContentType      = "content_type_mismatch"
	webhookReasonSchema           = "schema_invalid"
	webhookReasonResponse         = "response_invalid"
)

// respondWebhookRejected answers a refused webhook call with the 102 envelope.
//
// Production callers get the message alone; the operator's test route also gets
// `data.reason`, because that is the only place where knowing which gate fired
// is both safe and useful.
func respondWebhookRejected(c *gin.Context, isTest bool, reason, message string) {
	if !isTest {
		common.RespondError(c, common.CodeDataError, message)
		return
	}
	common.Respond(c, http.StatusOK, common.CodeDataError, map[string]any{"reason": reason}, message)
}

// Webhook handles the public credential-authenticated trigger and the
// authenticated test trigger mounted at:
//
//	/api/v1/agents/:canvas_id/webhook       (production trigger, webhook credential required)
//	/api/v1/agents/:canvas_id/webhook/test  (test trigger, with trace)
//
// The Python decorator stack at agent_api.py:1563 binds six methods to
// a single path. Gin has no Match() — the router registers each verb
// individually via registerAnyMethod (see internal/router/agent_routes.go).
func (h *AgentHandler) Webhook(c *gin.Context) {
	isTest := strings.HasSuffix(c.Request.URL.Path, "/webhook/test")
	if isTest {
		common.StartOperationLog(c, "request_agent_webhook_test")
		defer common.FinishOperationLog(c)
	}
	canvasID := c.Param("canvas_id")
	if h.loader == nil {
		jsonInternalError(c, errors.New("agent webhook: loader not configured"))
		return
	}
	ctx := c.Request.Context()
	if isTest {
	} else {
		// Production webhooks are mounted outside AuthMiddleware. External
		// callers authenticate with a per-user capability in the URL; RAGFlow
		// API keys and user JWTs are not accepted on this route.
		credential, err := h.webhookCredentialManager().Resolve(ctx, canvasID, c.Query("credential"))
		if err != nil {
			if errors.Is(err, service.ErrInvalidAgentWebhookCredential) {
				common.Respond(c, http.StatusUnauthorized, common.CodeUnauthorized, nil, "Invalid or revoked webhook credential.")
			} else {
				jsonInternalError(c, err)
			}
			return
		}
		ctx = permission.WithIdentity(ctx, credential.UserID, credential.TenantID)
		// The URL credential is transport authentication, not Agent input.
		query := c.Request.URL.Query()
		query.Del("credential")
		c.Request.URL.RawQuery = query.Encode()
	}
	startTs := time.Now()

	// 1. Load canvas. Webhook collapses missing-vs-foreign into a
	// single 102 "Canvas not found." (matches Python
	// api/apps/restful_apis/agent_api.py:1572 and the existing
	// GetAgentWebhookLogs envelope), so we DO NOT route through
	// handler.mapAgentError here.
	cv, err := h.loader.LoadCanvasByID(ctx, canvasID)
	if err != nil {
		if errors.Is(err, dao.ErrUserCanvasNotFound) || errors.Is(err, dao.ErrUserCanvasVersionNotFound) {
			common.RespondError(c, common.CodeDataError, "Canvas not found.")
			return
		}
		jsonInternalError(c, err)
		return
	}

	// 2. Reject DataFlow. DataFlow canvases are ingestion pipelines, not
	// interactive agents, and must not be triggered by an external webhook.
	// Mirrors Python agent_api.py:1786, which returns
	// "Dataflow can not be triggered by webhook." for the same case.
	if cv.CanvasCategory == "dataflow_canvas" {
		common.RespondError(c, common.CodeDataError, "Dataflow can not be triggered by webhook.")
		return
	}

	// 3. DSL map. cv.DSL is a typed entity.JSONMap (map[string]any
	// under the hood); we copy into a plain map[string]any so the
	// downstream helpers can mutate freely without aliasing surprises.
	dsl := map[string]any{}
	for k, v := range cv.DSL {
		dsl[k] = v
	}
	dsl = dslpkg.NormalizeForCanvas(dsl)

	// 4. Find Begin component with mode=="Webhook". The two ways this fails
	// (no Begin at all / a Begin that is in some other mode) answer the same
	// sentence to the caller, because both are "not configured" from outside;
	// the operator's own test route learns which one it is (see
	// respondWebhookRejected).
	webhookCfg, beginMode, beginFound := lookupWebhookBegin(dsl)
	if webhookCfg == nil {
		switch {
		case !beginFound:
			respondWebhookRejected(c, isTest, webhookReasonBeginMissing,
				"Webhook not configured for this agent.")
		case beginMode != "":
			respondWebhookRejected(c, isTest, webhookReasonModeNotWebhook,
				"Webhook not configured for this agent.")
		default:
			respondWebhookRejected(c, isTest, webhookReasonModeNotWebhook,
				"Webhook not configured for this agent.")
		}
		return
	}

	// 5. Method gate.
	if !methodAllowed(webhookCfg["methods"], c.Request.Method) {
		respondWebhookRejected(c, isTest, webhookReasonMethodNotAllowed,
			fmt.Sprintf("HTTP method '%s' not allowed for this webhook.", c.Request.Method))
		return
	}

	// 6. Security gate (strict; surfaces all errors as 102).
	securityCfg := stringMap(webhookCfg["security"])
	if err = validateWebhookSecurity(securityCfg, c, canvasID); err != nil {
		reason := webhookReasonSecurityRejected
		if errors.Is(err, errWebhookFailClosed) {
			// The two fail-closed branches keep sharing one reason on purpose:
			// telling "no security block" from "auth_type none without
			// allow_anonymous" is the distinction PR review round 5 removed.
			reason = webhookReasonFailClosed
		}
		respondWebhookRejected(c, isTest, reason, err.Error())
		return
	}

	// 6a. Body size DoS hardening (security review MEDIUM-1). The
	// security validator above checks the Content-Length header, but
	// that header is attacker-controllable. Wrap the actual stream
	// reader with http.MaxBytesReader so io.ReadAll inside
	// parseWebhookRequest is bounded by the same parsed limit.
	// Errors here surface as ErrWebhookContentTypeMismatch-shaped 102
	// so the operator sees the failure mode consistently with the
	// header check.
	if limit, perr := parseMaxBodySize(securityCfg); perr == nil && limit > 0 && c.Request.Body != nil {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	}

	// 7. Parse request body. Two error classes flow through here:
	//   - ErrWebhookMultipartNotSupported → HTTP 501 (file uploads
	//     depend on FileService.upload_info which is not yet ported).
	//   - ErrWebhookContentTypeMismatch → HTTP 102 (content-type
	//     whitelist, mirrors python agent_api.py:1839).
	//   - ErrWebhookInvalidJSON → HTTP 400 (the payload is not JSON; no
	//     schema edit can fix it, so it must not answer as a data error).
	// All three are typed so the dispatch envelope is unambiguous —
	// none of them falls through into schema validation.
	contentType, _ := webhookCfg["content_types"].(string)
	parsed, parseErr := parseWebhookRequest(contentType, c)
	if parseErr != nil {
		switch {
		case errors.Is(parseErr, ErrWebhookMultipartNotSupported):
			// 501 — multipart/form-data uploads are not yet
			// supported. Body is short so operators see exactly what
			// is missing.
			common.Respond(c, http.StatusNotImplemented, common.CodeNotImplemented, nil, parseErr.Error())
			return
		case errors.Is(parseErr, ErrWebhookInvalidJSON):
			// 400, not 102. The request is malformed, and no amount of schema
			// editing makes a broken JSON document valid — answering 102 here
			// sent operators to the schema panel for a decoding error.
			common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, parseErr.Error())
			return
		case errors.Is(parseErr, ErrWebhookInvalidMultipart):
			// 400 for the same reason: an unreadable multipart envelope is the
			// caller's malformed request, not a configuration the operator owns.
			common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, parseErr.Error())
			return
		case errors.Is(parseErr, ErrWebhookContentTypeMismatch):
			respondWebhookRejected(c, isTest, webhookReasonContentType, parseErr.Error())
			return
		default:
			respondWebhookRejected(c, isTest, webhookReasonContentType, parseErr.Error())
			return
		}
	}

	// 8. Schema extract query/headers/body.
	schema, _ := webhookCfg["schema"].(map[string]any)
	clean, schemaErr := applyWebhookSchema(parsed, schema)
	if schemaErr != nil {
		respondWebhookRejected(c, isTest, webhookReasonSchema, schemaErr.Error())
		return
	}

	// 9. Dispatch.
	mode, _ := webhookCfg["execution_mode"].(string)
	if mode == "" {
		mode = "Immediately"
	}
	if mode == "Immediately" {
		status, contentType, payload, perr := renderImmediatelyResponse(stringMap(webhookCfg["response"]))
		if perr != nil {
			respondWebhookRejected(c, isTest, webhookReasonResponse, perr.Error())
			return
		}
		// Detached background run — does NOT inherit c.Request.Context()
		// so a client disconnect does not cancel the canvas run.
		if isTest {
			common.FinishOperationLog(c)
		}
		go h.runWebhookDetached(ctx, cv, clean, isTest, startTs)
		c.Data(status, contentType, payload)
		return
	}
	// Streaming / blocking mode.
	if isTest {
		common.FinishOperationLog(c)
	}
	out := h.runWebhookSync(ctx, cv, clean, isTest, startTs)
	c.JSON(out.status, out.body)
}

// CreateWebhookCredential issues or rotates the authenticated user's
// capability for this Agent and returns the URL once.
func (h *AgentHandler) CreateWebhookCredential(c *gin.Context) {
	common.StartOperationLog(c, "create_agent_webhook_credential")
	defer common.FinishOperationLog(c)

	if h.loader == nil {
		jsonInternalError(c, errors.New("agent webhook: loader not configured"))
		return
	}
	canvasID := c.Param("canvas_id")
	ctx := c.Request.Context()
	canvas, err := h.loader.LoadCanvasByID(ctx, canvasID)
	if err != nil {
		responseCode, responseMessage := mapAgentError(err)
		common.RespondError(c, responseCode, responseMessage)
		return
	}
	credential, err := h.webhookCredentialManager().Issue(ctx, canvas)
	if err != nil {
		if errors.Is(err, permission.ErrPermissionDenied) || errors.Is(err, permission.ErrMembershipNotFound) || errors.Is(err, permission.ErrIdentityMismatch) {
			common.Respond(c, http.StatusForbidden, common.CodeForbidden, nil, "You do not have permission to create a webhook credential for this agent.")
			return
		}
		jsonInternalError(c, err)
		return
	}
	query := url.Values{"credential": []string{credential}}
	webhookPath := fmt.Sprintf("/api/v1/agents/%s/webhook?%s", url.PathEscape(canvasID), query.Encode())
	common.RespondSuccess(c, gin.H{
		"credential":  credential,
		"webhook_url": webhookPath,
	}, "success")
}

// RevokeWebhookCredential revokes only the authenticated user's capability
// for this Agent.
func (h *AgentHandler) RevokeWebhookCredential(c *gin.Context) {
	common.StartOperationLog(c, "revoke_agent_webhook_credential")
	defer common.FinishOperationLog(c)

	if err := h.webhookCredentialManager().Revoke(c.Request.Context(), c.Param("canvas_id")); err != nil {
		jsonInternalError(c, err)
		return
	}
	common.RespondSuccess(c, nil, "success")
}

func (h *AgentHandler) webhookCredentialManager() agentWebhookCredentialManager {
	if h.webhookCredentials != nil {
		return h.webhookCredentials
	}
	return service.NewAgentWebhookCredentialService(dao.DB)
}

// findWebhookBegin scans the DSL components map for a Begin component
// whose params.mode equals "Webhook". Returns the params map (the
// webhook_cfg) on success; nil otherwise. Mirrors agent_api.py:1584-1592.
func findWebhookBegin(dsl map[string]any) map[string]any {
	cfg, _, _ := lookupWebhookBegin(dsl)
	return cfg
}

// lookupWebhookBegin is findWebhookBegin plus the two facts the operator's test
// route needs to explain a refusal: whether a Begin component exists at all, and
// which mode it was in when `mode` was not "Webhook".
func lookupWebhookBegin(dsl map[string]any) (params map[string]any, mode string, found bool) {
	if dsl == nil {
		return nil, "", false
	}
	components, _ := dsl["components"].(map[string]any)
	if components == nil {
		return nil, "", false
	}
	for _, raw := range components {
		entry, _ := raw.(map[string]any)
		if entry == nil {
			continue
		}
		name, _ := entry["name"].(string)
		params, _ := entry["params"].(map[string]any)
		if obj, ok := entry["obj"].(map[string]any); ok {
			if nestedName, _ := obj["component_name"].(string); nestedName != "" {
				name = nestedName
			}
			if nestedParams, ok := obj["params"].(map[string]any); ok {
				params = nestedParams
			}
		}
		if !strings.EqualFold(name, "begin") {
			continue
		}
		if params == nil {
			continue
		}
		// Case-insensitive on purpose. The panel now writes "Webhook" (RAGFlow's
		// spelling), but canvases saved while this panel wrote lowercase
		// `webhook`, and every canvas imported from RAGFlow's own editor, carry
		// whatever casing that editor used. An exact comparison made those
		// canvases answer 102 "Webhook not configured" while their DSL looked
		// correct — the same request works in Python, where the lookup is
		// `mode.lower() == "webhook"` (doc/370 root cause B1).
		beginMode, _ := params["mode"].(string)
		if strings.EqualFold(beginMode, "Webhook") {
			return params, beginMode, true
		}
		return nil, beginMode, true
	}
	return nil, "", false
}

// methodAllowed returns true when `requestMethod` is in the configured
// list. Empty list → allow (matches python: agent_api.py:1596 short-circuit).
func methodAllowed(raw any, requestMethod string) bool {
	methods, _ := raw.([]any)
	if len(methods) == 0 {
		return true
	}
	want := strings.ToUpper(requestMethod)
	for _, m := range methods {
		if s, _ := m.(string); strings.ToUpper(s) == want {
			return true
		}
	}
	return false
}

// stringMap is a tiny helper: extract a map[string]any, treating nil and
// wrong-type cases as empty maps. Used heavily to keep the dispatch
// logic readable.
func stringMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// parseWebhookRequest extracts query, headers, body and content_type.
// Form bodies are decoded as fields; other supported bodies are decoded as JSON.
// Read failures, including size-limit errors, stop execution before schema validation.
func parseWebhookRequest(configuredContentType string, c *gin.Context) (map[string]any, error) {
	// 1. Query
	q := map[string]any{}
	for k, vals := range c.Request.URL.Query() {
		if len(vals) == 1 {
			q[k] = vals[0]
		} else {
			q[k] = vals
		}
	}

	// 2. Headers
	hd := map[string]any{}
	for k, vals := range c.Request.Header {
		if len(vals) == 1 {
			hd[k] = vals[0]
		} else {
			hd[k] = vals
		}
	}

	// 3. Body. The content type is reduced to its bare token first: multipart
	// carries a boundary parameter that must never be compared against the
	// configured `content_types` value.
	ctype := strings.SplitN(c.GetHeader("Content-Type"), ";", 2)[0]
	ctype = strings.TrimSpace(strings.ToLower(ctype))

	// The whitelist is a header-only verdict, so it is settled before the body is
	// read: it must not depend on whether the bytes happen to parse. It used to
	// run after the parse, which meant a text/plain body sent to a JSON-only
	// webhook was reported as "request body is not valid JSON" — blaming the
	// caller's bytes for the operator's content-type configuration.
	if configuredContentType != "" && configuredContentType != ctype {
		return nil, fmt.Errorf("%w: expect %q, got %q",
			ErrWebhookContentTypeMismatch, configuredContentType, ctype)
	}

	// multipart/form-data is read part by part (text parts become body fields;
	// file parts still answer 501 — see parseWebhookMultipart).
	if ctype == "multipart/form-data" {
		body, err := parseWebhookMultipart(c)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"query":        q,
			"headers":      hd,
			"body":         body,
			"content_type": ctype,
		}, nil
	}

	// The whitelist is a header-only verdict, so it is settled before the body is
	// read: it must not depend on whether the bytes happen to parse. It used to
	// run after the parse, which meant a text/plain body sent to a JSON-only
	// webhook was reported as "request body is not valid JSON" — blaming the
	// caller's bytes for the operator's content-type configuration.
	if configuredContentType != "" && configuredContentType != ctype {
		return nil, fmt.Errorf("%w: expect %q, got %q",
			ErrWebhookContentTypeMismatch, configuredContentType, ctype)
	}

	body := map[string]any{}

	switch ctype {
	case "application/x-www-form-urlencoded":
		if err := c.Request.ParseForm(); err != nil {
			return nil, fmt.Errorf("parse webhook form: %w", err)
		}
		for k, vals := range c.Request.PostForm {
			if len(vals) == 1 {
				body[k] = vals[0]
			} else {
				body[k] = vals
			}
		}
	default:
		raw, err := io.ReadAll(c.Request.Body)
		if err != nil {
			return nil, fmt.Errorf("read webhook body: %w", err)
		}
		if len(raw) > 0 {
			// The error is propagated, not swallowed. A malformed payload used to
			// fall through with an empty body map, so the next thing the operator
			// saw was "body missing required field: order_id" — a message that
			// points at the schema panel for what is actually a JSON typo in the
			// caller's request (doc/370 root cause D1).
			if err := decodeWebhookJSON(raw, &body); err != nil {
				return nil, fmt.Errorf("%w: %v", ErrWebhookInvalidJSON, err)
			}
			body = normalizeJSONNumbers(body).(map[string]any)
		}
	}

		return map[string]any{
		"query":        q,
		"headers":      hd,
		"body":         body,
		"content_type": ctype,
	}, nil
}

// decodeWebhookJSON decodes one JSON object without losing number fidelity, and
// without accepting trailing garbage that encoding/json would let through.
//
// Why not json.Unmarshal: it decodes every number as float64, so a body carrying
// `{"order_id": 1234567890123456789}` used to reach the canvas as
// 1234567890123456800 before any operator code saw it (doc/370 §11 item 5). The
// reference implementation is Python, where `json.loads` produces an exact int
// for integer literals, so the Go port has to as well.
func decodeWebhookJSON(raw []byte, out *map[string]any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(out); err != nil {
		return err
	}
	// json.Unmarshal rejected `{"a":1}{"b":2}`; a bare Decoder stops after the first
	// value and would silently accept it. Any trailing token is the caller's typo.
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after the JSON body")
	}
	return nil
}

// normalizeJSONNumbers restores the Python number model after UseNumber:
// integer literals become int64 (Python int), decimals and exponents become
// float64 (Python float), and integer literals too large for int64 stay
// json.Number so the exact digits survive instead of rounding.
//
// The canvas renders variables through JSON (runtime.stringifyDisplayValue), so
// int64 prints as `1234567890123456789` and a huge literal prints verbatim —
// both matching Python, where the same body printed neither `1.2345678901234568e+18`
// nor a rounded integer.
func normalizeJSONNumbers(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		for key, item := range typed {
			typed[key] = normalizeJSONNumbers(item)
		}
		return typed
	case []any:
		for index, item := range typed {
			typed[index] = normalizeJSONNumbers(item)
		}
		return typed
	case json.Number:
		literal := typed.String()
		if !strings.ContainsAny(literal, ".eE") {
			if integer, err := strconv.ParseInt(literal, 10, 64); err == nil {
				return integer
			}
			return typed
		}
		if _, err := strconv.ParseFloat(literal, 64); err == nil {
			floating, _ := typed.Float64()
			if !math.IsInf(floating, 0) {
				return floating
			}
		}
		return typed
	}
	return value
}

// parseWebhookMultipart reads a multipart/form-data body into a field map.
//
// Text parts become `body[<name>]` (repeated names collect into a slice, exactly
// like the form-urlencoded branch). File parts are still not supported: the
// Python path hands them to canvas.get_files_async, which depends on
// FileService.upload_info and has no Go port yet. That refusal is now made per
// part and names the offending field, instead of answering the whole
// content-type with 501 and leaving the operator to guess.
func parseWebhookMultipart(c *gin.Context) (map[string]any, error) {
	reader, err := c.Request.MultipartReader()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrWebhookInvalidMultipart, err)
	}
	body := map[string]any{}
	var files []string
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrWebhookInvalidMultipart, err)
		}
		name := part.FormName()
		if part.FileName() != "" || name == "" {
			if name == "" {
				name = "(unnamed part)"
			}
			files = append(files, name)
			_ = part.Close()
			continue
		}
		raw, err := io.ReadAll(part)
		_ = part.Close()
		if err != nil {
			return nil, fmt.Errorf("%w: read part %q: %v", ErrWebhookInvalidMultipart, name, err)
		}
		value := string(raw)
		if existing, ok := body[name]; ok {
			switch repeated := existing.(type) {
			case []string:
				body[name] = append(repeated, value)
			default:
				previous, _ := existing.(string)
				body[name] = []string{previous, value}
			}
			continue
		}
		body[name] = value
	}
	if len(files) > 0 {
		return nil, fmt.Errorf("%w: file field(s) %s", ErrWebhookMultipartNotSupported, strings.Join(files, ", "))
	}
	return body, nil
}

// ErrWebhookMultipartNotSupported is returned by parseWebhookRequest when a
// multipart/form-data request carries file parts. The handler translates this
// to HTTP 501 Not Implemented because the Python file upload path
// (FileService.upload_info → canvas.get_files_async) is not ported yet. Text
// parts no longer take this path — see parseWebhookMultipart.
var ErrWebhookMultipartNotSupported = errors.New("multipart/form-data file uploads are not supported in this port")

// ErrWebhookInvalidMultipart is returned when the multipart envelope itself is
// unreadable (missing boundary, truncated part). Like ErrWebhookInvalidJSON it
// is the caller's mistake, so the handler answers 400 rather than 102.
var ErrWebhookInvalidMultipart = errors.New("request body is not valid multipart/form-data")

// ErrWebhookInvalidJSON is returned by parseWebhookRequest when the request
// body is not valid JSON. It has its own sentinel so the handler can answer 400
// instead of 102: the payload is the caller's mistake, not a configuration the
// operator can repair in the schema panel.
var ErrWebhookInvalidJSON = errors.New("request body is not valid JSON")

// ErrWebhookContentTypeMismatch is returned by parseWebhookRequest when
// the configured content_types whitelist disagrees with the request's
// Content-Type. Mirrors python agent_api.py:1839-1842 (`raise
// ValueError("Invalid Content-Type...")`). Surfaced as 102 so the
// operator sees a clear, content-type-specific message.
var ErrWebhookContentTypeMismatch = errors.New("invalid content-type")

// applyWebhookSchema runs extractBySchema on the parsed request's three
// sections and assembles the clean_request map that the Python
// webhook handler passes to canvas.run(webhook_payload=...). Mirrors
// agent_api.py:2052-2068.
func applyWebhookSchema(parsed map[string]any, schema map[string]any) (map[string]any, error) {
	q := stringMap(parsed["query"])
	hd := stringMap(parsed["headers"])
	bd := stringMap(parsed["body"])

	qClean, err := extractBySchema(q, stringMap(schema["query"]), "query")
	if err != nil {
		return nil, err
	}
	hdClean, err := extractBySchema(hd, stringMap(schema["headers"]), "headers")
	if err != nil {
		return nil, err
	}
	bdClean, err := extractBySchema(bd, stringMap(schema["body"]), "body")
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"query":   qClean,
		"headers": hdClean,
		"body":    bdClean,
		"input":   parsed,
	}, nil
}

// renderImmediatelyResponse builds the synchronous response for the
// Immediately execution mode. Mirrors agent_api.py:2093-2121.
//
//   - status: int in [200, 399]; defaults to 200; any other value
//     raises so the operator notices a config bug.
//   - body_template: JSON or text. We try JSON first; fall back to
//     plain text on failure. Empty body → no body, content-type
//     application/json (matching python parse_body(None)).
func renderImmediatelyResponse(cfg map[string]any) (int, string, []byte, error) {
	statusRaw, ok := cfg["status"]
	status := 200
	if ok {
		switch v := statusRaw.(type) {
		case int:
			status = v
		case int64:
			status = int(v)
		case float64:
			status = int(v)
		case string:
			n, err := strconv.Atoi(v)
			if err != nil {
				return 0, "", nil, fmt.Errorf("invalid response status code: %v", v)
			}
			status = n
		default:
			return 0, "", nil, fmt.Errorf("invalid response status code: %v", v)
		}
	}
	if status < 200 || status > 399 {
		return 0, "", nil, fmt.Errorf("invalid response status code: %d, must be between 200 and 399", status)
	}

	// `body_template` is returned byte-for-byte. It is *not* rendered as a template and no
	// variable in it is substituted — `{{...}}`, `${...}` and `$input` all leave as they came
	// in, matching python's parse_body() at agent_api.py:2110. The field is a fixed receipt
	// ("accepted"), not a way to echo the request; anyone who wants the run's output has to read
	// the trace.
	bodyTpl, _ := cfg["body_template"].(string)
	if bodyTpl == "" {
		return status, "application/json", nil, nil
	}

	// Try JSON parse first (python: parse_body() branch at line 2110).
	var probe any
	if err := json.Unmarshal([]byte(bodyTpl), &probe); err == nil {
		return status, "application/json", []byte(utility.MustJSON(probe)), nil
	}
	return status, "text/plain", []byte(bodyTpl), nil
}

// runWebhookDetached runs the canvas with a five-minute timeout. It preserves
// request-scoped context values while intentionally detaching cancellation so
// a client disconnect does not cancel an Immediate webhook run.
//
// Detached runs are traced for production callers too, and that is not an
// oversight: an Immediately-mode webhook answers with its template before the
// canvas has done anything, so the caller can never observe the outcome. The
// trace is the only place it exists. It lives in one Redis value per canvas
// with a ten-minute TTL, capped at webhookTraceMaxRuns so a busy webhook cannot
// grow it without bound.
//
// Mirrors python: agent_api.py:2123-2175 (the asyncio.create_task body
// inside the Immediately branch).
func (h *AgentHandler) runWebhookDetached(
	parent context.Context, cv *entity.UserCanvas, payload map[string]any, isTest bool, startTs time.Time,
) {
	sessionID := common.GenerateToken()
	parent = service.WithAgentSessionID(parent, sessionID)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Minute)
	defer cancel()
	h.runWebhookDetachedWithContext(ctx, cv, payload, isTest, startTs, sessionID)
}

// runWebhookDetachedWithContext drains the run until completion or cancellation
// and records a terminal trace.
func (h *AgentHandler) runWebhookDetachedWithContext(
	ctx context.Context, cv *entity.UserCanvas, payload map[string]any,
	isTest bool, startTs time.Time, sessionID string,
) {
	events, err := h.loader.RunAgentWithWebhook(ctx, cv.ID, payload)
	if err != nil {
		common.Warn("webhook detached run start failed",
			zap.String("canvas", cv.ID),
			zap.Error(err))
		if ctxErr := ctx.Err(); ctxErr != nil {
			event := webhookContextTerminalEvent(ctxErr, sessionID)
			h.appendWebhookInterruptedTrace(ctx, cv.ID, startTs, isTest, sessionID, event)
			return
		}
		h.appendWebhookRunTrace(ctx, cv.ID, startTs, isTest, webhookStartErrorEvent(err, sessionID))
		h.appendWebhookFinishedTrace(ctx, cv.ID, startTs, isTest, sessionID, false)
		return
	}
	for ev := range events {
		if ev.SessionID == "" {
			ev.SessionID = sessionID
		}
		terminal := isWebhookTerminalEvent(ev)
		if terminal {
			if ctx.Err() != nil {
				h.appendWebhookInterruptedTrace(ctx, cv.ID, startTs, isTest, sessionID, ev)
			} else {
				h.appendWebhookRunTrace(ctx, cv.ID, startTs, isTest, ev)
				h.appendWebhookFinishedTrace(ctx, cv.ID, startTs, isTest, sessionID, false)
			}
			return
		}
		h.appendWebhookRunTrace(ctx, cv.ID, startTs, isTest, ev)
	}
	if err = ctx.Err(); err != nil {
		event := webhookContextTerminalEvent(err, sessionID)
		h.appendWebhookInterruptedTrace(ctx, cv.ID, startTs, isTest, sessionID, event)
		return
	}
	h.appendWebhookFinishedTrace(ctx, cv.ID, startTs, isTest, sessionID, true)
}

type webhookSyncResult struct {
	status int
	body   any
}

// runWebhookSync waits for the canvas result and maps terminal events to HTTP
// failures while preserving the session ID in responses and test traces.
//
// Only test runs are traced here: a Streaming webhook hands its answer to the
// caller, so there is no invisible outcome to record.
func (h *AgentHandler) runWebhookSync(
	ctx context.Context, cv *entity.UserCanvas, payload map[string]any,
	isTest bool, startTs time.Time,
) webhookSyncResult {
	status := 200
	sessionID := common.GenerateToken()
	ctx = service.WithAgentSessionID(ctx, sessionID)
	events, err := h.loader.RunAgentWithWebhook(ctx, cv.ID, payload)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			event := webhookContextTerminalEvent(ctxErr, sessionID)
			if isTest {
				h.appendWebhookInterruptedTrace(ctx, cv.ID, startTs, isTest, sessionID, event)
			}
			result, _ := webhookTerminalResult(event, sessionID)
			return result
		}
		errorEvent := webhookStartErrorEvent(err, sessionID)
		if isTest {
			h.appendWebhookRunTrace(ctx, cv.ID, startTs, isTest, errorEvent)
			h.appendWebhookFinishedTrace(ctx, cv.ID, startTs, isTest, sessionID, false)
		}
		code, message := mapAgentError(err)
		return newWebhookFailureResult(webhookHTTPStatusForAgentError(code), message, sessionID)
	}

	contents := []string{}
	for ev := range events {
		if ev.SessionID == "" {
			ev.SessionID = sessionID
		}
		if result, terminal := webhookTerminalResult(ev, sessionID); terminal {
			if isTest {
				if ctx.Err() != nil {
					h.appendWebhookInterruptedTrace(ctx, cv.ID, startTs, isTest, sessionID, ev)
				} else {
					h.appendWebhookRunTrace(ctx, cv.ID, startTs, isTest, ev)
					h.appendWebhookFinishedTrace(ctx, cv.ID, startTs, isTest, sessionID, false)
				}
			}
			return result
		}
		if isTest {
			h.appendWebhookRunTrace(ctx, cv.ID, startTs, isTest, ev)
		}
		switch ev.Type {
		case "message":
			var msg struct {
				Content      string `json:"content"`
				StartToThink bool   `json:"start_to_think"`
				EndToThink   bool   `json:"end_to_think"`
			}
			if json.Unmarshal([]byte(ev.Data), &msg) == nil {
				content := msg.Content
				if msg.StartToThink {
					content = "think"
				} else if msg.EndToThink {
					content = "/think"
				}
				if content != "" {
					contents = append(contents, content)
				}
			}
		case "message_end":
			var end struct {
				Status *int `json:"status"`
			}
			if json.Unmarshal([]byte(ev.Data), &end) == nil && end.Status != nil {
				status = *end.Status
			}
		}
	}
	if err = ctx.Err(); err != nil {
		event := webhookContextTerminalEvent(err, sessionID)
		if isTest {
			h.appendWebhookInterruptedTrace(ctx, cv.ID, startTs, isTest, sessionID, event)
		}
		result, _ := webhookTerminalResult(event, sessionID)
		return result
	}
	final := strings.Join(contents, "")
	if isTest {
		h.appendWebhookFinishedTrace(ctx, cv.ID, startTs, isTest, sessionID, true)
	}
	return webhookSyncResult{status: status, body: gin.H{
		"message":    final,
		"success":    true,
		"code":       status,
		"task_id":    sessionID,
		"session_id": sessionID,
	}}
}

func webhookStartErrorEvent(err error, sessionID string) canvas.RunEvent {
	code, message := mapAgentError(err)
	payload := canvas.ErrorEvent{Message: message}
	if code == common.CodeServerError {
		payload.Kind = canvas.RunErrorKindInternal
	}
	return canvas.RunEvent{
		Type:      "error",
		SessionID: sessionID,
		Data:      utility.MustJSON(payload),
	}
}

func webhookHTTPStatusForAgentError(code common.ErrorCode) int {
	switch {
	case code == common.CodeServerError:
		return http.StatusInternalServerError
	case code == common.CodeOperatingError:
		return http.StatusForbidden
	default:
		return http.StatusBadRequest
	}
}

func webhookTerminalResult(ev canvas.RunEvent, sessionID string) (webhookSyncResult, bool) {
	switch ev.Type {
	case "error":
		return newWebhookFailureResult(
			http.StatusInternalServerError,
			agentRunEventMessage(ev, "Agent run failed."),
			sessionID,
		), true
	case "cancelled":
		return newWebhookFailureResult(
			http.StatusConflict,
			agentRunEventMessage(ev, "Agent run was cancelled."),
			sessionID,
		), true
	case "waiting_for_user":
		return newWebhookFailureResult(
			http.StatusConflict,
			agentWaitingForUserMessage(ev),
			sessionID,
		), true
	default:
		return webhookSyncResult{}, false
	}
}

func newWebhookFailureResult(status int, message, sessionID string) webhookSyncResult {
	return webhookSyncResult{status: status, body: gin.H{
		"code":       status,
		"message":    message,
		"success":    false,
		"task_id":    sessionID,
		"session_id": sessionID,
	}}
}

func isWebhookTerminalEvent(ev canvas.RunEvent) bool {
	switch ev.Type {
	case "error", "cancelled", "waiting_for_user":
		return true
	default:
		return false
	}
}

func webhookContextTerminalEvent(err error, sessionID string) canvas.RunEvent {
	eventType := "cancelled"
	message := "Agent run was cancelled."
	if errors.Is(err, context.DeadlineExceeded) {
		eventType = "error"
		message = "Agent run timed out."
	}
	return canvas.RunEvent{
		Type:      eventType,
		SessionID: sessionID,
		Data:      utility.MustJSON(canvas.ErrorEvent{Message: message}),
	}
}

// appendWebhookRunTrace masks internal error messages before either trace writer receives them.
func (h *AgentHandler) appendWebhookRunTrace(
	ctx context.Context, agentID string, startTs time.Time, isTest bool, ev canvas.RunEvent,
) {
	if ev.Type == "error" {
		var payload canvas.ErrorEvent
		if err := json.Unmarshal([]byte(ev.Data), &payload); err == nil && payload.Kind == canvas.RunErrorKindInternal {
			payload.Message = canvas.InternalRunErrorMessage
			ev.Data = utility.MustJSON(payload)
		}
	}
	if h.webhookTraceAppender != nil {
		h.webhookTraceAppender(ctx, agentID, startTs, isTest, ev)
		return
	}
	appendWebhookTrace(ctx, agentID, startTs, isTest, ev)
}

func (h *AgentHandler) appendWebhookFinishedTrace(
	ctx context.Context, agentID string, startTs time.Time, isTest bool, sessionID string, success bool,
) {
	h.appendWebhookRunTrace(ctx, agentID, startTs, isTest, canvas.RunEvent{
		Type:      "finished",
		SessionID: sessionID,
		Data: utility.MustJSON(map[string]any{
			"elapsed_time": time.Since(startTs).Seconds(),
			"success":      success,
		}),
	})
}

func (h *AgentHandler) appendWebhookInterruptedTrace(
	ctx context.Context, agentID string, startTs time.Time, isTest bool, sessionID string, event canvas.RunEvent,
) {
	traceCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	h.appendWebhookRunTrace(traceCtx, agentID, startTs, isTest, event)
	h.appendWebhookFinishedTrace(traceCtx, agentID, startTs, isTest, sessionID, false)
}

const (
	webhookTraceTTL        = 10 * time.Minute
	webhookTraceMaxRetries = 100
	// webhookTraceMaxRuns bounds one canvas's trace store. The store is a single
	// Redis value that is read-modify-written on every event, so an unbounded map
	// would make every append slower and every poll larger. The newest runs are
	// the interesting ones; older ones are dropped whole.
	webhookTraceMaxRuns = 20
)

// pruneWebhookTraceRuns keeps the newest webhookTraceMaxRuns runs, dropping the
// oldest by start timestamp.
func pruneWebhookTraceRuns(store map[string]webhookTraceRun) {
	if len(store) <= webhookTraceMaxRuns {
		return
	}
	keys := make([]string, 0, len(store))
	for key := range store {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		left, leftErr := strconv.ParseFloat(keys[i], 64)
		right, rightErr := strconv.ParseFloat(keys[j], 64)
		if leftErr != nil || rightErr != nil {
			return keys[i] < keys[j]
		}
		return left < right
	})
	for _, key := range keys[:len(keys)-webhookTraceMaxRuns] {
		delete(store, key)
	}
}

// appendWebhookTrace appends a single RunEvent to the per-canvas trace
// key in Redis. Each event is recorded as {"ts": <float>, "event": <type>, ...}.
func appendWebhookTrace(ctx context.Context, agentID string, startTs time.Time, isTest bool, ev canvas.RunEvent) {
	rdb := kvrocks.Get()
	if rdb == nil || rdb.GetClient() == nil {
		return
	}
	if err := appendWebhookTraceWithClient(ctx, rdb.GetClient(), agentID, startTs, isTest, ev); err != nil {
		common.Warn("webhook trace append failed", zap.String("agent_id", agentID), zap.Error(err))
	}
}

func appendWebhookTraceWithClient(
	ctx context.Context, client *goredis.Client, agentID string, startTs time.Time, isTest bool, ev canvas.RunEvent,
) error {
	key := "webhook-trace-" + agentID + "-logs"
	startSeconds := float64(startTs.UnixNano()) / 1e9
	entryKey := strconv.FormatFloat(startSeconds, 'f', -1, 64)
	eventRecord := map[string]any{
		"event": ev.Type,
	}
	if ev.Data != "" {
		eventRecord["data"] = json.RawMessage(ev.Data)
	}
	if ev.MessageID != "" {
		eventRecord["message_id"] = ev.MessageID
	}
	if ev.SessionID != "" {
		eventRecord["task_id"] = ev.SessionID
		eventRecord["session_id"] = ev.SessionID
	}

	for range webhookTraceMaxRetries {
		err := client.Watch(ctx, func(tx *goredis.Tx) error {
			store := webhookTraceStore{Webhooks: make(map[string]webhookTraceRun)}
			raw, getErr := tx.Get(ctx, key).Bytes()
			switch {
			case getErr == nil:
				if err := json.Unmarshal(raw, &store); err != nil {
					return fmt.Errorf("decode webhook trace: %w", err)
				}
				if store.Webhooks == nil {
					store.Webhooks = make(map[string]webhookTraceRun)
				}
			case errors.Is(getErr, goredis.Nil):
			default:
				return fmt.Errorf("read webhook trace: %w", getErr)
			}

			run, ok := store.Webhooks[entryKey]
			if !ok {
				run = webhookTraceRun{StartTS: startSeconds, IsTest: isTest}
			}
			eventTimestamp := float64(time.Now().UnixNano()) / 1e9
			latestTimestamp := float64(0)
			for _, existingEvent := range run.Events {
				latestTimestamp = max(latestTimestamp, webhookTraceEventTimestamp(existingEvent))
			}
			if eventTimestamp <= latestTimestamp {
				eventTimestamp = math.Nextafter(latestTimestamp, math.Inf(1))
			}
			eventRecord["ts"] = eventTimestamp
			run.Events = append(run.Events, eventRecord)
			store.Webhooks[entryKey] = run
			pruneWebhookTraceRuns(store.Webhooks)

			payload, err := json.Marshal(store)
			if err != nil {
				return fmt.Errorf("encode webhook trace: %w", err)
			}
			_, err = tx.TxPipelined(ctx, func(pipe goredis.Pipeliner) error {
				pipe.Set(ctx, key, payload, webhookTraceTTL)
				return nil
			})
			if err != nil {
				return fmt.Errorf("write webhook trace: %w", err)
			}
			return nil
		}, key)
		if err == nil {
			return nil
		}
		if !errors.Is(err, goredis.TxFailedErr) {
			return err
		}
	}
	return fmt.Errorf("update webhook trace: transaction failed after %d retries", webhookTraceMaxRetries)
}
