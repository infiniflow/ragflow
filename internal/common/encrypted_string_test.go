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
	"strings"
	"testing"
)

func TestEncryptedStringPrefixedPlaintextRoundTrip(t *testing.T) {
	t.Setenv(EnvRAGFlowConnectorKey, testConnectorKey)
	original := EncryptedString("enc:v1:not-ciphertext")
	v, err := original.Value()
	if err != nil {
		t.Fatalf("Value: %v", err)
	}
	s, ok := v.(string)
	if !ok || s == string(original) {
		t.Fatalf("Value: got %q, want encrypted form different from plaintext", v)
	}
	var got EncryptedString
	if err := got.Scan(v); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if got != original {
		t.Fatalf("round trip: got %q, want %q", got, original)
	}
}

func TestEncryptedStringRoundTripWithKey(t *testing.T) {
	t.Setenv(EnvRAGFlowConnectorKey, testConnectorKey)

	plain := EncryptedString("sk-test-123")
	value, err := plain.Value()
	if err != nil {
		t.Fatalf("Value() error: %v", err)
	}
	stored, ok := value.(string)
	if !ok || !strings.HasPrefix(stored, connectorCredentialsPrefix) {
		t.Fatalf("Value() = %v, want string with prefix %q", value, connectorCredentialsPrefix)
	}

	var out EncryptedString
	if err := out.Scan(stored); err != nil {
		t.Fatalf("Scan() error: %v", err)
	}
	if out != plain {
		t.Fatalf("round trip = %q, want %q", out, plain)
	}
}

func TestEncryptedStringNoKeyStoresPlaintext(t *testing.T) {
	t.Setenv(EnvRAGFlowConnectorKey, "")

	value, err := EncryptedString("sk-test-123").Value()
	if err != nil {
		t.Fatalf("Value() error: %v", err)
	}
	if value != "sk-test-123" {
		t.Fatalf("Value() = %v, want plaintext passthrough", value)
	}
}

func TestEncryptedStringLegacyPlaintextScan(t *testing.T) {
	t.Setenv(EnvRAGFlowConnectorKey, testConnectorKey)

	var out EncryptedString
	if err := out.Scan([]byte("sk-legacy")); err != nil {
		t.Fatalf("Scan() error: %v", err)
	}
	if out != EncryptedString("sk-legacy") {
		t.Fatalf("Scan() = %q, want legacy plaintext unchanged", out)
	}
}

func TestEncryptedStringEncryptedWithoutKeyErrors(t *testing.T) {
	t.Setenv(EnvRAGFlowConnectorKey, testConnectorKey)
	value, err := EncryptedString("sk-secret").Value()
	if err != nil {
		t.Fatalf("Value() setup error: %v", err)
	}
	stored, ok := value.(string)
	if !ok {
		t.Fatalf("Value() = %T, want string", value)
	}

	t.Setenv(EnvRAGFlowConnectorKey, "")
	var out EncryptedString
	err = out.Scan(stored)
	if err == nil {
		t.Fatal("Scan() with no key: want error, got nil")
	}
	if strings.Contains(err.Error(), "sk-secret") || strings.Contains(err.Error(), stored) {
		t.Fatalf("Scan() error leaks secret material: %v", err)
	}
}

func TestEncryptedStringEmptyValue(t *testing.T) {
	t.Setenv(EnvRAGFlowConnectorKey, testConnectorKey)

	value, err := EncryptedString("").Value()
	if err != nil {
		t.Fatalf("Value() error: %v", err)
	}
	if value != "" {
		t.Fatalf("Value() = %v, want empty string", value)
	}
}