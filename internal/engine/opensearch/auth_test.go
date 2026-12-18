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

package opensearch

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/opensearch-project/opensearch-go/v4"

	"ragflow/internal/server/config"
)

type failingCredentialsProvider struct{}

func (failingCredentialsProvider) Retrieve(context.Context) (aws.Credentials, error) {
	return aws.Credentials{}, errors.New("no credentials")
}

type emptyCredentialsProvider struct{}

func (emptyCredentialsProvider) Retrieve(context.Context) (aws.Credentials, error) {
	return aws.Credentials{}, nil
}

func stubAWSConfig(t *testing.T, cfg aws.Config, err error) {
	t.Helper()
	previous := loadAWSConfig
	t.Cleanup(func() { loadAWSConfig = previous })
	loadAWSConfig = func(context.Context, ...func(*awsconfig.LoadOptions) error) (aws.Config, error) {
		return cfg, err
	}
}

func newSigV4OSConfig() *opensearch.Config {
	return &opensearch.Config{Addresses: []string{"https://os.example:9200"}}
}

func TestApplyOpenSearchAuthBasic(t *testing.T) {
	for _, tc := range []struct {
		name     string
		authType string
	}{
		{name: "default", authType: ""},
		{name: "basic", authType: "basic"},
		{name: "case-insensitive", authType: "BASIC"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			osCfg := &opensearch.Config{}
			err := applyOpenSearchAuth(context.Background(), config.OpenSearchConfig{
				AuthType: tc.authType,
				Username: "admin",
				Password: "secret",
			}, osCfg)
			if err != nil {
				t.Fatalf("applyOpenSearchAuth() error = %v", err)
			}
			if osCfg.Signer != nil {
				t.Fatalf("basic auth must not install a signer: %#v", osCfg.Signer)
			}
			if osCfg.Username != "admin" || osCfg.Password != "secret" {
				t.Fatalf("basic auth credentials = %q/%q, want admin/secret", osCfg.Username, osCfg.Password)
			}
		})
	}
}

func TestApplyOpenSearchAuthSigV4(t *testing.T) {
	stubAWSConfig(t, aws.Config{
		Region:      "us-east-2",
		Credentials: credentials.NewStaticCredentialsProvider("AKID", "SECRET", "TOKEN"),
	}, nil)

	osCfg := newSigV4OSConfig()
	err := applyOpenSearchAuth(context.Background(), config.OpenSearchConfig{
		AuthType:  "aws_sigv4",
		Username:  "ignored-user",
		Password:  "ignored-password",
		AWSRegion: "us-east-2",
	}, osCfg)
	if err != nil {
		t.Fatalf("applyOpenSearchAuth() error = %v", err)
	}
	if osCfg.Signer == nil {
		t.Fatal("aws_sigv4 must install a signer")
	}
	if osCfg.Username != "" || osCfg.Password != "" {
		t.Fatalf("aws_sigv4 must clear basic credentials, got %q/%q", osCfg.Username, osCfg.Password)
	}
}

func TestApplyOpenSearchAuthSigV4RequiresHTTPS(t *testing.T) {
	previous := loadAWSConfig
	t.Cleanup(func() { loadAWSConfig = previous })

	called := false
	loadAWSConfig = func(context.Context, ...func(*awsconfig.LoadOptions) error) (aws.Config, error) {
		called = true
		return aws.Config{
			Region:      "us-east-2",
			Credentials: credentials.NewStaticCredentialsProvider("AKID", "SECRET", ""),
		}, nil
	}

	for _, tc := range []struct {
		name  string
		hosts string
	}{
		{name: "http", hosts: "http://os.example:9200"},
		{name: "no scheme", hosts: "os.example:9200"},
		{name: "mixed", hosts: "https://good.example:9200,http://bad.example:9200"},
		{name: "other scheme", hosts: "ftp://os.example:9200"},
		{name: "default host", hosts: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called = false
			err := applyOpenSearchAuth(context.Background(), config.OpenSearchConfig{
				AuthType: "aws_sigv4",
				Hosts:    tc.hosts,
			}, &opensearch.Config{Addresses: parseAddresses(tc.hosts)})
			if err == nil || !strings.Contains(err.Error(), "requires https:// os.hosts") {
				t.Fatalf("applyOpenSearchAuth() error = %v, want https:// os.hosts error", err)
			}
			if called {
				t.Fatal("non-HTTPS endpoint must be rejected before loading AWS config")
			}
		})
	}
}

func TestApplyOpenSearchAuthSigV4PassesConfiguredRegion(t *testing.T) {
	previous := loadAWSConfig
	t.Cleanup(func() { loadAWSConfig = previous })

	var gotRegion string
	loadAWSConfig = func(_ context.Context, opts ...func(*awsconfig.LoadOptions) error) (aws.Config, error) {
		var options awsconfig.LoadOptions
		for _, opt := range opts {
			if err := opt(&options); err != nil {
				t.Fatalf("apply AWS load option: %v", err)
			}
		}
		gotRegion = options.Region
		return aws.Config{
			Region:      options.Region,
			Credentials: credentials.NewStaticCredentialsProvider("AKID", "SECRET", ""),
		}, nil
	}

	err := applyOpenSearchAuth(context.Background(), config.OpenSearchConfig{
		AuthType:  "aws_sigv4",
		AWSRegion: "eu-west-1",
	}, newSigV4OSConfig())
	if err != nil {
		t.Fatalf("applyOpenSearchAuth() error = %v", err)
	}
	if gotRegion != "eu-west-1" {
		t.Fatalf("AWS load region = %q, want eu-west-1", gotRegion)
	}
}

func TestApplyOpenSearchAuthRejectsUnknownType(t *testing.T) {
	err := applyOpenSearchAuth(context.Background(), config.OpenSearchConfig{
		AuthType: "aws_sigv4_typo",
	}, newSigV4OSConfig())
	if err == nil || !strings.Contains(err.Error(), "unsupported OpenSearch auth_type") {
		t.Fatalf("applyOpenSearchAuth() error = %v, want unsupported auth_type", err)
	}
}

func TestApplyOpenSearchAuthSigV4RequiresRegion(t *testing.T) {
	stubAWSConfig(t, aws.Config{
		Credentials: credentials.NewStaticCredentialsProvider("AKID", "SECRET", ""),
	}, nil)

	err := applyOpenSearchAuth(context.Background(), config.OpenSearchConfig{
		AuthType: "aws_sigv4",
	}, newSigV4OSConfig())
	if err == nil || !strings.Contains(err.Error(), "requires a region") {
		t.Fatalf("applyOpenSearchAuth() error = %v, want missing region", err)
	}
}

func TestApplyOpenSearchAuthSigV4RequiresCredentials(t *testing.T) {
	stubAWSConfig(t, aws.Config{Region: "us-east-2"}, nil)

	err := applyOpenSearchAuth(context.Background(), config.OpenSearchConfig{
		AuthType: "aws_sigv4",
	}, newSigV4OSConfig())
	if err == nil || !strings.Contains(err.Error(), "found no AWS credentials") {
		t.Fatalf("applyOpenSearchAuth() error = %v, want missing credentials", err)
	}
}

func TestApplyOpenSearchAuthSigV4CredentialRetrievalError(t *testing.T) {
	stubAWSConfig(t, aws.Config{
		Region:      "us-east-2",
		Credentials: failingCredentialsProvider{},
	}, nil)

	err := applyOpenSearchAuth(context.Background(), config.OpenSearchConfig{
		AuthType: "aws_sigv4",
	}, newSigV4OSConfig())
	if err == nil || !strings.Contains(err.Error(), "could not load AWS credentials") {
		t.Fatalf("applyOpenSearchAuth() error = %v, want credential retrieval error", err)
	}
}

func TestApplyOpenSearchAuthSigV4RejectsEmptyCredentials(t *testing.T) {
	stubAWSConfig(t, aws.Config{
		Region:      "us-east-2",
		Credentials: emptyCredentialsProvider{},
	}, nil)

	err := applyOpenSearchAuth(context.Background(), config.OpenSearchConfig{
		AuthType: "aws_sigv4",
	}, newSigV4OSConfig())
	if err == nil || !strings.Contains(err.Error(), "found no AWS credentials") {
		t.Fatalf("applyOpenSearchAuth() error = %v, want empty credentials error", err)
	}
}

func TestApplyOpenSearchAuthSigV4LoadError(t *testing.T) {
	stubAWSConfig(t, aws.Config{}, errors.New("boom"))

	err := applyOpenSearchAuth(context.Background(), config.OpenSearchConfig{
		AuthType: "aws_sigv4",
	}, newSigV4OSConfig())
	if err == nil || !strings.Contains(err.Error(), "load AWS config") {
		t.Fatalf("applyOpenSearchAuth() error = %v, want load error", err)
	}
}
