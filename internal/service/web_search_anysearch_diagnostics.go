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

package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"go.uber.org/zap"

	"ragflow/internal/common"
)

var anySearchDiagnosticID = regexp.MustCompile(`(?i)^(?:[0-9a-f]{32}|[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})$`)

// anySearchWebSearchDiagnostic holds only one request's diagnostic state.
type anySearchWebSearchDiagnostic struct {
	key, query, requestID string
}

func (d *anySearchWebSearchDiagnostic) observe(status int, headers http.Header, body []byte) {
	var envelope struct {
		Code      json.RawMessage `json:"code"`
		RequestID json.RawMessage `json:"request_id"`
	}
	fields := []zap.Field{zap.Int("http_status", status)}
	var bodyID string
	if json.Unmarshal(body, &envelope) == nil {
		var code *int64
		if json.Unmarshal(envelope.Code, &code) == nil && code != nil {
			fields = append(fields, zap.Int64("business_code", *code))
		}
		_ = json.Unmarshal(envelope.RequestID, &bodyID)
	}
	redacted := false
	key, query := strings.ToLower(d.key), strings.ToLower(d.query)
	for _, id := range []string{bodyID, headers.Get("X-Request-ID")} {
		if id == "" {
			continue
		}
		foldedID := strings.ToLower(id)
		if anySearchIDOverlapsRequest(foldedID, key) || anySearchIDOverlapsRequest(foldedID, query) {
			redacted = true
			continue
		}
		if anySearchDiagnosticID.MatchString(id) {
			d.requestID = id
			fields = append(fields, zap.String("request_id", id))
			break
		}
	}
	if redacted {
		fields = append(fields, zap.Bool("request_id_redacted", true))
	}
	if d.requestID == "" {
		fields = append(fields, zap.Bool("request_id_unavailable", true))
	}
	common.Info("AnySearch response", fields...)
}

func anySearchIDOverlapsRequest(id, value string) bool {
	return value != "" && (strings.Contains(value, id) || strings.Contains(id, value))
}

func (d *anySearchWebSearchDiagnostic) withRequestID(err error) error {
	if d.requestID == "" {
		return err
	}
	return fmt.Errorf("%w (request_id %s)", err, d.requestID)
}
