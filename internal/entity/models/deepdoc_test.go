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

package models

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type ocrConnectionVerifier interface {
	VerifyOCRConnection(context.Context, *APIConfig) error
}

func TestDeepDocDriverVerifiesOCRConnection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	driver, err := NewModelFactory().CreateModelDriver("DeepDoc", map[string]string{"default": server.URL}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver(DeepDoc): %v", err)
	}
	verifier, ok := driver.(ocrConnectionVerifier)
	if !ok {
		t.Fatalf("DeepDoc driver %T does not support OCR connection verification", driver)
	}
	driver.(*DeepDocModel).httpClient = server.Client()
	baseURL := server.URL
	if err := verifier.VerifyOCRConnection(t.Context(), &APIConfig{BaseURL: &baseURL}); err != nil {
		t.Fatalf("VerifyOCRConnection with healthy endpoint: %v", err)
	}
}

func TestDeepDocDriverRejectsUnhealthyAndMissingEndpoints(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	driver, err := NewModelFactory().CreateModelDriver("DeepDoc", nil, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver(DeepDoc): %v", err)
	}
	verifier, ok := driver.(ocrConnectionVerifier)
	if !ok {
		t.Fatalf("DeepDoc driver %T does not support OCR connection verification", driver)
	}
	driver.(*DeepDocModel).httpClient = server.Client()
	if err := verifier.VerifyOCRConnection(t.Context(), &APIConfig{}); err == nil {
		t.Fatal("missing base URL must fail verification")
	}
	bad := server.URL
	if err := verifier.VerifyOCRConnection(t.Context(), &APIConfig{BaseURL: &bad}); err == nil ||
		!strings.Contains(err.Error(), "health") {
		t.Fatalf("unhealthy endpoint error = %v, want a health error", err)
	}
}

// TestDeepDocVerifyAcceptsPrivateEndpoint proves that provider verification
// uses the same network policy as DeepDoc inference itself: self-hosted
// inference endpoints are typically private (e.g. 192.168.x.x or loopback)
// and must not be rejected by the public-IP SSRF guard.
func TestDeepDocVerifyAcceptsPrivateEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	driver, err := NewModelFactory().CreateModelDriver("DeepDoc", nil, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver(DeepDoc): %v", err)
	}
	// Deliberately keep the driver's real httpClient — replacing it with
	// server.Client() would bypass the SSRF guard under test.
	verifier, ok := driver.(ocrConnectionVerifier)
	if !ok {
		t.Fatalf("DeepDoc driver %T does not support OCR connection verification", driver)
	}
	baseURL := server.URL // httptest binds 127.0.0.1 (non-public)
	if err := verifier.VerifyOCRConnection(t.Context(), &APIConfig{BaseURL: &baseURL}); err != nil {
		t.Fatalf("private inference endpoint rejected: %v", err)
	}
}
