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

package kvrocks

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ragflow/internal/server/config"
)

// writeSelfSignedCA writes a self-signed PEM certificate to a temp file and
// returns its path plus the parsed certificate, so tests can both point
// buildRedisOptions at the file and verify the built pool trusts it.
func writeSelfSignedCA(t *testing.T) (string, *x509.Certificate) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	template := x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "ragflow-test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	caCert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	path := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(path, pemBytes, 0o600); err != nil {
		t.Fatalf("write CA file: %v", err)
	}
	return path, caCert
}

// TestBuildRedisOptionsDefaults pins the plain-TCP shape: the documented ACL
// username reaches go-redis and no TLS config is built.
func TestBuildRedisOptionsDefaults(t *testing.T) {
	cfg := config.KvrocksConfig{
		Host:     "cache.example.com",
		Port:     6379,
		Username: "ragflow",
		Password: "secret",
		DB:       2,
	}
	opts, err := buildRedisOptions(cfg)
	if err != nil {
		t.Fatalf("buildRedisOptions: %v", err)
	}
	if opts.Addr != "cache.example.com:6379" {
		t.Errorf("Addr = %q, want cache.example.com:6379", opts.Addr)
	}
	if opts.Username != "ragflow" {
		t.Errorf("Username = %q, want ragflow (ACL username must reach the client)", opts.Username)
	}
	if opts.Password != "secret" || opts.DB != 2 {
		t.Errorf("Password/DB = %q/%d, want secret/2", opts.Password, opts.DB)
	}
	if opts.TLSConfig != nil {
		t.Errorf("TLSConfig = %+v, want nil without kvrocks.tls", opts.TLSConfig)
	}
}

// TestBuildRedisOptionsTLSWithCAFile checks the TLS shape: MinVersion 1.2,
// verification on (no skip-verify), ServerName pinned to the configured host,
// and the CA file's certificate present in RootCAs.
func TestBuildRedisOptionsTLSWithCAFile(t *testing.T) {
	caPath, caCert := writeSelfSignedCA(t)
	cfg := config.KvrocksConfig{
		Host:       "cache.example.com",
		Port:       6379,
		Username:   "ragflow",
		Password:   "secret",
		DB:         1,
		TLS:        true,
		CACertPath: caPath,
	}
	opts, err := buildRedisOptions(cfg)
	if err != nil {
		t.Fatalf("buildRedisOptions: %v", err)
	}
	if opts.TLSConfig == nil {
		t.Fatal("TLSConfig is nil with kvrocks.tls enabled")
	}
	if opts.TLSConfig.MinVersion != tls.VersionTLS12 {
		t.Errorf("MinVersion = %v, want TLS 1.2", opts.TLSConfig.MinVersion)
	}
	if opts.TLSConfig.InsecureSkipVerify {
		t.Errorf("InsecureSkipVerify = true, verification must stay on")
	}
	if opts.TLSConfig.ServerName != "cache.example.com" {
		t.Errorf("ServerName = %q, want the configured host", opts.TLSConfig.ServerName)
	}
	if _, err := caCert.Verify(x509.VerifyOptions{Roots: opts.TLSConfig.RootCAs}); err != nil {
		t.Errorf("CA file certificate not trusted by the built RootCAs: %v", err)
	}
}

// TestBuildRedisOptionsTLSWithoutCAFile checks that TLS without a CA file
// keeps the system roots (RootCAs left nil means system pool in crypto/tls).
func TestBuildRedisOptionsTLSWithoutCAFile(t *testing.T) {
	cfg := config.KvrocksConfig{Host: "cache.example.com", Port: 6379, TLS: true}
	opts, err := buildRedisOptions(cfg)
	if err != nil {
		t.Fatalf("buildRedisOptions: %v", err)
	}
	if opts.TLSConfig == nil {
		t.Fatal("TLSConfig is nil with kvrocks.tls enabled")
	}
	if opts.TLSConfig.RootCAs != nil {
		t.Errorf("RootCAs must stay nil to use the system roots, got a custom pool")
	}
}

// TestBuildRedisOptionsTLSBadCAFile checks the fail-closed behaviour: a CA
// file with no valid PEM certificates must be a startup error, not a silent
// fallback to the system roots.
func TestBuildRedisOptionsTLSBadCAFile(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "not-a-cert.pem")
	if err := os.WriteFile(bad, []byte("this is not a certificate\n"), 0o600); err != nil {
		t.Fatalf("write bad CA file: %v", err)
	}
	cfg := config.KvrocksConfig{Host: "cache.example.com", Port: 6379, TLS: true, CACertPath: bad}
	if _, err := buildRedisOptions(cfg); err == nil {
		t.Fatal("expected an error for a CA file without valid PEM certificates")
	} else if !strings.Contains(err.Error(), "no valid PEM") {
		t.Errorf("unexpected error: %v", err)
	}

	cfg.CACertPath = filepath.Join(t.TempDir(), "missing.pem")
	if _, err := buildRedisOptions(cfg); err == nil {
		t.Fatal("expected an error for a missing CA file")
	} else if !strings.Contains(err.Error(), "failed to read Kvrocks CA certificate") {
		t.Errorf("unexpected error: %v", err)
	}
}
