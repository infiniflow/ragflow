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
	"fmt"
	"net/url"
	"strings"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/opensearch-project/opensearch-go/v4"
	awsv2 "github.com/opensearch-project/opensearch-go/v4/signer/awsv2"

	"ragflow/internal/server/config"
)

const (
	openSearchAuthBasic         = "basic"
	openSearchAuthAWSSigV4      = "aws_sigv4"
	defaultOpenSearchAWSService = "es"
	// openSearchAWSCredentialTimeout bounds the startup credential lookup so a
	// misconfigured AWS environment cannot stall NewEngine indefinitely.
	openSearchAWSCredentialTimeout = 10 * time.Second
)

// loadAWSConfig is a package variable so tests can replace the AWS default
// chain lookup without depending on the host's ~/.aws profile or IMDS.
var loadAWSConfig = awsconfig.LoadDefaultConfig

// applyOpenSearchAuth configures either HTTP Basic authentication or AWS
// SigV4 signing on osCfg. The caller has already built the transport and
// addresses; this function only owns credential resolution.
//
// Basic remains the default and keeps the existing username/password
// behavior. aws_sigv4 loads credentials from the AWS default chain, validates
// that a region and credentials are available, and installs the signer on
// osCfg.Signer so every request made by opensearch.NewClient and
// opensearchapi.NewClient is signed. Username and password are cleared in
// that mode because they are ignored.
func applyOpenSearchAuth(ctx context.Context, cfg config.OpenSearchConfig, osCfg *opensearch.Config) error {
	switch strings.ToLower(strings.TrimSpace(cfg.AuthType)) {
	case "", openSearchAuthBasic:
		osCfg.Username = cfg.Username
		osCfg.Password = cfg.Password
		return nil
	case openSearchAuthAWSSigV4:
		return applyOpenSearchSigV4(ctx, cfg, osCfg)
	default:
		return fmt.Errorf("unsupported OpenSearch auth_type %q: use %q or %q", cfg.AuthType, openSearchAuthBasic, openSearchAuthAWSSigV4)
	}
}

func applyOpenSearchSigV4(ctx context.Context, cfg config.OpenSearchConfig, osCfg *opensearch.Config) error {
	if err := validateSigV4Addresses(osCfg.Addresses); err != nil {
		return err
	}
	if cfg.InsecureSkipVerify {
		return fmt.Errorf("OpenSearch aws_sigv4 does not support os.insecure_skip_verify: use os.ca_cert_path instead")
	}

	service := strings.TrimSpace(cfg.AWSService)
	if service == "" {
		service = defaultOpenSearchAWSService
	}

	loadCtx, cancel := context.WithTimeout(ctx, openSearchAWSCredentialTimeout)
	defer cancel()

	var opts []func(*awsconfig.LoadOptions) error
	if region := strings.TrimSpace(cfg.AWSRegion); region != "" {
		opts = append(opts, awsconfig.WithRegion(region))
	}
	awsCfg, err := loadAWSConfig(loadCtx, opts...)
	if err != nil {
		return fmt.Errorf("load AWS config for OpenSearch aws_sigv4: %w", err)
	}
	if strings.TrimSpace(awsCfg.Region) == "" {
		return fmt.Errorf("OpenSearch aws_sigv4 requires a region: set os.aws_region or configure a default AWS region")
	}
	if awsCfg.Credentials == nil {
		return fmt.Errorf("OpenSearch aws_sigv4 found no AWS credentials in the default chain")
	}
	creds, err := awsCfg.Credentials.Retrieve(loadCtx)
	if err != nil {
		return fmt.Errorf("OpenSearch aws_sigv4 could not load AWS credentials: %w", err)
	}
	if strings.TrimSpace(creds.AccessKeyID) == "" {
		return fmt.Errorf("OpenSearch aws_sigv4 found no AWS credentials in the default chain")
	}

	signer, err := awsv2.NewSignerWithService(awsCfg, service)
	if err != nil {
		return fmt.Errorf("create OpenSearch aws_sigv4 signer: %w", err)
	}
	osCfg.Signer = signer
	osCfg.Username, osCfg.Password = "", ""
	return nil
}

// validateSigV4Addresses requires explicit https:// endpoints before SigV4 is
// enabled. A signed request carries an Authorization header and, for role
// credentials, X-Amz-Security-Token; sending those over plaintext HTTP would
// expose them to anyone on the network path.
func validateSigV4Addresses(addresses []string) error {
	if len(addresses) == 0 {
		return fmt.Errorf("OpenSearch aws_sigv4 requires https:// os.hosts addresses: no hosts configured")
	}
	for _, raw := range addresses {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || !strings.EqualFold(u.Scheme, "https") {
			return fmt.Errorf("OpenSearch aws_sigv4 requires https:// os.hosts addresses, got %q", raw)
		}
	}
	return nil
}
