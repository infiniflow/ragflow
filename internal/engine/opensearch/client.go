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

	"strconv"
	"strings"
	"time"

	"github.com/opensearch-project/opensearch-go/v4"
	"github.com/opensearch-project/opensearch-go/v4/opensearchapi"
)

type Engine struct {
	esoscommon.ChunkResults
	esoscommon.ChunkWalker
	chunkMappings esoscommon.ChunkMappings
	client        *opensearch.Client
	apiClient     *opensearchapi.Client
	config        *config.OpenSearchConfig
}

func newEngineWithClient(client *opensearch.Client, apiClient *opensearchapi.Client, cfg *config.OpenSearchConfig) *Engine {
	scrollMethod := http.MethodPost
	if cfg != nil && strings.EqualFold(strings.TrimSpace(cfg.AuthType), openSearchAuthAWSSigV4) {
		scrollMethod = http.MethodGet
	}
	return &Engine{
		ChunkWalker: esoscommon.ChunkWalker{
			Perform:             client.Perform,
			BuildQuery:          buildBoolQueryFromCondition,
			InitialScrollMethod: scrollMethod,
		},
		client:    client,
		apiClient: apiClient,
		config:    cfg,
	}
}

func NewEngine(ctx context.Context, osConfig config.OpenSearchConfig) (*Engine, error) {
	transport, err := newOpenSearchTransport(osConfig)
	if err != nil {
		return nil, err
	}

	osCfg := opensearch.Config{
		Addresses: parseAddresses(osConfig.Hosts),
		Transport: transport,
	}
	if err := applyOpenSearchAuth(ctx, osConfig, &osCfg); err != nil {
		return nil, err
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

	engine := newEngineWithClient(client, apiClient, &osConfig)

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

func newOpenSearchTransport(osConfig config.OpenSearchConfig) (*http.Transport, error) {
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

	return &http.Transport{
		MaxIdleConns:          1000,
		MaxIdleConnsPerHost:   300,
		MaxConnsPerHost:       500,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		TLSClientConfig:       tlsConfig,
		ForceAttemptHTTP2:     true,
	}, nil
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
	body, err := esoscommon.BuildIndexTemplate(templateName, indexPattern, mappingFileName, "os_mapping.json", priority...)
	if err != nil {
		return err
	}
	normalizeDynamicMapping(body.Template)
	templateBytes, err := json.Marshal(body)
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

// usesAWSSigV4 reports whether this engine signs requests with AWS SigV4.
// Amazon OpenSearch Service ignores URL query parameters on SigV4-signed POST
// requests, so callers must move those settings into request bodies or follow
// up with separate requests.
func (e *Engine) usesAWSSigV4() bool {
	return e.config != nil && strings.EqualFold(strings.TrimSpace(e.config.AuthType), openSearchAuthAWSSigV4)
}

func readAllBody(body io.Reader) ([]byte, error) {
	if body == nil {
		return nil, nil
	}
	return io.ReadAll(body)
}

func needsRefresh(refresh string) bool {
	refresh = strings.TrimSpace(refresh)
	return refresh != "" && !strings.EqualFold(refresh, "false")
}

func (e *Engine) refreshIndices(ctx context.Context, indices []string) error {
	path := "/_refresh"
	if len(indices) > 0 {
		path = "/" + strings.Join(indices, ",") + "/_refresh"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, path, nil)
	if err != nil {
		return err
	}
	resp, err := e.client.Perform(req)
	if err != nil {
		return fmt.Errorf("refresh request failed: %w", err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read refresh response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("refresh error (status %d): %s", resp.StatusCode, string(respBody))
	}
	return nil
}

func bulkIndices(body []byte) []string {
	seen := map[string]struct{}{}
	var indices []string
	for _, line := range bytes.Split(body, []byte{10}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var action map[string]map[string]interface{}
		if err := json.Unmarshal(line, &action); err != nil {
			continue
		}
		for _, meta := range action {
			index, ok := meta["_index"].(string)
			if !ok || index == "" {
				continue
			}
			if _, ok := seen[index]; ok {
				continue
			}
			seen[index] = struct{}{}
			indices = append(indices, index)
		}
	}
	return indices
}

// decodeJSONObject decodes a JSON object without converting numeric values to
// float64. Re-encoding untouched fields must not round large integers such as
// 9007199254740993.
func decodeJSONObject(body []byte) (map[string]interface{}, error) {
	payload := make(map[string]interface{})
	if len(bytes.TrimSpace(body)) == 0 {
		return payload, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return nil, err
	}
	return payload, nil
}

func setSearchBodyField(body []byte, field, raw string) ([]byte, error) {
	payload, err := decodeJSONObject(body)
	if err != nil {
		return nil, fmt.Errorf("decode search body: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true":
		payload[field] = true
	case "false":
		payload[field] = false
	default:
		payload[field] = raw
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode search body: %w", err)
	}
	return encoded, nil
}

func ensureBodyField(body []byte, field, value string) ([]byte, error) {
	payload, err := decodeJSONObject(body)
	if err != nil {
		return nil, fmt.Errorf("decode request body: %w", err)
	}
	if existing, ok := payload[field]; !ok || existing == nil || existing == "" {
		payload[field] = value
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode request body: %w", err)
	}
	return encoded, nil
}

func searchShardFailures(respBody []byte) int {
	var response struct {
		Shards struct {
			Failed int `json:"failed"`
		} `json:"_shards"`
	}
	if err := json.Unmarshal(respBody, &response); err != nil {
		return 0
	}
	return response.Shards.Failed
}

func numericValue(value interface{}) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	default:
		return 0
	}
}

// ========== Perform-based helpers (ES/OS HTTP API compatible) ==========

func (e *Engine) prepareSearchRequest(body io.Reader, params map[string]string) (io.Reader, map[string]string, bool, error) {
	queryParams := make(map[string]string, len(params))
	for k, v := range params {
		queryParams[k] = v
	}
	if !e.usesAWSSigV4() {
		return body, queryParams, false, nil
	}
	bodyBytes, err := readAllBody(body)
	if err != nil {
		return nil, nil, false, fmt.Errorf("read search body: %w", err)
	}
	if raw, ok := queryParams["track_total_hits"]; ok {
		bodyBytes, err = setSearchBodyField(bodyBytes, "track_total_hits", raw)
		if err != nil {
			return nil, nil, false, err
		}
		delete(queryParams, "track_total_hits")
	}
	requireComplete := queryParams["allow_partial_search_results"] == "false"
	if requireComplete {
		delete(queryParams, "allow_partial_search_results")
	}
	return bytes.NewReader(bodyBytes), queryParams, requireComplete, nil
}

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
	requestBody, queryParams, requireComplete, err := e.prepareSearchRequest(body, params)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, path, requestBody)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	q := req.URL.Query()
	for k, v := range queryParams {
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
	if resp.StatusCode == http.StatusNotFound && esoscommon.IsIndexNotFoundBody(respBody) {
		return &indexNotFoundError{index: strings.Join(indices, ",")}
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("search error (status %d): %s", resp.StatusCode, string(respBody))
	}

	if requireComplete {
		if failed := searchShardFailures(respBody); failed > 0 {
			return fmt.Errorf("search failed: %d shard(s) failed", failed)
		}
	}
	if err := esoscommon.DecodeChunkResponse(bytes.NewReader(respBody), dst, indices); err != nil {
		return fmt.Errorf("failed to parse search response: %w", err)
	}
	return nil
}

func (e *Engine) doBulk(ctx context.Context, body io.Reader, refresh string) (map[string]interface{}, error) {
	sigV4 := e.usesAWSSigV4()
	requestBody := body
	var indices []string
	if sigV4 {
		bodyBytes, err := readAllBody(body)
		if err != nil {
			return nil, fmt.Errorf("read bulk body: %w", err)
		}
		requestBody = bytes.NewReader(bodyBytes)
		indices = bulkIndices(bodyBytes)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/_bulk", requestBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-ndjson")
	if refresh != "" && !sigV4 {
		q := req.URL.Query()
		q.Set("refresh", refresh)
		req.URL.RawQuery = q.Encode()
	}

	resp, err := e.client.Perform(req)
	if err != nil {
		return nil, fmt.Errorf("bulk request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read bulk response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("bulk error (status %d): %s", resp.StatusCode, string(respBody))
	}

	var result map[string]interface{}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("failed to parse bulk response: %w", err)
	}
	if sigV4 && needsRefresh(refresh) {
		if err := e.refreshIndices(ctx, indices); err != nil {
			return nil, fmt.Errorf("bulk succeeded but refresh failed: %w", err)
		}
	}
	return result, nil
}

func (e *Engine) doIndex(ctx context.Context, index, docID string, body io.Reader, refresh string) (map[string]interface{}, error) {
	path := fmt.Sprintf("/%s/_doc/%s", url.PathEscape(index), url.PathEscape(docID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	sigV4 := e.usesAWSSigV4()
	if refresh != "" && !sigV4 {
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
	if sigV4 && needsRefresh(refresh) {
		if err := e.refreshIndices(ctx, []string{index}); err != nil {
			return nil, fmt.Errorf("index succeeded but refresh failed: %w", err)
		}
	}
	return result, nil
}

func updateQueryParams(params map[string]string, sigV4 bool) (map[string]string, int) {
	queryParams := make(map[string]string, len(params))
	for k, v := range params {
		queryParams[k] = v
	}
	if !sigV4 {
		return queryParams, 0
	}
	raw, ok := queryParams["retry_on_conflict"]
	if !ok {
		return queryParams, 0
	}
	delete(queryParams, "retry_on_conflict")
	retries, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || retries < 0 {
		return queryParams, 0
	}
	return queryParams, retries
}

func (e *Engine) performUpdateAttempt(ctx context.Context, path string, body []byte, queryParams map[string]string, refresh string, sigV4 bool) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	q := req.URL.Query()
	for k, v := range queryParams {
		q.Set(k, v)
	}
	if refresh != "" && !sigV4 {
		q.Set("refresh", refresh)
	}
	req.URL.RawQuery = q.Encode()

	resp, err := e.client.Perform(req)
	if err != nil {
		return 0, nil, fmt.Errorf("update request failed: %w", err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to read update response: %w", err)
	}
	return resp.StatusCode, respBody, nil
}

func (e *Engine) doUpdate(ctx context.Context, index, docID string, body io.Reader, refresh string, params map[string]string) (map[string]interface{}, error) {
	path := fmt.Sprintf("/%s/_update/%s", url.PathEscape(index), url.PathEscape(docID))
	sigV4 := e.usesAWSSigV4()
	bodyBytes, err := readAllBody(body)
	if err != nil {
		return nil, fmt.Errorf("read update body: %w", err)
	}
	queryParams, retries := updateQueryParams(params, sigV4)

	for attempt := 0; ; attempt++ {
		status, respBody, err := e.performUpdateAttempt(ctx, path, bodyBytes, queryParams, refresh, sigV4)
		if err != nil {
			return nil, err
		}
		if status == http.StatusConflict && attempt < retries {
			continue
		}
		if status == http.StatusNotFound {
			return nil, fmt.Errorf("%w: %s", types.ErrDocumentNotFound, docID)
		}
		if status >= 400 {
			return nil, fmt.Errorf("update error (status %d): %s", status, string(respBody))
		}

		var result map[string]interface{}
		if err := json.Unmarshal(respBody, &result); err != nil {
			return nil, fmt.Errorf("failed to parse update response: %w", err)
		}
		if sigV4 && needsRefresh(refresh) {
			if err := e.refreshIndices(ctx, []string{index}); err != nil {
				return nil, fmt.Errorf("update succeeded but refresh failed: %w", err)
			}
		}
		return result, nil
	}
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
	sigV4 := e.usesAWSSigV4()
	requestBody := body
	queryParams := map[string]string{
		"slices":    "5",
		"conflicts": "proceed",
		"refresh":   "true",
	}
	if sigV4 {
		bodyBytes, err := readAllBody(body)
		if err != nil {
			return nil, fmt.Errorf("read update_by_query body: %w", err)
		}
		bodyBytes, err = ensureBodyField(bodyBytes, "conflicts", "proceed")
		if err != nil {
			return nil, err
		}
		requestBody = bytes.NewReader(bodyBytes)
		delete(queryParams, "conflicts")
		delete(queryParams, "refresh")
		delete(queryParams, "slices")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, path, requestBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	q := req.URL.Query()
	for k, v := range queryParams {
		q.Set(k, v)
	}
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
	if sigV4 {
		if err := e.refreshIndices(ctx, indices); err != nil {
			return nil, fmt.Errorf("update_by_query succeeded but refresh failed: %w", err)
		}
	}
	return result, nil
}

func (e *Engine) doDeleteByQuery(ctx context.Context, indices []string, body io.Reader) (map[string]interface{}, error) {
	return e.doDeleteByQueryWithRefresh(ctx, indices, body, true)
}

func deleteByQueryParams(refresh, sigV4 bool) map[string]string {
	refreshValue := "true"
	if !refresh {
		refreshValue = "false"
	}
	params := map[string]string{
		"slices":    "5",
		"conflicts": "proceed",
		"refresh":   refreshValue,
	}
	if sigV4 {
		delete(params, "conflicts")
		delete(params, "refresh")
		delete(params, "slices")
	}
	return params
}

func decodeDeleteByQueryResult(respBody []byte, accumulatedDeleted float64) (map[string]interface{}, error) {
	var result map[string]interface{}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("failed to parse delete_by_query response: %w", err)
	}
	if accumulatedDeleted > 0 {
		result["deleted"] = accumulatedDeleted + numericValue(result["deleted"])
	}
	return result, nil
}

func (e *Engine) doDeleteByQueryWithRefresh(ctx context.Context, indices []string, body io.Reader, refresh bool) (map[string]interface{}, error) {
	path := "/" + strings.Join(indices, ",") + "/_delete_by_query"
	sigV4 := e.usesAWSSigV4()
	bodyBytes, err := readAllBody(body)
	if err != nil {
		return nil, fmt.Errorf("read delete_by_query body: %w", err)
	}
	queryParams := deleteByQueryParams(refresh, sigV4)

	const maxRetries = 3
	accumulatedDeleted := 0.0
	for attempt := 0; ; attempt++ {
		status, respBody, err := e.performDeleteByQuery(ctx, path, bodyBytes, queryParams)
		if err != nil {
			return nil, err
		}
		if status == http.StatusConflict && sigV4 {
			accumulatedDeleted += deletedCountFromJSON(respBody)
			if refresh {
				if err := e.refreshIndices(ctx, indices); err != nil {
					return nil, fmt.Errorf("delete_by_query conflict refresh failed: %w", err)
				}
			}
			if attempt < maxRetries {
				continue
			}
			return nil, fmt.Errorf("delete_by_query conflict retries exhausted (status %d): %s", status, string(respBody))
		}
		if status >= 400 {
			return nil, fmt.Errorf("delete_by_query error (status %d): %s", status, string(respBody))
		}

		result, err := decodeDeleteByQueryResult(respBody, accumulatedDeleted)
		if err != nil {
			return nil, err
		}
		if sigV4 && refresh {
			if err := e.refreshIndices(ctx, indices); err != nil {
				return nil, fmt.Errorf("delete_by_query succeeded but refresh failed: %w", err)
			}
		}
		return result, nil
	}
}

func (e *Engine) performDeleteByQuery(ctx context.Context, path string, body []byte, queryParams map[string]string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	q := req.URL.Query()
	for k, v := range queryParams {
		q.Set(k, v)
	}
	req.URL.RawQuery = q.Encode()

	resp, err := e.client.Perform(req)
	if err != nil {
		return 0, nil, fmt.Errorf("delete_by_query request failed: %w", err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to read delete_by_query response: %w", err)
	}
	return resp.StatusCode, respBody, nil
}

func deletedCountFromJSON(body []byte) float64 {
	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		return 0
	}
	return numericValue(result["deleted"])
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
