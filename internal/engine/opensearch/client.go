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
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"ragflow/internal/engine/internal/esoscommon"
	"ragflow/internal/engine/types"
	"ragflow/internal/server/config"
	"ragflow/internal/utility"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/opensearch-project/opensearch-go/v4"
	"github.com/opensearch-project/opensearch-go/v4/opensearchapi"
)

type Engine struct {
	client    *opensearch.Client
	apiClient *opensearchapi.Client
	config    *config.OpenSearchConfig
}

func NewEngine(ctx context.Context, osConfig config.OpenSearchConfig) (*Engine, error) {
	tlsConfig := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: osConfig.InsecureSkipVerify,
	}

	if osConfig.CACertPath != "" {
		caData, err := os.ReadFile(osConfig.CACertPath)
		if err != nil {
			return nil, fmt.Errorf("failed to read OpenSearch CA certificate %q: %w", osConfig.CACertPath, err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(caData) {
			return nil, fmt.Errorf("failed to append OpenSearch CA certificate from %q", osConfig.CACertPath)
		}
		tlsConfig.RootCAs = pool
	}

	if osConfig.ClientCertPath != "" || osConfig.ClientKeyPath != "" {
		if osConfig.ClientCertPath == "" || osConfig.ClientKeyPath == "" {
			return nil, fmt.Errorf("both client_cert_path and client_key_path must be provided for OpenSearch mTLS")
		}
		cert, err := tls.LoadX509KeyPair(osConfig.ClientCertPath, osConfig.ClientKeyPath)
		if err != nil {
			return nil, fmt.Errorf("failed to load OpenSearch client certificate key pair: %w", err)
		}
		tlsConfig.Certificates = []tls.Certificate{cert}
	}

	transport := &http.Transport{
		MaxIdleConns:          1000,
		MaxIdleConnsPerHost:   300,
		MaxConnsPerHost:       500,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		TLSClientConfig:       tlsConfig,
		ForceAttemptHTTP2:     true,
	}

	osCfg := opensearch.Config{
		Addresses: parseAddresses(osConfig.Hosts),
		Username:  osConfig.Username,
		Password:  osConfig.Password,
		Transport: &attemptCountingTransport{next: transport},
	}

	client, err := opensearch.NewClient(osCfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create OpenSearch client: %w", err)
	}

	apiClient, err := opensearchapi.NewClient(opensearchapi.Config{
		Client: osCfg,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create OpenSearch API client: %w", err)
	}

	newCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	infoResp, err := apiClient.Info(newCtx, &opensearchapi.InfoReq{})
	if err != nil {
		return nil, fmt.Errorf("failed to ping OpenSearch: %w", err)
	}
	if infoResp == nil {
		return nil, fmt.Errorf("OpenSearch returned nil info response")
	}

	if err := validateOpenSearchVersion(infoResp.Version.Distribution, infoResp.Version.Number); err != nil {
		return nil, err
	}

	engine := &Engine{
		client:    client,
		apiClient: apiClient,
		config:    &osConfig,
	}

	// Create two index templates for different index types
	// Template for chunk indices (ragflow_*) - priority 1
	if err = engine.CreateIndexTemplate(newCtx, "ragflow_mapping", "ragflow_*", "os_mapping.json", 1); err != nil {
		return nil, fmt.Errorf("failed to create chunk index template: %w", err)
	}
	// Template for doc_meta indices (ragflow_doc_meta_*) - priority 2 (higher than ragflow_*)
	if err = engine.CreateIndexTemplate(newCtx, "ragflow_doc_meta_mapping", "ragflow_doc_meta_*", "doc_meta_es_mapping.json", 2); err != nil {
		return nil, fmt.Errorf("failed to create doc_meta index template: %w", err)
	}
	engine.EnsureMetadataFieldMappings(newCtx)

	return engine, nil
}

func (e *Engine) GetType() string {
	return "opensearch"
}

func (e *Engine) SupportsPageRank() bool {
	return true
}

func (e *Engine) Ping(ctx context.Context) error {
	_, err := e.apiClient.Info(ctx, &opensearchapi.InfoReq{})
	if err != nil {
		return fmt.Errorf("opensearch ping failed: %w", err)
	}
	return nil
}

func (e *Engine) Close() error {
	return nil
}

// parseAddresses splits comma-separated OpenSearch host URLs and trims whitespace.
func parseAddresses(hosts string) []string {
	var addrs []string
	for _, h := range strings.Split(hosts, ",") {
		h = strings.TrimSpace(h)
		if h != "" {
			addrs = append(addrs, h)
		}
	}
	if len(addrs) == 0 {
		addrs = []string{"http://localhost:1201"}
	}
	return addrs
}

const (
	minOpenSearchMajor = 2
	minOpenSearchMinor = 19
)

// parseOpenSearchMajorMinor parses the leading major.minor integers from an
// OpenSearch version string (e.g. "2.19.7" or "3.9.0").
func parseOpenSearchMajorMinor(version string) (major, minor int, ok bool) {
	parts := strings.Split(version, ".")
	if len(parts) < 2 {
		return 0, 0, false
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, false
	}
	minor, err = strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, false
	}
	return major, minor, true
}

// isSupportedOpenSearchVersion reports whether the OpenSearch cluster version
// meets the minimum supported baseline (>= 2.19, including 2.19 LTS and 3.x).
// OpenSearch 2.19 is the first release where RAGFlow's top-level cosinesimil
// knn_vector mappings work on the default Faiss engine with a unified
// (1 + cos) / 2 score space, radial min_score support, and sorted hybrid fixes.
func isSupportedOpenSearchVersion(version string) bool {
	major, minor, ok := parseOpenSearchMajorMinor(version)
	if !ok {
		return false
	}
	// Guard against Elasticsearch 7.10.2 compatibility mode where major is reported as 7.
	if major == 7 {
		return false
	}
	if major > minOpenSearchMajor {
		return true
	}
	return major == minOpenSearchMajor && minor >= minOpenSearchMinor
}

// validateOpenSearchVersion enforces the minimum OpenSearch version (>= 2.19)
// at engine startup and returns an actionable error for unsupported versions
// or clusters reporting Elasticsearch compatibility mode.
func validateOpenSearchVersion(distribution, version string) error {
	if distribution != "" && !strings.EqualFold(distribution, "opensearch") {
		return fmt.Errorf("unsupported OpenSearch distribution %q (version %q): RAGFlow requires OpenSearch >= %d.%d",
			distribution, version, minOpenSearchMajor, minOpenSearchMinor)
	}
	major, _, ok := parseOpenSearchMajorMinor(version)
	if ok && major == 7 {
		return fmt.Errorf("unsupported OpenSearch version %q (Elasticsearch compatibility mode detected): disable compatibility.override_main_response_version and use OpenSearch >= %d.%d",
			version, minOpenSearchMajor, minOpenSearchMinor)
	}
	if !isSupportedOpenSearchVersion(version) {
		return fmt.Errorf("unsupported OpenSearch version %q: RAGFlow requires OpenSearch >= %d.%d (2.19 LTS or 3.x)",
			version, minOpenSearchMajor, minOpenSearchMinor)
	}
	return nil
}

// normalizeDynamicMapping rewrites ES-only "dynamic": "runtime" to true so
// OpenSearch accepts metadata mappings and index templates.
func normalizeDynamicMapping(mapping map[string]interface{}) {
	mappings, ok := mapping["mappings"].(map[string]interface{})
	if !ok {
		return
	}
	if dyn, ok := mappings["dynamic"].(string); ok && dyn == "runtime" {
		mappings["dynamic"] = true
	}
}

func (e *Engine) CreateIndexTemplate(ctx context.Context, templateName, indexPattern, mappingFileName string, priority ...int) error {
	if templateName == "" || indexPattern == "" {
		return fmt.Errorf("template name and index pattern cannot be empty")
	}

	p := 1
	if len(priority) > 0 {
		p = priority[0]
	}

	if mappingFileName == "" {
		mappingFileName = "os_mapping.json"
	}

	mappingPath, err := utility.FindConfFileInProject(mappingFileName)
	if err != nil {
		return err
	}

	data, err := os.ReadFile(*mappingPath)
	if err != nil {
		return fmt.Errorf("failed to read mapping file %q: %w", *mappingPath, err)
	}

	var mapping map[string]interface{}
	if err = json.Unmarshal(data, &mapping); err != nil {
		return fmt.Errorf("failed to parse mapping file %q: %w", *mappingPath, err)
	}

	normalizeDynamicMapping(mapping)

	templateBody := map[string]interface{}{
		"index_patterns": []string{indexPattern},
		"priority":       p,
		"template": map[string]interface{}{
			"settings": mapping["settings"],
			"mappings": mapping["mappings"],
		},
	}

	templateBytes, err := json.Marshal(templateBody)
	if err != nil {
		return fmt.Errorf("failed to marshal template: %w", err)
	}

	resp, err := e.apiClient.IndexTemplate.Create(ctx, opensearchapi.IndexTemplateCreateReq{
		IndexTemplate: templateName,
		Body:          bytes.NewReader(templateBytes),
	})
	if err != nil {
		return fmt.Errorf("failed to create index template: %w", err)
	}
	if !resp.Acknowledged {
		return fmt.Errorf("index template creation not acknowledged")
	}
	return nil
}

func (e *Engine) GetClusterStats(ctx context.Context) (map[string]interface{}, error) {
	resp, err := e.apiClient.Cluster.Stats(ctx, &opensearchapi.ClusterStatsReq{})
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster stats: %w", err)
	}
	respBytes, _ := json.Marshal(resp)
	var result map[string]interface{}
	if err := json.Unmarshal(respBytes, &result); err != nil {
		return nil, fmt.Errorf("failed to parse cluster stats: %w", err)
	}
	return result, nil
}

func (e *Engine) GetIndexStats(ctx context.Context, indices []string) ([]map[string]interface{}, error) {
	var result []map[string]interface{}
	for _, idx := range indices {
		exists, err := e.indexExists(ctx, idx)
		if err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		resp, err := e.apiClient.Indices.Get(ctx, opensearchapi.IndicesGetReq{
			Indices: []string{idx},
		})
		if err != nil {
			return nil, fmt.Errorf("failed to get index %s stats: %w", idx, err)
		}
		respBytes, _ := json.Marshal(resp)
		var idxResult map[string]interface{}
		if err := json.Unmarshal(respBytes, &idxResult); err != nil {
			return nil, fmt.Errorf("failed to parse index %s stats: %w", idx, err)
		}
		result = append(result, idxResult)
	}
	return result, nil
}

// ========== Perform-based helpers (ES/OS HTTP API compatible) ==========

func (e *Engine) doSearch(ctx context.Context, indices []string, body io.Reader, params map[string]string) (map[string]interface{}, error) {
	var result map[string]interface{}
	if err := e.decodeSearch(ctx, indices, body, params, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func (e *Engine) decodeSearch(ctx context.Context, indices []string, body io.Reader, params map[string]string, dst any) error {
	path := "/" + strings.Join(indices, ",") + "/_search"
	if len(indices) == 0 {
		path = "/_search"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	q := req.URL.Query()
	for k, v := range params {
		q.Set(k, v)
	}
	req.URL.RawQuery = q.Encode()

	resp, err := e.client.Perform(req)
	if err != nil {
		return fmt.Errorf("search request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read search response: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound && isIndexNotFoundBody(respBody) {
		return &indexNotFoundError{index: strings.Join(indices, ",")}
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("search error (status %d): %s", resp.StatusCode, string(respBody))
	}

	if err := esoscommon.DecodeChunkResponse(bytes.NewReader(respBody), dst, indices); err != nil {
		return fmt.Errorf("failed to parse search response: %w", err)
	}
	return nil
}

// requestAttempts counts the transport attempts made for one request. doBulk
// attaches it to the request context so it can tell a first-attempt error
// response from one returned after a retry, where an earlier attempt may have
// been applied even though the final status looks like a rejection.
type requestAttempts struct {
	n atomic.Int32
}

func (a *requestAttempts) Load() int32 { return a.n.Load() }

type requestAttemptsKey struct{}

// attemptCountingTransport increments the per-request counter, when the
// request carries one, before every attempt the OpenSearch transport sends.
type attemptCountingTransport struct {
	next http.RoundTripper
}

func (t *attemptCountingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if a, ok := req.Context().Value(requestAttemptsKey{}).(*requestAttempts); ok && a != nil {
		a.n.Add(1)
	}
	return t.next.RoundTrip(req)
}

func (e *Engine) doBulk(ctx context.Context, body io.Reader, refresh string) (map[string]interface{}, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/_bulk", body)
	if err != nil {
		return nil, err
	}
	attempts := &requestAttempts{}
	req = req.WithContext(context.WithValue(req.Context(), requestAttemptsKey{}, attempts))
	req.Header.Set("Content-Type", "application/x-ndjson")
	if refresh != "" {
		q := req.URL.Query()
		q.Set("refresh", refresh)
		req.URL.RawQuery = q.Encode()
	}

	resp, err := e.client.Perform(req)
	if err != nil {
		// The request may have reached the cluster before the transport
		// failed, so the write is not known to be absent.
		return nil, fmt.Errorf("bulk request failed: %w: %w", types.ErrInsertOutcomeUnknown, err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		// The cluster already accepted the request; only the response was lost.
		return nil, fmt.Errorf("failed to read bulk response: %w: %w", types.ErrInsertOutcomeUnknown, err)
	}
	if resp.StatusCode >= 400 {
		if attempts.Load() > 1 || isRetriedBulkStatus(resp.StatusCode) {
			// The transport retries both configured statuses and network
			// failures (EOF and non-timeout errors). Once more than one attempt
			// was sent, an earlier one may have been applied before its
			// connection broke, so even a final status that is not itself
			// retried (429, 400) does not prove the write is absent.
			return nil, fmt.Errorf("bulk error (status %d): %s: %w", resp.StatusCode, string(respBody), types.ErrInsertOutcomeUnknown)
		}
		return nil, fmt.Errorf("bulk error (status %d): %s", resp.StatusCode, string(respBody))
	}

	var result map[string]interface{}
	if err := json.Unmarshal(respBody, &result); err != nil {
		// The bulk request was already executed: the documents are stored
		// even though the response could not be read.
		return nil, fmt.Errorf("failed to parse bulk response: %w: %w", types.ErrInsertOutcomeUnknown, err)
	}
	if attempts.Load() > 1 {
		if hasErrs, ok := result["errors"].(bool); ok && hasErrs {
			// Only a retried request reaches here after an earlier attempt
			// failed: that attempt may have stored the rows this 200 response
			// reports as rejected (for example an item-level 429), so the
			// outcome is not known to be absent. A first-attempt rejection is
			// definite and stays with the caller's item-error path, and a
			// retried response without item errors is a successful write.
			return nil, fmt.Errorf("bulk response reported item errors after %d attempts: %s: %w",
				attempts.Load(), truncateBulkBody(respBody), types.ErrInsertOutcomeUnknown)
		}
	}
	return result, nil
}

// truncateBulkBody bounds the response snippet carried in an error message.
func truncateBulkBody(body []byte) string {
	const maxBulkErrorBody = 512
	if len(body) <= maxBulkErrorBody {
		return string(body)
	}
	return string(body[:maxBulkErrorBody]) + "..."
}

// isRetriedBulkStatus reports whether the OpenSearch transport retries a
// response with this status by default (RetryOnStatus: 502, 503, 504). A final
// response with such a status can follow an earlier attempt whose outcome is
// unknown, which makes the bulk write ambiguous.
func isRetriedBulkStatus(code int) bool {
	switch code {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func (e *Engine) doIndex(ctx context.Context, index, docID string, body io.Reader, refresh string) (map[string]interface{}, error) {
	path := fmt.Sprintf("/%s/_doc/%s", url.PathEscape(index), url.PathEscape(docID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if refresh != "" {
		q := req.URL.Query()
		q.Set("refresh", refresh)
		req.URL.RawQuery = q.Encode()
	}

	resp, err := e.client.Perform(req)
	if err != nil {
		return nil, fmt.Errorf("index request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read index response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("index error (status %d): %s", resp.StatusCode, string(respBody))
	}

	var result map[string]interface{}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("failed to parse index response: %w", err)
	}
	return result, nil
}

func (e *Engine) doUpdate(ctx context.Context, index, docID string, body io.Reader, refresh string, params map[string]string) (map[string]interface{}, error) {
	path := fmt.Sprintf("/%s/_update/%s", url.PathEscape(index), url.PathEscape(docID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	q := req.URL.Query()
	for k, v := range params {
		q.Set(k, v)
	}
	if refresh != "" {
		q.Set("refresh", refresh)
	}
	req.URL.RawQuery = q.Encode()

	resp, err := e.client.Perform(req)
	if err != nil {
		return nil, fmt.Errorf("update request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read update response: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%w: %s", types.ErrDocumentNotFound, docID)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("update error (status %d): %s", resp.StatusCode, string(respBody))
	}

	var result map[string]interface{}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("failed to parse update response: %w", err)
	}
	return result, nil
}

func (e *Engine) doDelete(ctx context.Context, index, docID string) (map[string]interface{}, error) {
	path := fmt.Sprintf("/%s/_doc/%s", url.PathEscape(index), url.PathEscape(docID))
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return nil, err
	}

	resp, err := e.client.Perform(req)
	if err != nil {
		return nil, fmt.Errorf("delete request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read delete response: %w", err)
	}
	if resp.StatusCode >= 400 && resp.StatusCode != 404 {
		return nil, fmt.Errorf("delete error (status %d): %s", resp.StatusCode, string(respBody))
	}

	var result map[string]interface{}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("failed to parse delete response: %w", err)
	}
	return result, nil
}

func (e *Engine) doUpdateByQuery(ctx context.Context, indices []string, body io.Reader) (map[string]interface{}, error) {
	path := "/" + strings.Join(indices, ",") + "/_update_by_query"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	q := req.URL.Query()
	q.Set("slices", "5")
	q.Set("conflicts", "proceed")
	q.Set("refresh", "true")
	req.URL.RawQuery = q.Encode()

	resp, err := e.client.Perform(req)
	if err != nil {
		return nil, fmt.Errorf("update_by_query request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read update_by_query response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("update_by_query error (status %d): %s", resp.StatusCode, string(respBody))
	}

	var result map[string]interface{}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("failed to parse update_by_query response: %w", err)
	}
	return result, nil
}

func (e *Engine) doDeleteByQuery(ctx context.Context, indices []string, body io.Reader) (map[string]interface{}, error) {
	path := "/" + strings.Join(indices, ",") + "/_delete_by_query"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	q := req.URL.Query()
	q.Set("slices", "5")
	q.Set("conflicts", "proceed")
	q.Set("refresh", "true")
	req.URL.RawQuery = q.Encode()

	resp, err := e.client.Perform(req)
	if err != nil {
		return nil, fmt.Errorf("delete_by_query request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read delete_by_query response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("delete_by_query error (status %d): %s", resp.StatusCode, string(respBody))
	}

	var result map[string]interface{}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("failed to parse delete_by_query response: %w", err)
	}
	return result, nil
}

func (e *Engine) doIndicesCreate(ctx context.Context, index string, body io.Reader) (map[string]interface{}, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, "/"+index, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := e.client.Perform(req)
	if err != nil {
		return nil, fmt.Errorf("indices create request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read indices create response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("indices create error (status %d): %s", resp.StatusCode, string(respBody))
	}

	var result map[string]interface{}
	if len(respBody) > 0 {
		json.Unmarshal(respBody, &result)
	}
	return result, nil
}

func (e *Engine) doIndicesGetMapping(ctx context.Context, indices []string) (map[string]interface{}, error) {
	path := "/" + strings.Join(indices, ",") + "/_mapping"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	resp, err := e.client.Perform(req)
	if err != nil {
		return nil, fmt.Errorf("get mapping request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read mapping response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("get mapping error (status %d): %s", resp.StatusCode, string(respBody))
	}

	var result map[string]interface{}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("failed to parse mapping response: %w", err)
	}
	return result, nil
}

func (e *Engine) doIndicesPutMapping(ctx context.Context, indices []string, body io.Reader) (map[string]interface{}, error) {
	path := "/" + strings.Join(indices, ",") + "/_mapping"
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.client.Perform(req)
	if err != nil {
		return nil, fmt.Errorf("put mapping request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read put mapping response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("put mapping error (status %d): %s", resp.StatusCode, string(respBody))
	}

	var result map[string]interface{}
	if len(respBody) > 0 {
		json.Unmarshal(respBody, &result)
	}
	return result, nil
}
