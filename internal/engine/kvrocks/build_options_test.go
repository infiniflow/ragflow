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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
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

func TestBuildRedisOptionsPassesUsername(t *testing.T) {
	cfg := config.KvrocksConfig{
		Host:     "localhost",
		Port:     6379,
		Username: "ragflow",
		Password: "secret",
		DB:       1,
	}
	opts, err := buildRedisOptions(cfg)
	if err != nil {
		t.Fatalf("buildRedisOptions: %v", err)
	}
	if opts.Username != "ragflow" {
		t.Errorf("Username = %q, want ragflow", opts.Username)
	}
	if opts.Password != "secret" {
		t.Errorf("Password = %q, want secret", opts.Password)
	}
	if opts.Addr != "localhost:6379" {
		t.Errorf("Addr = %q, want localhost:6379", opts.Addr)
	}
	if opts.TLSConfig != nil {
		t.Errorf("TLSConfig should be nil when TLS is false")
	}
}

func TestBuildRedisOptionsTLSDefaultOff(t *testing.T) {
	cfg := config.KvrocksConfig{
		Host: "localhost",
		Port: 6379,
	}
	opts, err := buildRedisOptions(cfg)
	if err != nil {
		t.Fatalf("buildRedisOptions: %v", err)
	}
	if opts.TLSConfig != nil {
		t.Errorf("TLSConfig should be nil by default")
	}
}

func TestBuildRedisOptionsTLSEnabledWithCAFile(t *testing.T) {
	// Generate a self-signed certificate for testing.
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{Organization: []string{"Test"}},
		NotBefore:    time.Now(),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})

	dir := t.TempDir()
	caPath := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(caPath, caPEM, 0644); err != nil {
		t.Fatal(err)
	}

	cfg := config.KvrocksConfig{
		Host:      "my-cache.amazonaws.com",
		Port:      6379,
		Username:  "ragflow",
		Password:  "secret",
		TLS:       true,
		TLSCAFile: caPath,
	}
	opts, err := buildRedisOptions(cfg)
	if err != nil {
		t.Fatalf("buildRedisOptions: %v", err)
	}
	if opts.TLSConfig == nil {
		t.Fatal("TLSConfig should be set when TLS is true")
	}
	if opts.TLSConfig.RootCAs == nil {
		t.Fatal("RootCAs should be set when TLS is true with CA file")
	}
}

func TestBuildRedisOptionsTLSWithInvalidCAFile(t *testing.T) {
	dir := t.TempDir()
	caPath := filepath.Join(dir, "not-pem.txt")
	if err := os.WriteFile(caPath, []byte("this is not a PEM file"), 0644); err != nil {
		t.Fatal(err)
	}

	cfg := config.KvrocksConfig{
		Host:      "localhost",
		Port:      6379,
		TLS:       true,
		TLSCAFile: caPath,
	}
	_, err := buildRedisOptions(cfg)
	if err == nil {
		t.Fatal("expected error for non-PEM CA file, got nil")
	}
	if !strings.Contains(err.Error(), "no valid PEM") {
		t.Errorf("error should mention no valid PEM, got: %v", err)
	}
}

func TestBuildRedisOptionsTLSWithMissingCAFile(t *testing.T) {
	cfg := config.KvrocksConfig{
		Host:      "localhost",
		Port:      6379,
		TLS:       true,
		TLSCAFile: "/nonexistent/path/ca.pem",
	}
	_, err := buildRedisOptions(cfg)
	if err == nil {
		t.Fatal("expected error for missing CA file, got nil")
	}
	if !strings.Contains(err.Error(), "read kvrocks.tls_ca_file") {
		t.Errorf("error should mention reading tls_ca_file, got: %v", err)
	}
}

func TestBuildRedisOptionsTLSEnabledNoCAFile(t *testing.T) {
	cfg := config.KvrocksConfig{
		Host: "my-cache.amazonaws.com",
		Port: 6379,
		TLS:  true,
	}
	opts, err := buildRedisOptions(cfg)
	if err != nil {
		t.Fatalf("buildRedisOptions: %v", err)
	}
	if opts.TLSConfig == nil {
		t.Fatal("TLSConfig should be set when TLS is true without CA file")
	}
}
