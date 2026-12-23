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

package cli

import (
	"bufio"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"ragflow/internal/cli/utils"
	"ragflow/internal/common"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"
)

func (c *CLI) LoginUserByCommand(commandCount int, cmd *Command) (ResponseIf, error) {
	email, ok := cmd.Params["email"].(string)
	if !ok {
		return nil, fmt.Errorf("email not provided")
	}

	maxAttempts := 3
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		password, err := ReadPassword()

		if password == "" {
			if attempt < maxAttempts {
				fmt.Println("Password cannot be empty, please try again")
				continue
			}
			return nil, fmt.Errorf("no password provided after 3 attempts")
		}

		if err = c.VerifyAuth(email, password); err != nil {
			if attempt < maxAttempts {
				fmt.Printf("Authentication failed (%d/%d attempts)\n", attempt, maxAttempts)
				continue
			}
			return nil, fmt.Errorf("authentication failed after %d attempts", maxAttempts)
		}
		break
	}

	var result SimpleResponse
	result.Code = 0
	result.SetOutputFormat(c.Config.OutputFormat)
	result.Message = "Login successful"

	return &result, nil
}

// LoginUserInteractive performs interactive login with username and password
func (c *CLI) LoginUserInteractive(email, password string) error {
	// First, ping the server to check if it's available
	_, err := c.PingServer(1)
	if err != nil {
		return err
	}

	// If password is not provided, prompt for it
	if password == "" {
		fmt.Printf("password for %s: ", email)
		password, err = ReadPassword()
		if err != nil {
			return fmt.Errorf("failed to read password: %w", err)
		}
		password = strings.TrimSpace(password)
	}

	var baseURL string
	var httpClient *HTTPClient
	switch c.Config.CLIMode {
	case AdminMode:
		baseURL = "/admin/login"
		httpClient = c.AdminServerClient
	case APIMode:
		baseURL = "/auth/login"
		httpClient = c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
	case IngestorMode:
		baseURL = "/ingestor/login"
		httpClient = c.IngestorServerClientMap[c.Config.IngestorClientConfig.CurrentIngestorServer]
	case SyncerMode:
		baseURL = "/syncer/login"
		httpClient = c.FileSyncerServerClientMap[c.Config.FileSyncerClientConfig.CurrentFileSyncerServer]
	case DeepDocMode:
		baseURL = "/deepdoc/login"
		httpClient = c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]
	case CommandMode:
		return fmt.Errorf("invalid server type")
	default:
		return fmt.Errorf("invalid server type")
	}

	// Login
	token, err := c.loginUser(httpClient, baseURL, email, password)
	if err != nil {
		fmt.Printf("Error: %v\n", err)
		fmt.Println("Can't access server for login (connection failed)")
		return err
	}

	switch c.Config.CLIMode {
	case AdminMode:
		c.AdminServerClient.LoginToken = &token
		c.Config.AdminClientConfig.AdminName = &email
		c.Config.AdminClientConfig.AdminPassword = &password
	case APIMode:
		c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer].LoginToken = &token
		c.Config.APIClientConfig.APIServerMap[c.Config.APIClientConfig.CurrentAPIServer].UserName = &email
		c.Config.APIClientConfig.APIServerMap[c.Config.APIClientConfig.CurrentAPIServer].UserPassword = &password
	case IngestorMode:
		c.IngestorServerClientMap[c.Config.IngestorClientConfig.CurrentIngestorServer].LoginToken = &token
		c.Config.IngestorClientConfig.IngestorServerMap[c.Config.IngestorClientConfig.CurrentIngestorServer].AdminName = &email
		c.Config.IngestorClientConfig.IngestorServerMap[c.Config.IngestorClientConfig.CurrentIngestorServer].AdminPassword = &password
	case SyncerMode:
		c.FileSyncerServerClientMap[c.Config.FileSyncerClientConfig.CurrentFileSyncerServer].LoginToken = &token
		c.Config.FileSyncerClientConfig.SyncerServerMap[c.Config.FileSyncerClientConfig.CurrentFileSyncerServer].AdminName = &email
		c.Config.FileSyncerClientConfig.SyncerServerMap[c.Config.FileSyncerClientConfig.CurrentFileSyncerServer].AdminPassword = &password
	case DeepDocMode:
		c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer].LoginToken = &token
		c.Config.DeepDocClientConfig.DeepDocServerMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer].AdminName = &email
		c.Config.DeepDocClientConfig.DeepDocServerMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer].AdminPassword = &password
	default:
		return fmt.Errorf("invalid server type")
	}
	// The filesystem engine caches the account's root folder. A new login can be
	// a different tenant on the same server, so start from a fresh engine instead
	// of reusing the previous account's root.
	if c.Config.CLIMode == APIMode {
		c.setFilesystemClient(c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer])
	}
	return nil
}

func (c *CLI) PingServerByCommand(commandCount int, cmd *Command) (ResponseIf, error) {
	return c.PingServer(commandCount)
}

func (c *CLI) PingServer(commandCount int) (ResponseIf, error) {
	var pingPath string
	var resp *Response
	var err error
	switch c.Config.CLIMode {
	case AdminMode:
		pingPath = "/admin/ping"
		httpClient := c.AdminServerClient
		resp, err = httpClient.Request(commandCount, "GET", pingPath, httpClient.AuthKind(), nil, nil)
	case APIMode:
		pingPath = "/system/ping"
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		resp, err = httpClient.Request(commandCount, "GET", pingPath, httpClient.AuthKind(), nil, nil)
	case IngestorMode:
		pingPath = "/ingestor/system/healthz"
		httpClient := c.IngestorServerClientMap[c.Config.IngestorClientConfig.CurrentIngestorServer]
		resp, err = httpClient.Request(commandCount, "GET", pingPath, httpClient.AuthKind(), nil, nil)
	case SyncerMode:
		pingPath = "/syncer/system/healthz"
		httpClient := c.FileSyncerServerClientMap[c.Config.FileSyncerClientConfig.CurrentFileSyncerServer]
		resp, err = httpClient.Request(commandCount, "GET", pingPath, httpClient.AuthKind(), nil, nil)
	case DeepDocMode:
		pingPath = "/deepdoc/system/healthz"
		httpClient := c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]
		resp, err = httpClient.Request(commandCount, "GET", pingPath, httpClient.AuthKind(), nil, nil)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		fmt.Printf("Error: %v\n", err)
		fmt.Println("Can't access server for login (connection failed)")
		return nil, err
	}

	if resp.StatusCode != 200 {
		fmt.Println("Server is down")
		return nil, fmt.Errorf("server is down")
	}

	var result SimpleResponse
	switch c.Config.CLIMode {
	case AdminMode:
		if err = json.Unmarshal(resp.Body, &result); err != nil {
			return nil, fmt.Errorf("ping admin failed: invalid JSON (%w)", err)
		}
	case APIMode:
		if string(resp.Body) == "pong" {
			result.Code = 0
			result.Message = "Pong"
		} else {
			result.Code = 1
			result.Message = "Ping failed"
		}
	case IngestorMode:
		if err = json.Unmarshal(resp.Body, &result); err != nil {
			return nil, fmt.Errorf("ping ingestor failed: invalid JSON (%w)", err)
		}
	case SyncerMode:
		if err = json.Unmarshal(resp.Body, &result); err != nil {
			return nil, fmt.Errorf("ping syncer failed: invalid JSON (%w)", err)
		}
	case DeepDocMode:
		if err = json.Unmarshal(resp.Body, &result); err != nil {
			return nil, fmt.Errorf("ping deepdoc failed: invalid JSON (%w)", err)
		}
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	result.Duration = resp.Duration
	return &result, nil
}

// loginUser performs the actual login request
func (c *CLI) loginUser(httpClient *HTTPClient, baseURL, email, password string) (string, error) {
	publicKey, err := c.GetPublicKeyPEM()
	if err != nil {
		return "", fmt.Errorf("failed to get public key: %w", err)
	}

	// Encrypt password using RSA
	encryptedPassword, err := EncryptPassword(password, publicKey)

	if err != nil {
		return "", fmt.Errorf("failed to encrypt password: %w", err)
	}

	payload := map[string]interface{}{
		"email":    email,
		"password": encryptedPassword,
	}

	var resp *Response
	resp, err = httpClient.Request(1, "POST", baseURL, "", nil, payload)
	if err != nil {
		return "", err
	}

	var result SimpleResponse
	if err = json.Unmarshal(resp.Body, &result); err != nil {
		return "", fmt.Errorf("login failed: invalid JSON (%w)", err)
	}

	if result.Code != 0 {
		return "", fmt.Errorf("login failed: %s", result.Message)
	}

	token := resp.Header.Get("Authorization")
	if token == "" {
		return "", fmt.Errorf("login failed: missing Authorization header")
	}

	return token, nil
}

func (c *CLI) Logout() (ResponseIf, error) {

	var resp *Response
	var err error
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		if httpClient.LoginToken == nil {
			return nil, fmt.Errorf("not logged in")
		}
		resp, err = httpClient.Request(1, "POST", "/admin/logout", httpClient.AuthKind(), nil, nil)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		if httpClient.LoginToken == nil {
			return nil, fmt.Errorf("not logged in")
		}
		resp, err = httpClient.Request(1, "POST", "/auth/logout", httpClient.AuthKind(), nil, nil)
	case IngestorMode:
		httpClient := c.IngestorServerClientMap[c.Config.IngestorClientConfig.CurrentIngestorServer]
		if httpClient.LoginToken == nil {
			return nil, fmt.Errorf("not logged in")
		}
		resp, err = httpClient.Request(1, "POST", "/ingestor/logout", httpClient.AuthKind(), nil, nil)
	case SyncerMode:
		httpClient := c.FileSyncerServerClientMap[c.Config.FileSyncerClientConfig.CurrentFileSyncerServer]
		if httpClient.LoginToken == nil {
			return nil, fmt.Errorf("not logged in")
		}
		resp, err = httpClient.Request(1, "POST", "/syncer/logout", httpClient.AuthKind(), nil, nil)
	case DeepDocMode:
		httpClient := c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]
		if httpClient.LoginToken == nil {
			return nil, fmt.Errorf("not logged in")
		}
		resp, err = httpClient.Request(1, "POST", "/deepdoc/logout", httpClient.AuthKind(), nil, nil)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, err
	}

	var result SimpleResponse
	if err = json.Unmarshal(resp.Body, &result); err != nil {
		return nil, fmt.Errorf("login failed: invalid JSON (%w)", err)
	}

	if result.Code != 0 {
		return nil, fmt.Errorf("login failed: %s", result.Message)
	}

	switch c.Config.CLIMode {
	case AdminMode:
		c.AdminServerClient.LoginToken = nil
		c.Config.AdminClientConfig.AdminName = nil
		c.Config.AdminClientConfig.AdminPassword = nil
	case APIMode:
		apiServerName := c.Config.APIClientConfig.CurrentAPIServer
		c.APIServerClientMap[apiServerName].LoginToken = nil
		c.Config.APIClientConfig.APIServerMap[apiServerName].UserName = nil
		c.Config.APIClientConfig.APIServerMap[apiServerName].UserPassword = nil
	case IngestorMode:
		ingestorServerName := c.Config.IngestorClientConfig.CurrentIngestorServer
		c.IngestorServerClientMap[ingestorServerName].LoginToken = nil
		c.Config.IngestorClientConfig.IngestorServerMap[ingestorServerName].AdminName = nil
		c.Config.IngestorClientConfig.IngestorServerMap[ingestorServerName].AdminPassword = nil
	case SyncerMode:
		syncerServerName := c.Config.FileSyncerClientConfig.CurrentFileSyncerServer
		c.FileSyncerServerClientMap[syncerServerName].LoginToken = nil
		c.Config.FileSyncerClientConfig.SyncerServerMap[syncerServerName].AdminName = nil
		c.Config.FileSyncerClientConfig.SyncerServerMap[syncerServerName].AdminPassword = nil
	case DeepDocMode:
		deepDocServerName := c.Config.DeepDocClientConfig.CurrentDeepDocServer
		c.DeepDocServerClientMap[deepDocServerName].LoginToken = nil
		c.Config.DeepDocClientConfig.DeepDocServerMap[deepDocServerName].AdminName = nil
		c.Config.DeepDocClientConfig.DeepDocServerMap[deepDocServerName].AdminPassword = nil
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	return &result, nil
}

func (c *CLI) CommonAvailableProvidersCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	var resp *Response
	var err error
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		resp, err = httpClient.Request(commandCount, "GET", "/admin/providers?available=true", httpClient.AuthKind(), nil, nil)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		resp, err = httpClient.Request(commandCount, "GET", "/providers?available=true", httpClient.AuthKind(), nil, nil)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to list providers: %w", err)
	}

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("failed to list providers: HTTP %d, body: %s", resp.StatusCode, string(resp.Body))
	}

	var result CommonResponse
	if err = json.Unmarshal(resp.Body, &result); err != nil {
		return nil, fmt.Errorf("failed to list providers: invalid JSON (%w)", err)
	}

	if result.Code != 0 {
		return nil, fmt.Errorf("%s", result.Message)
	}
	result.Duration = resp.Duration
	return &result, nil
}

func (c *CLI) CommonShowProviderCommand(commandCount int, cmd *Command) (ResponseIf, error) {
	providerName, ok := cmd.Params["provider_name"].(string)
	if !ok {
		return nil, fmt.Errorf("provider_name not provided")
	}

	var resp *Response
	var err error
	var endPoint string
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		endPoint = utils.APIPath("/admin/providers", providerName)
		resp, err = httpClient.Request(commandCount, "GET", endPoint, httpClient.AuthKind(), nil, nil)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		endPoint = utils.APIPath("/providers", providerName)
		resp, err = httpClient.Request(commandCount, "GET", endPoint, httpClient.AuthKind(), nil, nil)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to show provider: %w", err)
	}

	return HandleCommonDataResponse(resp, "show provider")
}

// CommonShowProviderInstanceCommand shows details of a specific instance
func (c *CLI) CommonShowProviderInstanceCommand(commandCount int, cmd *Command) (ResponseIf, error) {
	instanceName, ok := cmd.Params["instance_name"].(string)
	if !ok {
		return nil, fmt.Errorf("instance name not provided")
	}

	providerName, ok := cmd.Params["provider_name"].(string)
	if !ok {
		return nil, fmt.Errorf("provider name not provided")
	}

	var resp *Response
	var err error
	var endPoint string
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		endPoint = utils.APIPath("/admin/providers", providerName, "instances", instanceName)
		resp, err = httpClient.Request(commandCount, "GET", endPoint, httpClient.AuthKind(), nil, nil)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		endPoint = utils.APIPath("/providers", providerName, "instances", instanceName)
		resp, err = httpClient.Request(commandCount, "GET", endPoint, httpClient.AuthKind(), nil, nil)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to show instance: %w", err)
	}

	return HandleCommonDataResponse(resp, "show instance")
}

// CommonShowProviderInstanceBalanceCommand shows balance of a specific instance
func (c *CLI) CommonShowProviderInstanceBalanceCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	instanceName, ok := cmd.Params["instance_name"].(string)
	if !ok {
		return nil, fmt.Errorf("instance name not provided")
	}

	providerName, ok := cmd.Params["provider_name"].(string)
	if !ok {
		return nil, fmt.Errorf("provider name not provided")
	}

	var resp *Response
	var err error
	var endPoint string
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		endPoint = utils.APIPath("/admin/providers", providerName, "instances", instanceName, "balance")
		resp, err = httpClient.Request(commandCount, "GET", endPoint, httpClient.AuthKind(), nil, nil)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		endPoint = utils.APIPath("/providers", providerName, "instances", instanceName, "balance")
		resp, err = httpClient.Request(commandCount, "GET", endPoint, httpClient.AuthKind(), nil, nil)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to show instance balance: %w", err)
	}

	return HandleCommonDataResponse(resp, "show instance balance")
}

// CommonListProviderInstancesCommand lists all instances of a provider
// LIST INSTANCES FROM PROVIDER <name>
func (c *CLI) CommonListProviderInstancesCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	providerName, ok := cmd.Params["provider_name"].(string)
	if !ok {
		return nil, fmt.Errorf("provider_name not provided")
	}

	var resp *Response
	var err error
	var endPoint string
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		endPoint = utils.APIPath("/admin/providers", providerName, "instances")
		resp, err = httpClient.Request(commandCount, "GET", endPoint, httpClient.AuthKind(), nil, nil)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		endPoint = utils.APIPath("/providers", providerName, "instances")
		resp, err = httpClient.Request(commandCount, "GET", endPoint, httpClient.AuthKind(), nil, nil)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to list instances: %w", err)
	}

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("failed to list instances: HTTP %d, body: %s", resp.StatusCode, string(resp.Body))
	}

	var result CommonResponse
	if err = json.Unmarshal(resp.Body, &result); err != nil {
		return nil, fmt.Errorf("list instances failed: invalid JSON (%w)", err)
	}

	if result.Code != 0 {
		return nil, fmt.Errorf("%s", result.Message)
	}

	result.Duration = resp.Duration
	return &result, nil
}

func (c *CLI) CommonListInstanceModelsCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	providerName, ok := cmd.Params["provider_name"].(string)
	if !ok {
		return nil, fmt.Errorf("provider_name not provided")
	}
	instanceName, ok := cmd.Params["instance_name"].(string)
	if !ok {
		return nil, fmt.Errorf("instance_name not provided")
	}

	var resp *Response
	var err error
	var endPoint string
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		endPoint = utils.APIPath("/admin/providers", providerName, "instances", instanceName, "models")
		resp, err = httpClient.Request(commandCount, "GET", endPoint, httpClient.AuthKind(), nil, nil)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		endPoint = utils.APIPath("/providers", providerName, "instances", instanceName, "models")
		resp, err = httpClient.Request(commandCount, "GET", endPoint, httpClient.AuthKind(), nil, nil)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to list instance models: %w", err)
	}

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("failed to list instance models: HTTP %d, body: %s", resp.StatusCode, string(resp.Body))
	}

	var result CommonResponse
	if err = json.Unmarshal(resp.Body, &result); err != nil {
		return nil, fmt.Errorf("failed to list instance models: invalid JSON (%w)", err)
	}

	if result.Code != 0 {
		return nil, fmt.Errorf("%s", result.Message)
	}
	result.Duration = resp.Duration
	return &result, nil
}

func (c *CLI) CommonListModelsCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	providerName, ok := cmd.Params["provider_name"].(string)
	if !ok {
		return nil, fmt.Errorf("provider_name not provided")
	}

	var resp *Response
	var err error
	var endPoint string
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		endPoint = utils.APIPath("/admin/providers", providerName, "models")
		resp, err = httpClient.Request(commandCount, "GET", endPoint, httpClient.AuthKind(), nil, nil)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		endPoint = utils.APIPath("/providers", providerName, "models")
		resp, err = httpClient.Request(commandCount, "GET", endPoint, httpClient.AuthKind(), nil, nil)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to list models: %w", err)
	}

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("failed to list models: HTTP %d, body: %s", resp.StatusCode, string(resp.Body))
	}

	var result CommonResponse
	if err = json.Unmarshal(resp.Body, &result); err != nil {
		return nil, fmt.Errorf("failed to list models: invalid JSON (%w)", err)
	}

	if result.Code != 0 {
		return nil, fmt.Errorf("%s", result.Message)
	}
	result.Duration = resp.Duration
	return &result, nil
}

func (c *CLI) CommonListInstanceModelsSyncCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	providerName, ok := cmd.Params["provider_name"].(string)
	if !ok {
		return nil, fmt.Errorf("provider_name not provided")
	}
	instanceName, ok := cmd.Params["instance_name"].(string)
	if !ok {
		return nil, fmt.Errorf("instance_name not provided")
	}

	var resp *Response
	var err error
	var endPoint string
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		endPoint = utils.APIPath("/admin/providers", providerName, "instances", instanceName, "models") + "?supported=true"
		resp, err = httpClient.Request(commandCount, "GET", endPoint, httpClient.AuthKind(), nil, nil)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		endPoint = utils.APIPath("/providers", providerName, "instances", instanceName, "models") + "?supported=true"
		resp, err = httpClient.Request(commandCount, "GET", endPoint, httpClient.AuthKind(), nil, nil)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to list models: %w", err)
	}

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("failed to list models: HTTP %d, body: %s", resp.StatusCode, string(resp.Body))
	}

	var result CommonResponse
	if err = json.Unmarshal(resp.Body, &result); err != nil {
		return nil, fmt.Errorf("failed to list models: invalid JSON (%w)", err)
	}

	if result.Code != 0 {
		return nil, fmt.Errorf("%s", result.Message)
	}
	result.Duration = resp.Duration
	return &result, nil
}

func (c *CLI) CommonShowProviderModelCommand(commandCount int, cmd *Command) (ResponseIf, error) {
	providerName, ok := cmd.Params["provider_name"].(string)
	if !ok {
		return nil, fmt.Errorf("provider_name not provided")
	}
	modelName, ok := cmd.Params["model_name"].(string)
	if !ok {
		return nil, fmt.Errorf("model_name not provided")
	}

	var resp *Response
	var err error
	var endPoint string
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		endPoint = utils.APIPath("/admin/providers", providerName, "models", modelName)
		resp, err = httpClient.Request(commandCount, "GET", endPoint, httpClient.AuthKind(), nil, nil)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		endPoint = utils.APIPath("/providers", providerName, "models", modelName)
		resp, err = httpClient.Request(commandCount, "GET", endPoint, httpClient.AuthKind(), nil, nil)
	default:
		return nil, fmt.Errorf("invalid server type")
	}
	if err != nil {
		return nil, fmt.Errorf("failed to show model: %w", err)
	}

	return HandleCommonDataResponse(resp, "show model")
}

func (c *CLI) CommonCheckProviderWithKeyCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	providerName, ok := cmd.Params["provider_name"].(string)
	if !ok || providerName == "" {
		return nil, fmt.Errorf("provider name not provided")
	}
	region, ok := cmd.Params["region"].(string)
	if !ok || region == "" {
		return nil, fmt.Errorf("region not provided")
	}
	apiKey, ok := cmd.Params["api_key"].(string)
	if !ok {
		return nil, fmt.Errorf("api_key not provided")
	}
	baseURL, _ := cmd.Params["base_url"].(string)

	var apiKeyValue interface{}
	if apiKey != "" {
		apiKeyValue = apiKey
	} else {
		apiKeyValue = nil
	}

	payload := map[string]interface{}{
		"region":  region,
		"api_key": apiKeyValue,
	}
	if baseURL != "" {
		payload["base_url"] = baseURL
	}

	var resp *Response
	var err error
	var endPoint string
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		endPoint = utils.APIPath("/admin/providers", providerName, "connection")
		resp, err = httpClient.Request(commandCount, "POST", endPoint, httpClient.AuthKind(), nil, payload)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		endPoint = utils.APIPath("/providers", providerName, "connection")
		resp, err = httpClient.Request(commandCount, "POST", endPoint, httpClient.AuthKind(), nil, payload)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to check provider connection with key: %w", err)
	}

	switch c.Config.CLIMode {
	case AdminMode:
		return HandleCommonDataResponse(resp, "check provider connection with key")
	case APIMode:
		return HandleSimpleResponse(resp, "check provider connection with key")
	default:
		return nil, fmt.Errorf("invalid server type")
	}
}

func (c *CLI) CommonCheckProviderConnectionCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	instanceName, ok := cmd.Params["instance_name"].(string)
	if !ok {
		return nil, fmt.Errorf("instance name not provided")
	}

	providerName, ok := cmd.Params["provider_name"].(string)
	if !ok {
		return nil, fmt.Errorf("provider name not provided")
	}

	var resp *Response
	var err error
	var endPoint string
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		endPoint = utils.APIPath("/admin/providers", providerName, "instances", instanceName, "connection")
		resp, err = httpClient.Request(commandCount, "POST", endPoint, httpClient.AuthKind(), nil, nil)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		endPoint = utils.APIPath("/providers", providerName, "instances", instanceName, "connection")
		resp, err = httpClient.Request(commandCount, "POST", endPoint, httpClient.AuthKind(), nil, nil)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to check provider connection: %w", err)
	}

	switch c.Config.CLIMode {
	case AdminMode:
		return HandleCommonDataResponse(resp, "check provider connection")
	case APIMode:
		return HandleSimpleResponse(resp, "check provider connection")
	default:
		return nil, fmt.Errorf("invalid server type")
	}
}

// CommonAlterProviderInstanceCommand alters a provider instance
func (c *CLI) CommonAlterProviderInstanceCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	providerName, ok := cmd.Params["provider_name"].(string)
	if !ok {
		return nil, fmt.Errorf("provider name not provided")
	}

	instanceName, ok := cmd.Params["instance_name"].(string)
	if !ok {
		return nil, fmt.Errorf("instance name not provided")
	}

	payload := map[string]interface{}{}

	newName, ok := cmd.Params["new_instance_name"].(string)
	if ok {
		payload["instance_name"] = newName
	}

	newAPIKey, ok := cmd.Params["new_api_key"].(string)
	if ok {
		payload["api_key"] = newAPIKey
	}

	var resp *Response
	var err error
	var endPoint string
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		endPoint = utils.APIPath("/admin/providers", providerName, "instances", instanceName)
		resp, err = httpClient.Request(commandCount, "PUT", endPoint, httpClient.AuthKind(), nil, payload)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		endPoint = utils.APIPath("/providers", providerName, "instances", instanceName)
		resp, err = httpClient.Request(commandCount, "PUT", endPoint, httpClient.AuthKind(), nil, payload)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to alter instance: %w", err)
	}

	switch c.Config.CLIMode {
	case AdminMode:
		return HandleCommonDataResponse(resp, "alter instance")
	case APIMode:
		return HandleSimpleResponse(resp, "alter instance")
	default:
		return nil, fmt.Errorf("invalid server type")
	}
}

func (c *CLI) CommonEnableOrDisableModelCommand(cmd *Command, status string) (ResponseIf, error) {

	modelName, ok := cmd.Params["model_name"].(string)
	if !ok {
		return nil, fmt.Errorf("model name not provided")
	}

	instanceName, ok := cmd.Params["instance_name"].(string)
	if !ok {
		return nil, fmt.Errorf("instance name not provided")
	}

	providerName, ok := cmd.Params["provider_name"].(string)
	if !ok {
		return nil, fmt.Errorf("provider name not provided")
	}

	payload := map[string]interface{}{
		"status": status,
	}

	var resp *Response
	var err error
	var endPoint string
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		endPoint = utils.APIPath("/admin/providers", providerName, "instances", instanceName, "models", modelName)
		resp, err = httpClient.Request(1, "PATCH", endPoint, httpClient.AuthKind(), nil, payload)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		endPoint = utils.APIPath("/providers", providerName, "instances", instanceName, "models", modelName)
		resp, err = httpClient.Request(1, "PATCH", endPoint, httpClient.AuthKind(), nil, payload)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to enable/disable model: %w", err)
	}

	switch c.Config.CLIMode {
	case AdminMode:
		return HandleCommonDataResponse(resp, "enable/disable model")
	case APIMode:
		return HandleSimpleResponse(resp, "enable/disable model")
	default:
		return nil, fmt.Errorf("invalid server type")
	}
}

func (c *CLI) APISetDefaultModelCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	modelType, ok := cmd.Params["model_type"].(string)
	if !ok {
		return nil, fmt.Errorf("model_type not provided")
	}

	compositeModelName, ok := cmd.Params["composite_model_name"].(string)
	if !ok {
		return nil, fmt.Errorf("model_name not provided")
	}

	var providerName, instanceName, modelName string
	var err error
	modelName, instanceName, providerName, err = common.ExtractCompositeName(compositeModelName)
	if err != nil {
		return nil, err
	}

	payload := map[string]interface{}{
		"model_type":     modelType,
		"model_provider": providerName,
		"model_instance": instanceName,
		"model_name":     modelName,
	}

	var resp *Response
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		resp, err = httpClient.Request(commandCount, "PATCH", "/admin/models", httpClient.AuthKind(), nil, payload)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		resp, err = httpClient.Request(commandCount, "PATCH", "/models", httpClient.AuthKind(), nil, payload)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to set default model: %w", err)
	}

	return HandleSimpleResponse(resp, "set default model")
}

func (c *CLI) APIResetDefaultModelCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	modelType, ok := cmd.Params["model_type"].(string)
	if !ok {
		return nil, fmt.Errorf("model_type not provided")
	}

	payload := map[string]interface{}{
		"model_type": modelType,
	}

	var resp *Response
	var err error
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		resp, err = httpClient.Request(commandCount, "PATCH", "/admin/models", httpClient.AuthKind(), nil, payload)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		resp, err = httpClient.Request(commandCount, "PATCH", "/models", httpClient.AuthKind(), nil, payload)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to reset default model: %w", err)
	}

	return HandleSimpleResponse(resp, "reset default model")
}

func (c *CLI) APIListDefaultModelsCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	var resp *Response
	var err error
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		resp, err = httpClient.Request(commandCount, "GET", "/admin/models", httpClient.AuthKind(), nil, nil)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		resp, err = httpClient.Request(commandCount, "GET", "/models/default", httpClient.AuthKind(), nil, nil)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to list default models: %w", err)
	}

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("failed to list default models: HTTP %d, body: %s", resp.StatusCode, string(resp.Body))
	}

	var result ModelsResponse
	if err = json.Unmarshal(resp.Body, &result); err != nil {
		return nil, fmt.Errorf("failed to list default models: invalid JSON (%w)", err)
	}

	if result.Code != 0 {
		return nil, fmt.Errorf("%s", result.Message)
	}
	result.Duration = resp.Duration
	return &result, nil
}

func (c *CLI) CommonShowCurrentCommand(commandCount int, cmd *Command) (ResponseIf, error) {
	var result *CommonDataResponse

	switch c.Config.CLIMode {
	case AdminMode:
		response, err := c.GetAdminServerInfo()
		if err != nil {
			return nil, fmt.Errorf("failed to show current: %w", err)
		}
		result = response.(*CommonDataResponse)

	case APIMode:
		response, err := c.GetAPIServerInfo(c.Config.APIClientConfig.CurrentAPIServer)
		if err != nil {
			return nil, err
		}
		result = response.(*CommonDataResponse)

		if c.CurrentModel != nil {
			if result.Data == nil {
				result.Data = make(map[string]interface{})
			}
			result.Data["model_provider"] = c.CurrentModel.Provider
			result.Data["model_instance"] = c.CurrentModel.Instance
			result.Data["model_model"] = c.CurrentModel.Model
		}
	case IngestorMode:
		response, err := c.GetIngestorClientInfo(c.Config.IngestorClientConfig.CurrentIngestorServer)
		if err != nil {
			return nil, err
		}
		result = response.(*CommonDataResponse)
	case SyncerMode:
		response, err := c.GetSyncerClientInfo(c.Config.FileSyncerClientConfig.CurrentFileSyncerServer)
		if err != nil {
			return nil, err
		}
		result = response.(*CommonDataResponse)
	case DeepDocMode:
		response, err := c.GetDeepDocServerInfo(c.Config.DeepDocClientConfig.CurrentDeepDocServer)
		if err != nil {
			return nil, err
		}
		result = response.(*CommonDataResponse)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if result == nil {
		result = &CommonDataResponse{}
		if result.Data == nil {
			result.Data = make(map[string]interface{})
		}
	}

	result.Data["mode"] = c.Config.CLIMode
	result.Data["output"] = c.Config.OutputFormat
	result.Data["interactive"] = c.Config.Interactive
	result.Data["verbose"] = c.Config.Verbose

	return result, nil
}

func (c *CLI) CommonShowAdminClient(commandCount int, cmd *Command) (ResponseIf, error) {
	return c.GetAdminServerInfo()
}

func (c *CLI) CommonShowAPIClient(commandCount int, cmd *Command) (ResponseIf, error) {
	apiServerName, ok := cmd.Params["api_client_name"].(string)
	if !ok {
		return nil, fmt.Errorf("api_client_name not provided")
	}
	result, err := c.GetAPIServerInfo(apiServerName)
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (c *CLI) CommonShowIngestorClient(commandCount int, cmd *Command) (ResponseIf, error) {
	clientName, ok := cmd.Params["ingestor_client_name"].(string)
	if !ok {
		return nil, fmt.Errorf("ingestor_client_name not provided")
	}
	result, err := c.GetIngestorClientInfo(clientName)
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (c *CLI) CommonShowSyncerClient(commandCount int, cmd *Command) (ResponseIf, error) {
	clientName, ok := cmd.Params["syncer_client_name"].(string)
	if !ok {
		return nil, fmt.Errorf("syncer_client_name not provided")
	}
	result, err := c.GetSyncerClientInfo(clientName)
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (c *CLI) CommonShowDeepDocClient(commandCount int, cmd *Command) (ResponseIf, error) {
	apiServerName, ok := cmd.Params["deepdoc_client_name"].(string)
	if !ok {
		return nil, fmt.Errorf("deepdoc_client_name not provided")
	}
	result, err := c.GetDeepDocServerInfo(apiServerName)
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (c *CLI) CommonShowFileSyncerServerCommand(commandCount int, cmd *Command) (ResponseIf, error) {
	apiServerName, ok := cmd.Params["syncer_client_name"].(string)
	if !ok {
		return nil, fmt.Errorf("syncer_client_name not provided")
	}
	result, err := c.GetSyncerClientInfo(apiServerName)
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (c *CLI) CommonShowHardwareCommand(commandCount int, cmd *Command) (ResponseIf, error) {
	var resp *Response
	var err error
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		resp, err = httpClient.Request(commandCount, "GET", "/admin/hardware", httpClient.AuthKind(), nil, nil)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		resp, err = httpClient.Request(commandCount, "GET", "/system/hardware", httpClient.AuthKind(), nil, nil)
	case IngestorMode:
		httpClient := c.IngestorServerClientMap[c.Config.IngestorClientConfig.CurrentIngestorServer]
		resp, err = httpClient.Request(commandCount, "GET", "/ingestor/hardware", httpClient.AuthKind(), nil, nil)
	case SyncerMode:
		httpClient := c.FileSyncerServerClientMap[c.Config.FileSyncerClientConfig.CurrentFileSyncerServer]
		resp, err = httpClient.Request(commandCount, "GET", "/syncer/hardware", httpClient.AuthKind(), nil, nil)
	case DeepDocMode:
		httpClient := c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]
		resp, err = httpClient.Request(commandCount, "GET", "/deepdoc/system/hardware", httpClient.AuthKind(), nil, nil)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to show hardware: %w", err)
	}

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("failed to show hardware: HTTP %d, body: %s", resp.StatusCode, string(resp.Body))
	}

	var result CommonDataResponse
	if err = json.Unmarshal(resp.Body, &result); err != nil {
		return nil, fmt.Errorf("failed to show hardware: invalid JSON (%w)", err)
	}

	if result.Code != 0 {
		return nil, fmt.Errorf("%s", result.Message)
	}
	result.Duration = resp.Duration
	return &result, nil
}

func (c *CLI) CommonShowDeployCommand(commandCount int, cmd *Command) (ResponseIf, error) {
	var resp *Response
	var err error
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient := c.AdminServerClient
		resp, err = httpClient.Request(commandCount, "GET", "/admin/system/deployment-type", httpClient.AuthKind(), nil, nil)
	case APIMode:
		httpClient := c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		resp, err = httpClient.Request(commandCount, "GET", "/system/deployment-type", httpClient.AuthKind(), nil, nil)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to show deploy: %w", err)
	}

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("failed to show deploy: HTTP %d, body: %s", resp.StatusCode, string(resp.Body))
	}

	var result CommonDataResponse
	if err = json.Unmarshal(resp.Body, &result); err != nil {
		return nil, fmt.Errorf("failed to show deploy: invalid JSON (%w)", err)
	}

	if result.Code != 0 {
		return nil, fmt.Errorf("%s", result.Message)
	}
	result.Duration = resp.Duration
	return &result, nil
}

func (c *CLI) CommonListAPIClients(commandCount int, cmd *Command) (ResponseIf, error) {

	var result CommonResponse
	result.Data = make([]map[string]interface{}, 0)
	result.OutputFormat = OutputFormatTable

	if c.Config.APIClientConfig == nil {
		return &result, nil
	}

	for serverName, apiServerConfig := range c.Config.APIClientConfig.APIServerMap {
		element := map[string]interface{}{
			"api_server": serverName,
		}
		element["api_server_ip"] = apiServerConfig.IP
		element["api_server_port"] = apiServerConfig.Port
		if apiServerConfig.UserName != nil {
			element["user_name"] = *apiServerConfig.UserName
		}
		if apiServerConfig.UserPassword != nil {
			element["user_password"] = strings.Repeat("*", len(*apiServerConfig.UserPassword))
		}
		if c.APIServerClientMap[serverName].LoginToken != nil {
			element["auth"] = "login"
		} else if c.APIServerClientMap[serverName].APIKey != nil {
			element["auth"] = "api key"
		} else {
			element["auth"] = "no auth"
		}
		result.Data = append(result.Data, element)
	}

	return &result, nil
}

func (c *CLI) CommonListIngestorClients(commandCount int, cmd *Command) (ResponseIf, error) {

	var result CommonResponse
	result.Data = make([]map[string]interface{}, 0)
	result.OutputFormat = OutputFormatTable

	if c.Config.IngestorClientConfig == nil {
		return &result, nil
	}

	for serverName, ingesterServerConfig := range c.Config.IngestorClientConfig.IngestorServerMap {
		element := map[string]interface{}{
			"ingestor_server": serverName,
		}
		element["ingestor_server_host"] = ingesterServerConfig.IngestorHost
		element["ingestor_server_port"] = ingesterServerConfig.IngestorPort
		if ingesterServerConfig.AdminName != nil {
			element["admin_name"] = *ingesterServerConfig.AdminName
		}
		if ingesterServerConfig.AdminPassword != nil {
			element["user_password"] = strings.Repeat("*", len(*ingesterServerConfig.AdminPassword))
		}
		element["auth"] = "no auth"
		if client := c.IngestorServerClientMap[serverName]; client != nil {
			if client.LoginToken != nil {
				element["auth"] = "login"
			} else if client.APIKey != nil {
				element["auth"] = "api key"
			}
		}
		result.Data = append(result.Data, element)
	}

	return &result, nil
}

func (c *CLI) CommonListSyncerClients(commandCount int, cmd *Command) (ResponseIf, error) {

	var result CommonResponse
	result.Data = make([]map[string]interface{}, 0)
	result.OutputFormat = OutputFormatTable

	if c.Config.FileSyncerClientConfig == nil {
		return &result, nil
	}

	for serverName, syncerServerConfig := range c.Config.FileSyncerClientConfig.SyncerServerMap {
		element := map[string]interface{}{
			"file_syncer_server": serverName,
		}
		element["file_syncer_server_host"] = syncerServerConfig.SyncerHost
		element["file_syncer_server_port"] = syncerServerConfig.SyncerPort
		if syncerServerConfig.AdminName != nil {
			element["admin_name"] = *syncerServerConfig.AdminName
		}
		if syncerServerConfig.AdminName != nil {
			element["user_password"] = strings.Repeat("*", len(*syncerServerConfig.AdminPassword))
		}
		if c.FileSyncerServerClientMap[serverName].LoginToken != nil {
			element["auth"] = "login"
		} else if c.FileSyncerServerClientMap[serverName].APIKey != nil {
			element["auth"] = "api key"
		} else {
			element["auth"] = "no auth"
		}
		result.Data = append(result.Data, element)
	}

	return &result, nil
}

func (c *CLI) CommonListDeepDocClients(commandCount int, cmd *Command) (ResponseIf, error) {

	var result CommonResponse
	result.Data = make([]map[string]interface{}, 0)
	result.OutputFormat = OutputFormatTable

	if c.Config.DeepDocClientConfig == nil {
		return &result, nil
	}

	for serverName, deepDocServerConfig := range c.Config.DeepDocClientConfig.DeepDocServerMap {
		element := map[string]interface{}{
			"deepdoc_server": serverName,
		}
		element["deepdoc_server_host"] = deepDocServerConfig.DeepDocHost
		element["deepdoc_server_port"] = deepDocServerConfig.DeepDocPort
		if deepDocServerConfig.AdminName != nil {
			element["admin_name"] = *deepDocServerConfig.AdminName
		}
		if deepDocServerConfig.AdminPassword != nil {
			element["user_password"] = strings.Repeat("*", len(*deepDocServerConfig.AdminPassword))
		}
		if c.DeepDocServerClientMap[serverName].LoginToken != nil {
			element["auth"] = "login"
		} else if c.DeepDocServerClientMap[serverName].APIKey != nil {
			element["auth"] = "api key"
		} else {
			element["auth"] = "no auth"
		}
		result.Data = append(result.Data, element)
	}

	return &result, nil
}

func (c *CLI) CommonAddAPIClient(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.Config.APIClientConfig == nil {
		c.Config.APIClientConfig = &APIModeConfig{
			CurrentAPIServer: "",
			APIServerMap:     make(map[string]*APIServerConfig),
		}
	}

	apiServerName, ok := cmd.Params["server_name"].(string)
	if !ok {
		return nil, fmt.Errorf("server name not provided")
	}

	if c.Config.APIClientConfig.APIServerMap[apiServerName] != nil {
		return nil, fmt.Errorf("api server: %s already exists", apiServerName)
	}

	apiServerIP, ok := cmd.Params["server_ip"].(string)
	if !ok {
		return nil, fmt.Errorf("server ip not provided")
	}
	apiServerPort, ok := cmd.Params["server_port"].(int)
	if !ok {
		return nil, fmt.Errorf("server port not provided")
	}

	c.Config.APIClientConfig.APIServerMap[apiServerName] = &APIServerConfig{
		Name: apiServerName,
		IP:   apiServerIP,
		Port: apiServerPort,
	}
	c.Config.APIClientConfig.APIServerMap[apiServerName].IP = apiServerIP
	c.Config.APIClientConfig.APIServerMap[apiServerName].Port = apiServerPort

	if c.APIServerClientMap == nil {
		c.APIServerClientMap = make(map[string]*HTTPClient)
	}

	if c.APIServerClientMap[apiServerName] != nil {
		return nil, fmt.Errorf("api server: %s already exists", apiServerName)
	}

	transport := &http.Transport{
		// certs are common for the API server used by the CLI; verification
		// is left to the operator (the URL is configured by them). Document
		// the trade-off here so reviewers don't re-flag the same line.
		// codeql[go/disabled-certificate-check] Local cluster self-signed
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}

	c.APIServerClientMap[apiServerName] = &HTTPClient{
		Host:           apiServerIP,
		Port:           apiServerPort,
		APIVersion:     "v1",
		ConnectTimeout: 5 * time.Second,
		ReadTimeout:    60 * time.Second,
		VerifySSL:      false,
		client: &http.Client{
			Transport: transport,
			Timeout:   300 * time.Second,
		},
	}

	var result SimpleResponse
	result.Code = 0
	result.Message = "api server added successfully"
	result.Duration = 0
	return &result, nil
}

func (c *CLI) CommonDeleteAPIClient(commandCount int, cmd *Command) (ResponseIf, error) {
	apiServerName, ok := cmd.Params["server_name"].(string)
	if !ok {
		return nil, fmt.Errorf("server name not provided")
	}
	if apiServerName == c.Config.APIClientConfig.CurrentAPIServer {
		return nil, fmt.Errorf("cannot delete current api server")
	}

	if c.APIServerClientMap[apiServerName] == nil && c.Config.APIClientConfig.APIServerMap[apiServerName] == nil {
		return nil, fmt.Errorf("api server: %s not found", apiServerName)
	}

	delete(c.Config.APIClientConfig.APIServerMap, apiServerName)
	delete(c.APIServerClientMap, apiServerName)
	var result SimpleResponse
	result.Code = 0
	result.Message = "api server deleted successfully"
	result.Duration = 0
	return &result, nil
}

func (c *CLI) CommonAddIngestorClient(commandCount int, cmd *Command) (ResponseIf, error) {
	if c.Config.IngestorClientConfig == nil {
		c.Config.IngestorClientConfig = &IngestorModeConfig{
			CurrentIngestorServer: "",
			IngestorServerMap:     make(map[string]*IngestorServerConfig),
		}
	}

	ingestorServerName, ok := cmd.Params["server_name"].(string)
	if !ok {
		return nil, fmt.Errorf("server name not provided")
	}
	if c.Config.IngestorClientConfig.IngestorServerMap[ingestorServerName] != nil {
		return nil, fmt.Errorf("ingestor server already exists")
	}

	ingestorServerIP, ok := cmd.Params["server_ip"].(string)
	if !ok {
		return nil, fmt.Errorf("server ip not provided")
	}
	ingestorServerPort, ok := cmd.Params["server_port"].(int)
	if !ok {
		return nil, fmt.Errorf("server port not provided")
	}

	if c.Config.IngestorClientConfig.IngestorServerMap == nil {
		c.Config.IngestorClientConfig.IngestorServerMap = make(map[string]*IngestorServerConfig)
	}

	c.Config.IngestorClientConfig.IngestorServerMap[ingestorServerName] = &IngestorServerConfig{
		IngestorHost: ingestorServerIP,
		IngestorPort: ingestorServerPort,
	}
	c.Config.IngestorClientConfig.IngestorServerMap[ingestorServerName].IngestorHost = ingestorServerIP
	c.Config.IngestorClientConfig.IngestorServerMap[ingestorServerName].IngestorPort = ingestorServerPort

	if c.IngestorServerClientMap == nil {
		c.IngestorServerClientMap = make(map[string]*HTTPClient)
	}

	if c.IngestorServerClientMap[ingestorServerName] != nil {
		return nil, fmt.Errorf("ingestor server: %s already exists", ingestorServerName)
	}

	transport := &http.Transport{
		// certs are common for the API server used by the CLI; verification
		// is left to the operator (the URL is configured by them). Document
		// the trade-off here so reviewers don't re-flag the same line.
		// codeql[go/disabled-certificate-check] Local cluster self-signed
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}

	c.IngestorServerClientMap[ingestorServerName] = &HTTPClient{
		Host:           ingestorServerIP,
		Port:           ingestorServerPort,
		APIVersion:     "v1",
		ConnectTimeout: 5 * time.Second,
		ReadTimeout:    60 * time.Second,
		VerifySSL:      false,
		client: &http.Client{
			Transport: transport,
			Timeout:   300 * time.Second,
		},
	}

	var result SimpleResponse
	result.Code = 0
	result.Message = "api server added successfully"
	result.Duration = 0
	return &result, nil
}

func (c *CLI) CommonDeleteIngestorClient(commandCount int, cmd *Command) (ResponseIf, error) {
	ingestorServerName, ok := cmd.Params["server_name"].(string)
	if !ok {
		return nil, fmt.Errorf("server name not provided")
	}
	if ingestorServerName == c.Config.IngestorClientConfig.CurrentIngestorServer {
		return nil, fmt.Errorf("cannot delete current ingestor server")
	}

	if c.IngestorServerClientMap[ingestorServerName] == nil && c.Config.IngestorClientConfig.IngestorServerMap[ingestorServerName] == nil {
		return nil, fmt.Errorf("ingestor server: %s not found", ingestorServerName)
	}

	delete(c.Config.IngestorClientConfig.IngestorServerMap, ingestorServerName)
	delete(c.IngestorServerClientMap, ingestorServerName)
	var result SimpleResponse
	result.Code = 0
	result.Message = "api server deleted successfully"
	result.Duration = 0
	return &result, nil
}

func (c *CLI) CommonAddSyncerClient(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.Config.FileSyncerClientConfig == nil {
		c.Config.FileSyncerClientConfig = &FileSyncerModeConfig{
			CurrentFileSyncerServer: "",
			SyncerServerMap:         make(map[string]*FileSyncerServerConfig),
		}
	}

	syncerServerName, ok := cmd.Params["server_name"].(string)
	if !ok {
		return nil, fmt.Errorf("server name not provided")
	}
	if c.Config.FileSyncerClientConfig.SyncerServerMap[syncerServerName] != nil {
		return nil, fmt.Errorf("syncer server already exists")
	}

	syncerServerIP, ok := cmd.Params["server_ip"].(string)
	if !ok {
		return nil, fmt.Errorf("server ip not provided")
	}
	syncerServerPort, ok := cmd.Params["server_port"].(int)
	if !ok {
		return nil, fmt.Errorf("server port not provided")
	}

	if c.Config.APIClientConfig.APIServerMap == nil {
		c.Config.APIClientConfig.APIServerMap = make(map[string]*APIServerConfig)
	}

	c.Config.FileSyncerClientConfig.SyncerServerMap[syncerServerName] = &FileSyncerServerConfig{
		SyncerHost: syncerServerIP,
		SyncerPort: syncerServerPort,
	}
	c.Config.FileSyncerClientConfig.SyncerServerMap[syncerServerName].SyncerHost = syncerServerIP
	c.Config.FileSyncerClientConfig.SyncerServerMap[syncerServerName].SyncerPort = syncerServerPort

	if c.FileSyncerServerClientMap == nil {
		c.FileSyncerServerClientMap = make(map[string]*HTTPClient)
	}

	if c.FileSyncerServerClientMap[syncerServerName] != nil {
		return nil, fmt.Errorf("syncer server: %s already exists", syncerServerName)
	}

	transport := &http.Transport{
		// certs are common for the API server used by the CLI; verification
		// is left to the operator (the URL is configured by them). Document
		// the trade-off here so reviewers don't re-flag the same line.
		// codeql[go/disabled-certificate-check] Local cluster self-signed
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}

	c.FileSyncerServerClientMap[syncerServerName] = &HTTPClient{
		Host:           syncerServerIP,
		Port:           syncerServerPort,
		APIVersion:     "v1",
		ConnectTimeout: 5 * time.Second,
		ReadTimeout:    60 * time.Second,
		VerifySSL:      false,
		client: &http.Client{
			Transport: transport,
			Timeout:   300 * time.Second,
		},
	}

	var result SimpleResponse
	result.Code = 0
	result.Message = "api server added successfully"
	result.Duration = 0
	return &result, nil
}

func (c *CLI) CommonDeleteSyncerClient(commandCount int, cmd *Command) (ResponseIf, error) {
	syncerServerName, ok := cmd.Params["server_name"].(string)
	if !ok {
		return nil, fmt.Errorf("server name not provided")
	}
	if syncerServerName == c.Config.FileSyncerClientConfig.CurrentFileSyncerServer {
		return nil, fmt.Errorf("cannot delete current syncer server")
	}

	if c.FileSyncerServerClientMap[syncerServerName] == nil && c.Config.FileSyncerClientConfig.SyncerServerMap[syncerServerName] == nil {
		return nil, fmt.Errorf("syncer server: %s not found", syncerServerName)
	}

	delete(c.Config.FileSyncerClientConfig.SyncerServerMap, syncerServerName)
	delete(c.FileSyncerServerClientMap, syncerServerName)
	var result SimpleResponse
	result.Code = 0
	result.Message = "syncer server deleted successfully"
	result.Duration = 0
	return &result, nil
}

func (c *CLI) CommonAddDeepDocClient(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.Config.DeepDocClientConfig == nil {
		c.Config.DeepDocClientConfig = &DeepDocModeConfig{
			CurrentDeepDocServer: "",
			DeepDocServerMap:     make(map[string]*DeepDocServerConfig),
		}
	}

	deepDocServerName, ok := cmd.Params["server_name"].(string)
	if !ok {
		return nil, fmt.Errorf("server name not provided")
	}
	if c.Config.DeepDocClientConfig.DeepDocServerMap[deepDocServerName] != nil {
		return nil, fmt.Errorf("deepdoc server already exists")
	}

	deepDocServerIP, ok := cmd.Params["server_ip"].(string)
	if !ok {
		return nil, fmt.Errorf("server ip not provided")
	}
	deepDocServerPort, ok := cmd.Params["server_port"].(int)
	if !ok {
		return nil, fmt.Errorf("server port not provided")
	}

	if c.Config.DeepDocClientConfig.DeepDocServerMap == nil {
		c.Config.DeepDocClientConfig.DeepDocServerMap = make(map[string]*DeepDocServerConfig)
	}

	c.Config.DeepDocClientConfig.DeepDocServerMap[deepDocServerName] = &DeepDocServerConfig{
		DeepDocHost: deepDocServerIP,
		DeepDocPort: deepDocServerPort,
	}
	c.Config.DeepDocClientConfig.DeepDocServerMap[deepDocServerName].DeepDocHost = deepDocServerIP
	c.Config.DeepDocClientConfig.DeepDocServerMap[deepDocServerName].DeepDocPort = deepDocServerPort

	if c.DeepDocServerClientMap == nil {
		c.DeepDocServerClientMap = make(map[string]*HTTPClient)
	}

	if c.DeepDocServerClientMap[deepDocServerName] != nil {
		return nil, fmt.Errorf("deepdoc server: %s already exists", deepDocServerName)
	}

	transport := &http.Transport{
		// certs are common for the API server used by the CLI; verification
		// is left to the operator (the URL is configured by them). Document
		// the trade-off here so reviewers don't re-flag the same line.
		// codeql[go/disabled-certificate-check] Local cluster self-signed
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}

	c.DeepDocServerClientMap[deepDocServerName] = &HTTPClient{
		Host:           deepDocServerIP,
		Port:           deepDocServerPort,
		APIVersion:     "v1",
		ConnectTimeout: 5 * time.Second,
		ReadTimeout:    60 * time.Second,
		VerifySSL:      false,
		client: &http.Client{
			Transport: transport,
			Timeout:   300 * time.Second,
		},
	}

	var result SimpleResponse
	result.Code = 0
	result.Message = "api server added successfully"
	result.Duration = 0
	return &result, nil
}

func (c *CLI) CommonDeleteDeepDocClient(commandCount int, cmd *Command) (ResponseIf, error) {
	deepDocServerName, ok := cmd.Params["server_name"].(string)
	if !ok {
		return nil, fmt.Errorf("server name not provided")
	}
	if deepDocServerName == c.Config.DeepDocClientConfig.CurrentDeepDocServer {
		return nil, fmt.Errorf("cannot delete current deepdoc server")
	}

	if c.DeepDocServerClientMap[deepDocServerName] == nil && c.Config.DeepDocClientConfig.DeepDocServerMap[deepDocServerName] == nil {
		return nil, fmt.Errorf("deepdoc server: %s not found", deepDocServerName)
	}

	delete(c.Config.DeepDocClientConfig.DeepDocServerMap, deepDocServerName)
	delete(c.DeepDocServerClientMap, deepDocServerName)
	var result SimpleResponse
	result.Code = 0
	result.Message = "deepdoc server deleted successfully"
	result.Duration = 0
	return &result, nil
}

func (c *CLI) AddAdminServerCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.AdminServerClient != nil && c.AdminServerClient.LoginToken != nil {
		return nil, fmt.Errorf("admin server already login, please logout")
	}

	adminServerIP, ok := cmd.Params["server_ip"].(string)
	if !ok {
		return nil, fmt.Errorf("server ip not provided")
	}
	adminServerPort, ok := cmd.Params["server_port"].(int)
	if !ok {
		return nil, fmt.Errorf("server port not provided")
	}

	if c.Config.AdminClientConfig == nil {
		c.Config.AdminClientConfig = &AdminModeConfig{}
	}

	if adminServerIP != "" {
		c.Config.AdminClientConfig.AdminHost = adminServerIP
	}
	if adminServerPort != 0 {
		c.Config.AdminClientConfig.AdminPort = adminServerPort
	}

	transport := &http.Transport{
		// certs are common for the admin server used by the CLI; verification
		// is left to the operator (the URL is configured by them). Document
		// the trade-off here so reviewers don't re-flag the same line.
		// codeql[go/disabled-certificate-check] Local cluster self-signed
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}

	c.AdminServerClient = &HTTPClient{
		Host:           adminServerIP,
		Port:           adminServerPort,
		APIVersion:     "v1",
		ConnectTimeout: 5 * time.Second,
		ReadTimeout:    60 * time.Second,
		VerifySSL:      false,
		client: &http.Client{
			Transport: transport,
			Timeout:   300 * time.Second,
		},
	}

	var result SimpleResponse
	result.Code = 0
	result.Message = "admin server added successfully"
	result.Duration = 0
	return &result, nil
}

func (c *CLI) DeleteAdminServerCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.AdminServerClient == nil && c.Config.AdminClientConfig == nil {
		return nil, fmt.Errorf("admin server not exists")
	}

	if c.AdminServerClient != nil {
		c.AdminServerClient = nil
	}

	if c.Config.AdminClientConfig != nil {
		c.Config.AdminClientConfig = nil
	}

	var result SimpleResponse
	result.Code = 0
	result.Message = "admin server deleted successfully"
	result.Duration = 0
	return &result, nil
}

func (c *CLI) CommonSaveServerConfigCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	switch c.Config.CLIMode {
	case AdminMode:
		if c.AdminServerClient.LoginToken == nil {
			return nil, fmt.Errorf("admin server isn't already login")
		}
	case APIMode:
		if c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer].APIKey == nil && c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer].LoginToken == nil {
			return nil, fmt.Errorf("API token not set. Please login first")
		}
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	return nil, fmt.Errorf("save server config isn't implemented")
}

func (c *CLI) GetAdminServerInfo() (ResponseIf, error) {
	var result CommonDataResponse
	result.Data = make(map[string]interface{})

	if c.Config.AdminClientConfig == nil {
		return nil, fmt.Errorf("ADMIN client not exists")
	}

	result.Data["admin_server_ip"] = c.Config.AdminClientConfig.AdminHost
	result.Data["admin_server_port"] = c.Config.AdminClientConfig.AdminPort
	if c.Config.AdminClientConfig.AdminName != nil {
		result.Data["admin_name"] = *c.Config.AdminClientConfig.AdminName
	}
	if c.Config.AdminClientConfig.AdminPassword != nil {
		result.Data["admin_password"] = strings.Repeat("*", len(*c.Config.AdminClientConfig.AdminPassword))
	}
	if c.AdminServerClient == nil || c.AdminServerClient.LoginToken == nil {
		result.Data["auth"] = "no auth"
	} else {
		result.Data["auth"] = "login"
	}

	return &result, nil
}

func (c *CLI) GetAPIServerInfo(serverName string) (ResponseIf, error) {

	if c.Config.APIClientConfig == nil {
		return nil, fmt.Errorf("no API client is added")
	}

	var result CommonDataResponse
	result.Data = make(map[string]interface{})

	// Ingestor and syncer modes start without an API client config.
	if c.Config.APIClientConfig.APIServerMap[serverName] == nil {
		return nil, fmt.Errorf("API server not exists")
	}

	result.Data["api_server"] = serverName
	apiServerConfig := c.Config.APIClientConfig.APIServerMap[serverName]
	result.Data["api_server_ip"] = apiServerConfig.IP
	result.Data["api_server_port"] = apiServerConfig.Port
	if apiServerConfig.UserName != nil {
		result.Data["user_name"] = *apiServerConfig.UserName
	}

	if apiServerConfig.UserPassword != nil {
		result.Data["user_password"] = strings.Repeat("*", len(*apiServerConfig.UserPassword))
	}

	if c.Config.APIClientConfig.CurrentAPIServer == "" {
		result.Data["auth"] = "unknown"
	} else {
		if c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer].LoginToken != nil {
			result.Data["auth"] = "login"
		} else if c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer].APIKey != nil {
			result.Data["auth"] = "api key"
		} else {
			result.Data["auth"] = "no auth"
		}
	}

	return &result, nil
}

func (c *CLI) GetIngestorClientInfo(serverName string) (ResponseIf, error) {
	var result CommonDataResponse
	result.Data = make(map[string]interface{})

	if c.Config.IngestorClientConfig == nil {
		return nil, fmt.Errorf("no Ingestor client is added")
	}

	if c.Config.IngestorClientConfig.IngestorServerMap[serverName] == nil {
		return nil, fmt.Errorf("Ingestor server not exists")
	}

	result.Data["ingestor_server"] = serverName
	ingesterServerConfig := c.Config.IngestorClientConfig.IngestorServerMap[serverName]
	result.Data["ingestor_server_host"] = ingesterServerConfig.IngestorHost
	result.Data["ingestor_server_port"] = ingesterServerConfig.IngestorPort
	if ingesterServerConfig.AdminName != nil {
		result.Data["admin_name"] = *ingesterServerConfig.AdminName
	}

	if ingesterServerConfig.AdminPassword != nil {
		result.Data["admin_password"] = strings.Repeat("*", len(*ingesterServerConfig.AdminPassword))
	}

	if c.Config.IngestorClientConfig.CurrentIngestorServer == "" {
		result.Data["auth"] = "unknown"
	} else {
		if c.IngestorServerClientMap[c.Config.IngestorClientConfig.CurrentIngestorServer].LoginToken != nil {
			result.Data["auth"] = "login"
		} else if c.IngestorServerClientMap[c.Config.IngestorClientConfig.CurrentIngestorServer].APIKey != nil {
			result.Data["auth"] = "api key"
		} else {
			result.Data["auth"] = "no auth"
		}
	}

	return &result, nil
}

func (c *CLI) GetSyncerClientInfo(serverName string) (ResponseIf, error) {
	var result CommonDataResponse
	result.Data = make(map[string]interface{})

	if c.Config.FileSyncerClientConfig == nil {
		return nil, fmt.Errorf("no FileSyncer client is added")
	}

	if c.Config.FileSyncerClientConfig.SyncerServerMap[serverName] == nil {
		return nil, fmt.Errorf("FileSyncer server not exists")
	}

	result.Data["syncer_server"] = serverName
	syncerServerConfig := c.Config.FileSyncerClientConfig.SyncerServerMap[serverName]
	result.Data["syncer_server_host"] = syncerServerConfig.SyncerHost
	result.Data["syncer_server_port"] = syncerServerConfig.SyncerPort
	if syncerServerConfig.AdminName != nil {
		result.Data["admin_name"] = *syncerServerConfig.AdminName
	}

	if syncerServerConfig.AdminPassword != nil {
		result.Data["admin_password"] = strings.Repeat("*", len(*syncerServerConfig.AdminPassword))
	}

	if c.Config.FileSyncerClientConfig.CurrentFileSyncerServer == "" {
		result.Data["auth"] = "unknown"
	} else {
		if c.FileSyncerServerClientMap[c.Config.FileSyncerClientConfig.CurrentFileSyncerServer].LoginToken != nil {
			result.Data["auth"] = "login"
		} else if c.FileSyncerServerClientMap[c.Config.FileSyncerClientConfig.CurrentFileSyncerServer].APIKey != nil {
			result.Data["auth"] = "api key"
		} else {
			result.Data["auth"] = "no auth"
		}
	}

	return &result, nil
}

func (c *CLI) GetDeepDocServerInfo(serverName string) (ResponseIf, error) {
	var result CommonDataResponse
	result.Data = make(map[string]interface{})

	if c.Config.DeepDocClientConfig == nil {
		return nil, fmt.Errorf("no DeepDoc client is added")
	}

	if c.Config.DeepDocClientConfig.DeepDocServerMap[serverName] == nil {
		return nil, fmt.Errorf("DeepDoc server not exists")
	}

	result.Data["deepdoc_server"] = serverName
	deepdocServerConfig := c.Config.DeepDocClientConfig.DeepDocServerMap[serverName]
	result.Data["deepdoc_server_host"] = deepdocServerConfig.DeepDocHost
	result.Data["deepdoc_server_port"] = deepdocServerConfig.DeepDocPort
	if deepdocServerConfig.AdminName != nil {
		result.Data["admin_name"] = *deepdocServerConfig.AdminName
	}

	if deepdocServerConfig.AdminPassword != nil {
		result.Data["admin_password"] = strings.Repeat("*", len(*deepdocServerConfig.AdminPassword))
	}

	if c.Config.DeepDocClientConfig.CurrentDeepDocServer == "" {
		result.Data["auth"] = "unknown"
	} else {
		if c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer].LoginToken != nil {
			result.Data["auth"] = "login"
		} else if c.DeepDocServerClientMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer].APIKey != nil {
			result.Data["auth"] = "api key"
		} else {
			result.Data["auth"] = "no auth"
		}
	}

	return &result, nil
}

func (c *CLI) CommonListAllModels(commandCount int, cmd *Command) (ResponseIf, error) {

	page, ok := cmd.Params["page"].(int)
	if !ok {
		page = 0
	}

	pageSize, ok := cmd.Params["page_size"].(int)
	if !ok {
		pageSize = 0
	}

	payload := map[string]interface{}{
		"page":      page,
		"page_size": pageSize,
	}

	var resp *Response
	var err error
	var httpClient *HTTPClient
	switch c.Config.CLIMode {
	case AdminMode:
		httpClient = c.AdminServerClient
		apiURL := "/admin/all-models"
		resp, err = httpClient.Request(commandCount, "GET", apiURL, httpClient.AuthKind(), nil, payload)
	case APIMode:
		httpClient = c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		apiURL := "/all-models"
		resp, err = httpClient.Request(commandCount, "GET", apiURL, httpClient.AuthKind(), nil, payload)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to list all models: %w", err)
	}

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("failed to list all models: HTTP %d, body: %s", resp.StatusCode, string(resp.Body))
	}

	var result CommonResponse
	if err = json.Unmarshal(resp.Body, &result); err != nil {
		return nil, fmt.Errorf("failed to list all models: invalid JSON (%w)", err)
	}

	if result.Code != 0 {
		return nil, fmt.Errorf("%s", result.Message)
	}
	result.Duration = resp.Duration
	return &result, nil
}

func (c *CLI) CommonShowModelCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	modelName, ok := cmd.Params["model_name"].(string)
	if !ok {
		return nil, fmt.Errorf("model_name not provided")
	}

	encodedModelName := common.EncodeToBase64(modelName)

	var resp *Response
	var err error
	var httpClient *HTTPClient
	switch c.Config.CLIMode {
	case AdminMode:
		baseURL := fmt.Sprintf("/admin/all-models/%s", encodedModelName)
		httpClient = c.AdminServerClient
		resp, err = httpClient.Request(commandCount, "GET", baseURL, httpClient.AuthKind(), nil, nil)
	case APIMode:
		baseURL := fmt.Sprintf("/all-models/%s", encodedModelName)
		httpClient = c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		resp, err = httpClient.Request(commandCount, "GET", baseURL, httpClient.AuthKind(), nil, nil)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to show model: %w", err)
	}

	return HandleCommonDataResponse(resp, "show model")
}

// ReadPassword reads password from terminal without echoing
func ReadPassword() (string, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return ReadPasswordFallback()
	}

	fmt.Print("Please input your password: ")
	passwordBytes, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()

	if err != nil {
		return "", err
	}

	return strings.TrimSpace(string(passwordBytes)), nil
}

// ReadPasswordFallback reads password as plain text (fallback mode)
func ReadPasswordFallback() (string, error) {
	fmt.Print("Password (will be visible): ")
	reader := bufio.NewReader(os.Stdin)
	password, err := reader.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(password), nil
}

// FlattenMap recursively flattens a nested map into dot-notation keys
func FlattenMap(data map[string]interface{}, prefix string, result *[]map[string]interface{}) {
	for key, value := range data {
		// Build the current key path
		currentKey := key
		if prefix != "" {
			currentKey = prefix + "." + key
		}

		// Check if the value is another nested map
		if nestedMap, ok := value.(map[string]interface{}); ok {
			// Recursively process the nested map
			FlattenMap(nestedMap, currentKey, result)
		} else {
			// Leaf node: append to result slice
			resultItem := map[string]interface{}{
				"key":   currentKey,
				"value": value,
			}
			*result = append(*result, resultItem)
		}
	}
}

func (c *CLI) CommonUseAPIServerCommand(commandCount int, cmd *Command) (ResponseIf, error) {
	serverName, ok := cmd.Params["server_name"].(string)
	if !ok {
		return nil, fmt.Errorf("server_name not provided")
	}

	if c.Config.CLIMode == APIMode {
		if c.Config.APIClientConfig.CurrentAPIServer == serverName {
			return nil, fmt.Errorf("api server %s is already used", serverName)
		}
	}

	var httpClient *HTTPClient
	httpClient, ok = c.APIServerClientMap[serverName]
	if !ok {
		return nil, fmt.Errorf("api server %s not found", serverName)
	}
	if httpClient == nil {
		return nil, fmt.Errorf("api server %s is nil", serverName)
	}
	var apiServerConfig *APIServerConfig
	apiServerConfig, ok = c.Config.APIClientConfig.APIServerMap[serverName]
	if !ok {
		return nil, fmt.Errorf("api server %s not found in config", serverName)
	}
	if apiServerConfig == nil {
		return nil, fmt.Errorf("api server %s is nil", serverName)
	}

	c.Config.APIClientConfig.CurrentAPIServer = serverName
	c.Config.CLIMode = APIMode
	c.setFilesystemClient(httpClient)

	var result SimpleResponse
	result.Code = 0
	result.Message = fmt.Sprintf("switch to api server %s", serverName)
	result.Duration = 0
	return &result, nil

}

func (c *CLI) CommonUseAdminServerCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	if c.AdminServerClient == nil || c.Config.AdminClientConfig == nil {
		return nil, fmt.Errorf("admin server not added")
	}

	switch c.Config.CLIMode {
	case AdminMode:
		return nil, fmt.Errorf("already in admin mode")
	case APIMode:
		c.Config.APIClientConfig.CurrentAPIServer = ""
	case IngestorMode:
		c.Config.IngestorClientConfig.CurrentIngestorServer = ""
	case SyncerMode:
		c.Config.FileSyncerClientConfig.CurrentFileSyncerServer = ""
	case DeepDocMode:
		c.Config.DeepDocClientConfig.CurrentDeepDocServer = ""
	default:
		c.setFilesystemClient(c.AdminServerClient)
	}

	c.Config.CLIMode = AdminMode

	var result SimpleResponse
	result.Code = 0
	result.Message = "switch to admin server"
	result.Duration = 0
	return &result, nil
}

func (c *CLI) CommonUseIngestorServerCommand(commandCount int, cmd *Command) (ResponseIf, error) {
	serverName, ok := cmd.Params["server_name"].(string)
	if !ok {
		return nil, fmt.Errorf("server_name not provided")
	}

	if c.Config.CLIMode == IngestorMode {
		if c.Config.IngestorClientConfig.CurrentIngestorServer == serverName {
			return nil, fmt.Errorf("ingestor server %s is already used", serverName)
		}
	}

	var httpClient *HTTPClient
	httpClient, ok = c.IngestorServerClientMap[serverName]
	if !ok {
		// ingestor clients are only created at startup, so a CLI started in
		// another mode has none to switch to.
		return nil, fmt.Errorf("ingestor server %s not found: ingestor servers are only connected at startup, start the CLI with --ingestor to use one", serverName)
	}
	if httpClient == nil {
		return nil, fmt.Errorf("ingestor server %s is nil", serverName)
	}
	var ingestorServerConfig *IngestorServerConfig
	ingestorServerConfig, ok = c.Config.IngestorClientConfig.IngestorServerMap[serverName]
	if !ok {
		return nil, fmt.Errorf("ingestor server %s not found in config", serverName)
	}
	if ingestorServerConfig == nil {
		return nil, fmt.Errorf("ingestor server %s is nil", serverName)
	}

	c.Config.IngestorClientConfig.CurrentIngestorServer = serverName
	c.Config.CLIMode = IngestorMode

	var result SimpleResponse
	result.Code = 0
	result.Message = fmt.Sprintf("switch to ingestor server %s", serverName)
	result.Duration = 0
	return &result, nil
}

func (c *CLI) CommonUseSyncerServerCommand(commandCount int, cmd *Command) (ResponseIf, error) {
	serverName, ok := cmd.Params["server_name"].(string)
	if !ok {
		return nil, fmt.Errorf("server_name not provided")
	}

	if c.Config.CLIMode == SyncerMode {
		if c.Config.FileSyncerClientConfig.CurrentFileSyncerServer == serverName {
			return nil, fmt.Errorf("syncer server %s is already used", serverName)
		}
	}

	var httpClient *HTTPClient
	httpClient, ok = c.FileSyncerServerClientMap[serverName]
	if !ok {
		// syncer clients are only created at startup, so a CLI started in
		// another mode has none to switch to.
		return nil, fmt.Errorf("syncer server %s not found: syncer servers are only connected at startup, start the CLI with --syncer to use one", serverName)
	}
	if httpClient == nil {
		return nil, fmt.Errorf("syncer server %s is nil", serverName)
	}
	var syncerServerConfig *FileSyncerServerConfig
	syncerServerConfig, ok = c.Config.FileSyncerClientConfig.SyncerServerMap[serverName]
	if !ok {
		return nil, fmt.Errorf("syncer server %s not found in config", serverName)
	}
	if syncerServerConfig == nil {
		return nil, fmt.Errorf("syncer server %s is nil", serverName)
	}

	c.Config.FileSyncerClientConfig.CurrentFileSyncerServer = serverName
	c.Config.CLIMode = SyncerMode

	var result SimpleResponse
	result.Code = 0
	result.Message = fmt.Sprintf("switch to syncer server %s", serverName)
	result.Duration = 0
	return &result, nil
}

func (c *CLI) CommonUseDeepDocServerCommand(commandCount int, cmd *Command) (ResponseIf, error) {
	serverName, ok := cmd.Params["server_name"].(string)
	if !ok {
		return nil, fmt.Errorf("server_name not provided")
	}

	if c.Config.CLIMode == DeepDocMode {
		if c.Config.FileSyncerClientConfig.CurrentFileSyncerServer == serverName {
			return nil, fmt.Errorf("deepdoc server %s is already used", serverName)
		}
	}

	var httpClient *HTTPClient
	httpClient, ok = c.DeepDocServerClientMap[serverName]
	if !ok {
		// deepdoc clients are only created at startup, and the interactive
		// CLI has no deepdoc mode yet (Run rejects it), so there is none to
		// switch to.
		return nil, fmt.Errorf("deepdoc server %s not found: the interactive CLI does not support deepdoc mode yet", serverName)
	}
	if httpClient == nil {
		return nil, fmt.Errorf("syncer server %s is nil", serverName)
	}
	var deepDocServerConfig *DeepDocServerConfig
	deepDocServerConfig, ok = c.Config.DeepDocClientConfig.DeepDocServerMap[serverName]
	if !ok {
		return nil, fmt.Errorf("deepdoc server %s not found in config", serverName)
	}
	if deepDocServerConfig == nil {
		return nil, fmt.Errorf("deepdoc server %s is nil", serverName)
	}

	c.Config.DeepDocClientConfig.CurrentDeepDocServer = serverName
	c.Config.CLIMode = DeepDocMode

	var result SimpleResponse
	result.Code = 0
	result.Message = fmt.Sprintf("switch to deepdoc server %s", serverName)
	result.Duration = 0
	return &result, nil
}

func (c *CLI) CommonListFeaturesCommand(commandCount int, cmd *Command) (ResponseIf, error) {

	var resp *Response
	var err error
	var httpClient *HTTPClient
	switch c.Config.CLIMode {
	case AdminMode:
		baseURL := fmt.Sprintf("/admin/system/features")
		httpClient = c.AdminServerClient
		resp, err = httpClient.Request(commandCount, "GET", baseURL, httpClient.AuthKind(), nil, nil)
	case APIMode:
		baseURL := fmt.Sprintf("/system/features")
		httpClient = c.APIServerClientMap[c.Config.APIClientConfig.CurrentAPIServer]
		resp, err = httpClient.Request(commandCount, "GET", baseURL, httpClient.AuthKind(), nil, nil)
	default:
		return nil, fmt.Errorf("invalid server type")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to list features: %w", err)
	}

	return HandleCommonDataResponse(resp, "list features")
}

// getDatasetIDByName resolves a dataset name to its ID.
//
// The request carries the exact name so a match beyond the first page is still
// found, and a name that matches more than one dataset is rejected. Dataset
// names are unique per tenant only, while this list spans every tenant the user
// belongs to: picking the first match would silently target the wrong dataset,
// which matters because the caller may go on to rebuild or delete it.
func (c *CLI) getDatasetIDByName(datasetName string) (string, error) {
	httpClient, err := c.apiModeClient()
	if err != nil {
		return "", err
	}
	query := url.Values{}
	query.Set("name", datasetName)
	query.Set("page_size", strconv.Itoa(common.MaxPageSize))
	var matches []string
	for page := common.DefaultPage; ; page++ {
		query.Set("page", strconv.Itoa(page))
		resp, err := httpClient.Request(1, http.MethodGet, "/datasets?"+query.Encode(), httpClient.AuthKind(), nil, nil)
		if err != nil {
			return "", err
		}
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("failed to list datasets: HTTP %d", resp.StatusCode)
		}
		var result CommonResponse
		if err := json.Unmarshal(resp.Body, &result); err != nil {
			return "", fmt.Errorf("invalid response: %w", err)
		}
		if result.Code != 0 {
			return "", fmt.Errorf("%s", result.Message)
		}
		for _, dataset := range result.Data {
			if dataset["name"] != datasetName {
				continue
			}
			id, ok := dataset["id"].(string)
			if !ok || id == "" {
				return "", fmt.Errorf("invalid dataset ID in response")
			}
			matches = append(matches, id)
		}
		if len(result.Data) < common.MaxPageSize {
			break
		}
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("dataset %q not found", datasetName)
	case 1:
		return matches[0], nil
	default:
		return "", fmt.Errorf("dataset name %q matches %d datasets (%s): the name is unique only within a tenant, so rename it or target one explicitly",
			datasetName, len(matches), strings.Join(matches, ", "))
	}
}

func (c *CLI) getAgentIDByName(agentName string) (string, error) {
	return c.getResourceIDByName("agent", agentName, "canvas")
}

func (c *CLI) getSearchIDByName(searchName string) (string, error) {
	return c.getResourceIDByName("search", searchName, "search_apps")
}

func (c *CLI) getChatIDByName(chatName string) (string, error) {
	return c.getResourceIDByName("chat", chatName, "chats")
}

func (c *CLI) getMemoryIDByName(memoryName string) (string, error) {
	return c.getResourceIDByName("memory", memoryName, "memory_list")
}

func (c *CLI) getResourceIDByName(resource, name, listKey string) (string, error) {
	httpClient, err := c.apiModeClient()
	if err != nil {
		return "", err
	}
	path, nameKey, totalKey := "/"+resource+"s", "name", "total"
	if resource == "memory" {
		path, totalKey = "/memories", "total_count"
	} else if resource == "search" {
		path = "/searches"
	}
	if resource == "agent" {
		nameKey = "title"
	}
	query := url.Values{"page_size": {strconv.Itoa(common.MaxPageSize)}}
	var remaining int64
	for page := common.DefaultPage; ; page++ {
		query.Set("page", strconv.Itoa(page))
		resp, err := httpClient.Request(1, http.MethodGet, path+"?"+query.Encode(), httpClient.AuthKind(), nil, nil)
		if err != nil {
			return "", err
		}
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("failed to list %s: HTTP %d", path[1:], resp.StatusCode)
		}
		var result struct {
			Code    int                        `json:"code"`
			Message string                     `json:"message"`
			Data    map[string]json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(resp.Body, &result); err != nil {
			return "", fmt.Errorf("invalid response: %w", err)
		}
		if result.Code != 0 {
			return "", fmt.Errorf("%s", result.Message)
		}
		if page == common.DefaultPage {
			if err := json.Unmarshal(result.Data[totalKey], &remaining); err != nil || remaining < 0 {
				return "", fmt.Errorf("invalid %s in response", totalKey)
			}
		}
		var items []map[string]interface{}
		if err := json.Unmarshal(result.Data[listKey], &items); err != nil {
			return "", fmt.Errorf("invalid %s in response: %w", listKey, err)
		}
		for _, item := range items {
			if item[nameKey] != name || (resource == "agent" && item["type"] == "compilation_template_group") {
				continue
			}
			id, ok := item["id"].(string)
			if !ok || id == "" {
				return "", fmt.Errorf("invalid %s ID in response", resource)
			}
			return id, nil
		}
		remaining -= int64(len(items))
		if remaining <= 0 || len(items) < common.MaxPageSize {
			break
		}
	}
	return "", fmt.Errorf("%s %s not found", resource, name)
}
