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

package connector

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"ragflow/internal/common"
)

const (
	defaultWebDAVBatchSize     = 2
	defaultWebDAVSizeThreshold = 20 * 1024 * 1024
	webdavRequestTimeout       = 60 * time.Second
	maxWebDAVResponseSize      = 32 * 1024 * 1024
	webdavMtimeTolerance       = 24 * time.Hour
	webdavPropfindBody         = `<?xml version="1.0" encoding="utf-8"?><propfind xmlns="DAV:"><allprop/></propfind>`
	// webdavMaxConcurrentDownloads bounds the GETs one sync session sends to
	// one server. The runner fetches from up to 400 workers across tasks, so
	// without a per-session bound an initial sync of a large tree can burst
	// hundreds of requests at a server that previously served serial
	// downloads; a throttling or timing-out server then looks like a set of
	// unchanged files. The default matches the batch size, so the batches
	// still run in parallel while one server never sees more than this many.
	webdavMaxConcurrentDownloads = 2
	// webdavMaxOutstandingBatches bounds the batches one session keeps in the
	// shared queue. With the download bound above, a catch-up of a large tree
	// would otherwise submit batches until the queue backpressures, leaving
	// hundreds of documents queued behind two running GETs and delaying other
	// sources' jobs.
	webdavMaxOutstandingBatches = 4
)

var (
	// errWebDAVResponseTooLarge separates a body over the hard download cap
	// from a transport or status failure: the former cannot be fixed by
	// retrying, the latter can.
	errWebDAVResponseTooLarge = errors.New("webdav response exceeds the download cap")
	// webdavDownloadHeaderTimeout bounds dial, TLS handshake and the wait for
	// response headers on a download. The body is deliberately left to the
	// sync run's context: a file the threshold allows must be able to finish at
	// the server's pace, and a stalled transfer still ends with the run.
	webdavDownloadHeaderTimeout = webdavRequestTimeout
	// webdavBodyIdleTimeout bounds how long a download may go without
	// receiving body bytes. Every read resets it, so a large file that keeps
	// arriving completes while a server that sends headers and then stalls is
	// cut off instead of holding the sync run.
	webdavBodyIdleTimeout = webdavRequestTimeout
	// webdavDownloadFloorTimeout is the minimum total budget one download gets
	// on top of the allowance derived from its size below.
	webdavDownloadFloorTimeout = webdavRequestTimeout
	// webdavDownloadMinRate is the slowest average throughput a download may
	// sustain and still be expected to finish. The idle timeout alone does not
	// isolate one bad file: a body that keeps trickling bytes never trips it
	// and would hold a download slot until the sync run's own deadline, losing
	// the retry handoff the runner performs when a fetch fails. The total
	// budget therefore scales with the allowed size, so a large file on a slow
	// link still completes while a transfer that cannot finish within its
	// share is cut off as a per-document skip.
	webdavDownloadMinRate = int64(64 * 1024)
	// webdavMaxDownloadBudget caps the total budget so a huge limit cannot
	// overflow the duration; it matches the connector lock lifetime that
	// bounds one sync task.
	webdavMaxDownloadBudget = 24 * time.Hour
	webdavTextExtensions    = map[string]struct{}{
		".txt": {}, ".md": {}, ".mdx": {}, ".conf": {}, ".log": {}, ".json": {},
		".csv": {}, ".tsv": {}, ".xml": {}, ".yml": {}, ".yaml": {}, ".sql": {},
	}
	webdavDocumentExtensions = map[string]struct{}{
		".pdf": {}, ".docx": {}, ".pptx": {}, ".xlsx": {}, ".eml": {}, ".epub": {}, ".html": {},
	}
	webdavImageExtensions = map[string]struct{}{
		".jpg": {}, ".jpeg": {}, ".png": {}, ".gif": {}, ".bmp": {}, ".tiff": {}, ".webp": {},
	}
)

// WebDAVConnector reads files from a WebDAV server.
type WebDAVConnector struct {
	baseURL       string
	remotePath    string
	batchSize     int
	allowImages   bool
	username      string
	password      string
	sizeThreshold int64
	client        *webdavClient
	listFiles     func(ctx context.Context, target string) ([]webdavFile, error)
	downloadFile  func(ctx context.Context, fileURL string) ([]byte, error)
}

// NewWebDAVConnector creates a WebDAV connector from stored connector config.
func NewWebDAVConnector(config map[string]any) (*WebDAVConnector, error) {
	credentials, _ := config["credentials"].(map[string]any)
	baseURL := strings.TrimRight(strings.TrimSpace(stringConfig(config["base_url"])), "/")
	remotePath := normalizeWebDAVPath(stringConfig(config["remote_path"]))
	username := strings.TrimSpace(stringConfig(credentials["username"]))
	password := stringConfig(credentials["password"])
	httpClient, err := newWebDAVHTTPClient(strings.TrimSpace(stringConfig(config["ca_cert_path"])))
	if err != nil {
		return nil, err
	}
	connector := &WebDAVConnector{
		baseURL:       baseURL,
		remotePath:    remotePath,
		batchSize:     configInt(config["batch_size"], defaultWebDAVBatchSize),
		allowImages:   configBoolDefault(config["allow_images"], false),
		username:      username,
		password:      password,
		sizeThreshold: webDAVSizeThreshold(),
		client: &webdavClient{
			baseURL:    baseURL,
			httpClient: httpClient,
		},
	}
	connector.client.username = username
	connector.client.password = password
	connector.listFiles = connector.client.listRecursive
	connector.downloadFile = func(ctx context.Context, fileURL string) ([]byte, error) {
		return connector.client.download(ctx, fileURL, connector.sizeThreshold)
	}
	return connector, nil
}

func newWebDAVHTTPClient(caCertPath string) (*http.Client, error) {
	client := &http.Client{Timeout: webdavRequestTimeout}
	if caCertPath == "" {
		return client, nil
	}

	caPEM, err := os.ReadFile(caCertPath)
	if err != nil {
		return nil, &ConnectorValidationError{Message: fmt.Sprintf("failed to read WebDAV CA certificate %q: %v", caCertPath, err)}
	}
	rootCAs, err := x509.SystemCertPool()
	if err != nil || rootCAs == nil {
		rootCAs = x509.NewCertPool()
	}
	if !rootCAs.AppendCertsFromPEM(caPEM) {
		return nil, &ConnectorValidationError{Message: fmt.Sprintf("WebDAV CA certificate %q contains no valid PEM certificates", caCertPath)}
	}

	defaultTransport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, fmt.Errorf("unsupported default HTTP transport type %T", http.DefaultTransport)
	}
	transport := defaultTransport.Clone()
	if transport.TLSClientConfig == nil {
		transport.TLSClientConfig = &tls.Config{}
	} else {
		transport.TLSClientConfig = transport.TLSClientConfig.Clone()
	}
	transport.TLSClientConfig.RootCAs = rootCAs
	client.Transport = transport
	return client, nil
}

// Validate validates WebDAV settings and credentials by probing the remote path.
func (c *WebDAVConnector) Validate(ctx context.Context) error {
	if c == nil {
		return fmt.Errorf("webdav connector is nil")
	}
	if c.baseURL == "" {
		return fmt.Errorf("WebDAV base URL is required")
	}
	if err := validateConnectorURL(c.baseURL); err != nil {
		return err
	}
	if c.username == "" || c.password == "" {
		return fmt.Errorf("WebDAV requires username and password credentials")
	}
	if c.batchSize <= 0 {
		return fmt.Errorf("batch_size must be a positive integer")
	}

	testPath := c.remotePath
	if testPath != "/" {
		testPath = strings.TrimRight(testPath, "/") + "/"
	}
	_, err := c.client.propfind(ctx, testPath)
	if err == nil {
		return nil
	}
	var statusErr *webdavStatusError
	if errors.As(err, &statusErr) {
		switch statusErr.status {
		case http.StatusUnauthorized:
			return fmt.Errorf("WebDAV credentials appear invalid or expired")
		case http.StatusForbidden:
			return fmt.Errorf("insufficient permissions to access path '%s' on WebDAV server", c.remotePath)
		case http.StatusNotFound:
			return fmt.Errorf("remote path '%s' does not exist on WebDAV server", c.remotePath)
		}
	}
	return fmt.Errorf("WebDAV validation failed for path '%s': %w", testPath, err)
}

// ValidateConnectorSetting validates WebDAV settings from an unsaved config.
func (c *WebDAVConnector) ValidateConnectorSetting(ctx context.Context, request map[string]any) error {
	ctx, cancel := context.WithTimeout(ctx, connectorSettingValidationTimeout)
	defer cancel()
	return c.Validate(ctx)
}

// OpenSync opens one WebDAV sync session.
func (c *WebDAVConnector) OpenSync(ctx context.Context, request SyncRequest) (SyncSession, error) {
	files, err := c.listFiles(ctx, c.remotePath)
	if err != nil {
		return nil, err
	}
	// A WebDAV server's Last-Modified clock can lag ours, typically from a
	// timezone misconfiguration. The previous cycle's end is the lower bound,
	// so a skewed mtime sits permanently below the watermark and the file is
	// skipped on every poll. Widen the bound by a day so such files are
	// selected again; the metadata fingerprint lets SyncRunner drop the ones
	// that did not change without downloading them.
	epoch := time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
	start := epoch
	if request.WindowStart != nil {
		start = request.WindowStart.Add(-webdavMtimeTolerance)
		if start.Before(epoch) {
			start = epoch
		}
	}
	end := request.WindowEnd
	if end.IsZero() {
		end = time.Now().UTC()
	}

	nameCounts := webdavBasenameCounts(files)
	// Documents the previous run could not fetch are selected regardless of the
	// window: once the completion watermark advances past a lagging mtime, the
	// listing alone would never select them again.
	retrySources := make(map[string]struct{}, len(request.RetrySources))
	for _, source := range request.RetrySources {
		retrySources[source.SourceID] = struct{}{}
	}
	documents := make([]SourceDocument, 0, len(files))
	for _, file := range files {
		if !file.hasModified {
			file.modified = end
		}
		_, retry := retrySources[c.sourceID(file.url)]
		if !retry && (file.modified.Before(start) || file.modified.After(end)) {
			continue
		}
		if !c.isAcceptedExtension(file) || !file.hasSize || file.size > c.sizeThreshold {
			continue
		}
		documents = append(documents, c.buildDocument(file, nameCounts))
	}
	sort.Slice(documents, func(i, j int) bool { return documents[i].SourceID < documents[j].SourceID })

	session := &webdavSyncSession{documents: documents, batchSize: c.batchSize, download: c.downloadFile, retries: retrySources}
	if err := session.applyResume(request.Resume); err != nil {
		return nil, err
	}
	return session, nil
}

// SeedsRetries reports that OpenSync re-selects SyncRequest.RetrySources even
// when their modified time has left the window. A WebDAV listing is always the
// full tree, so the previous run's failures can be re-selected by source id.
func (c *WebDAVConnector) SeedsRetries() bool { return true }

// OpenPrune opens one complete WebDAV prune snapshot session.
func (c *WebDAVConnector) OpenPrune(ctx context.Context, request PruneRequest) (PruneSession, error) {
	files, err := c.listFiles(ctx, c.remotePath)
	if err != nil {
		return nil, err
	}
	documents := make([]SlimDocument, 0, len(files))
	for _, file := range files {
		// The retain set answers whether the source still exists, not whether
		// the connector can download it under the current threshold. Filtering
		// by size here would let DeleteStale remove a stored document whose
		// source is still present once the threshold drops below its size.
		if !c.isAcceptedExtension(file) {
			continue
		}
		documents = append(documents, SlimDocument{SourceID: c.sourceID(file.url)})
	}
	sort.Slice(documents, func(i, j int) bool { return documents[i].SourceID < documents[j].SourceID })
	return &webdavPruneSession{documents: documents, batchSize: c.batchSize}, nil
}

func (c *WebDAVConnector) buildDocument(file webdavFile, nameCounts map[string]int) SourceDocument {
	return SourceDocument{
		SourceID:           c.sourceID(file.url),
		SemanticIdentifier: webdavSemanticIdentifier(file, c.remotePath, nameCounts),
		Extension:          webdavExtension(file.url),
		FetchRef:           &FetchReference{Key: file.url, SizeHint: file.size},
		UpdatedAt:          file.modified,
		SizeBytes:          file.size,
		Fingerprint:        webdavFingerprint(file),
	}
}

// webdavFingerprint identifies one revision from the PROPFIND metadata, which
// is already in hand. SyncRunner compares it with the stored value before it
// fetches a body, so an unchanged file costs no download. Servers that omit
// Last-Modified get an empty fingerprint and are fetched on every poll, because
// nothing in the listing can tell their revisions apart.
func webdavFingerprint(file webdavFile) string {
	if !file.hasModified {
		return ""
	}
	return stableFingerprint(map[string]any{
		"size":     file.size,
		"modified": file.modified.UTC().Format(time.RFC3339Nano),
	})
}

func (c *WebDAVConnector) sourceID(fileURL string) string {
	return "webdav:" + c.baseURL + ":" + fileURL
}

func (c *WebDAVConnector) isAcceptedExtension(file webdavFile) bool {
	ext := webdavExtension(file.url)
	if _, ok := webdavTextExtensions[ext]; ok {
		return true
	}
	if _, ok := webdavDocumentExtensions[ext]; ok {
		return true
	}
	if c.allowImages {
		if _, ok := webdavImageExtensions[ext]; ok {
			return true
		}
	}
	return false
}

type webdavSyncSession struct {
	documents []SourceDocument
	batchSize int
	index     int
	download  func(ctx context.Context, fileURL string) ([]byte, error)
	// retries holds the source ids selected from SyncRequest.RetrySources.
	// applyResume keeps them even when they sort at or before the anchor: the
	// retry set can be attached to a task after its checkpoint was saved.
	retries   map[string]struct{}
	slotsOnce sync.Once
	slots     chan struct{}
}

// downloadSlot returns the session's per-server GET semaphore, creating it on
// first use so a session built directly in a test is bounded too.
func (s *webdavSyncSession) downloadSlot() chan struct{} {
	s.slotsOnce.Do(func() { s.slots = make(chan struct{}, webdavMaxConcurrentDownloads) })
	return s.slots
}

// NextBatch returns the next WebDAV document batch.
func (s *webdavSyncSession) NextBatch(ctx context.Context) (SyncBatch, error) {
	if s.index >= len(s.documents) {
		return SyncBatch{}, io.EOF
	}
	end := s.index + s.batchSize
	if end > len(s.documents) {
		end = len(s.documents)
	}
	batchDocuments := s.documents[s.index:end]
	batch := SyncBatch{Documents: batchDocuments, Checkpoint: webdavSyncCheckpoint(batchDocuments[len(batchDocuments)-1])}
	s.index = end
	return batch, nil
}

// Close closes the WebDAV sync session.
func (s *webdavSyncSession) Close() error {
	return nil
}

// MaxOutstandingBatches bounds how many WebDAV batches may wait in the shared
// queue. Each batch holds at most batchSize documents and at most
// webdavMaxConcurrentDownloads GETs run at once, so a large catch-up from one
// server cannot occupy the shared workers and delay an unrelated source.
func (s *webdavSyncSession) MaxOutstandingBatches() int {
	return webdavMaxOutstandingBatches
}

// Fetch downloads a selected WebDAV file. SyncRunner calls it only for a
// document whose fingerprint differs from the stored one. A download failure
// is a per-document skip, not a task failure: before fetching became lazy this
// file was dropped from the listing and the run still completed, and one
// unreadable file must not fail every later retry of the task.
//
// A body this connector can never deliver, empty or above the download cap, is
// reported as ineligible instead: retrying it until the file changes only holds
// the watermark back and re-lists every later file on every poll.
func (s *webdavSyncSession) Fetch(ctx context.Context, ref FetchReference) ([]byte, error) {
	slots := s.downloadSlot()
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-slots }()

	blob, err := s.download(ctx, ref.Key)
	if err != nil {
		if errors.Is(err, errWebDAVResponseTooLarge) {
			return nil, fmt.Errorf("%w: %s: %v", ErrDocumentIneligible, ref.Key, err)
		}
		return nil, fmt.Errorf("%w: %s: %v", ErrDocumentSkipped, ref.Key, err)
	}
	if len(blob) == 0 {
		return nil, fmt.Errorf("%w: %s returned an empty body", ErrDocumentIneligible, ref.Key)
	}
	return blob, nil
}

// applyResume advances past the last committed WebDAV document when retrying a task.
// Retry sources stay in the session even when they sort at or before the anchor:
// another run may attach them to a task whose checkpoint already passed them, and
// dropping them would commit an empty retry set while they stay unfetched.
func (s *webdavSyncSession) applyResume(checkpoint *SyncCheckpoint) error {
	if checkpoint == nil {
		return nil
	}
	sourceID := firstNonEmpty(checkpoint.SourceID, checkpoint.Cursor)
	if sourceID == "" {
		return fmt.Errorf("webdav sync checkpoint has no source anchor: %w", ErrSyncResumeInvalid)
	}
	anchor := -1
	for index, doc := range s.documents {
		if doc.SourceID == sourceID {
			anchor = index
			break
		}
	}
	if anchor < 0 {
		return fmt.Errorf("webdav resume anchor %q was not found in the current listing: %w", sourceID, ErrSyncResumeInvalid)
	}
	kept := make([]SourceDocument, 0, len(s.documents)-anchor)
	for index, doc := range s.documents {
		if index <= anchor {
			if _, retry := s.retries[doc.SourceID]; !retry {
				continue
			}
		}
		kept = append(kept, doc)
	}
	s.documents = kept
	s.index = 0
	return nil
}

// webdavSyncCheckpoint returns a resume point after a committed WebDAV document.
func webdavSyncCheckpoint(doc SourceDocument) *SyncCheckpoint {
	updatedAt := doc.UpdatedAt
	return &SyncCheckpoint{
		Cursor:    doc.SourceID,
		SourceID:  doc.SourceID,
		UpdatedAt: &updatedAt,
	}
}

type webdavPruneSession struct {
	documents []SlimDocument
	batchSize int
	index     int
}

// NextBatch returns the next WebDAV prune snapshot batch.
func (s *webdavPruneSession) NextBatch(ctx context.Context) (PruneBatch, error) {
	if s.index >= len(s.documents) {
		return PruneBatch{}, io.EOF
	}
	end := s.index + s.batchSize
	if end > len(s.documents) {
		end = len(s.documents)
	}
	batch := PruneBatch{Documents: s.documents[s.index:end]}
	s.index = end
	return batch, nil
}

// Close closes the WebDAV prune session.
func (s *webdavPruneSession) Close() error {
	return nil
}

type webdavFile struct {
	url         string
	isDir       bool
	size        int64
	hasSize     bool
	modified    time.Time
	hasModified bool
}

type webdavClient struct {
	baseURL    string
	username   string
	password   string
	httpClient *http.Client
}

// listRecursive lists every file under target using Depth-1 PROPFIND walks.
func (c *webdavClient) listRecursive(ctx context.Context, target string) ([]webdavFile, error) {
	var files []webdavFile
	visited := map[string]struct{}{}
	var walk func(current string) error
	walk = func(current string) error {
		key := webDAVPathKey(current)
		if _, ok := visited[key]; ok {
			return nil
		}
		visited[key] = struct{}{}

		items, err := c.propfind(ctx, current)
		if err != nil {
			return err
		}
		for _, item := range items {
			if webDAVPathKey(item.url) == key {
				continue // the collection itself
			}
			if item.isDir {
				if err := walk(item.url); err != nil {
					return err
				}
				continue
			}
			files = append(files, item)
		}
		return nil
	}
	if err := walk(target); err != nil {
		return nil, err
	}
	return files, nil
}

// propfind issues a Depth-1 PROPFIND and parses the multistatus response.
func (c *webdavClient) propfind(ctx context.Context, target string) ([]webdavFile, error) {
	resolved, err := c.resolve(target)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{"Depth": "1", "Content-Type": "application/xml"}
	if c.username != "" {
		headers["Authorization"] = "Basic " + basicAuthHeader(c.username, c.password)
	}
	resp, err := connectorRequest(ctx, connectorRequestOptions{
		Method:  "PROPFIND",
		RawURL:  resolved,
		Body:    []byte(webdavPropfindBody),
		Headers: headers,
		Timeout: webdavRequestTimeout,
		Base:    c.httpClient,
	})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus {
		return nil, &webdavStatusError{status: resp.StatusCode, url: resolved}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxWebDAVResponseSize))
	if err != nil {
		return nil, err
	}
	return parseWebDAVMultistatus(data, c.baseURL)
}

// download fetches a file body over GET, bounded by the connector's configured
// size threshold. The listing filter already drops files above it; this bound
// also covers a server that under-reports a file's size.
func (c *webdavClient) download(ctx context.Context, fileURL string, limit int64) ([]byte, error) {
	headers := map[string]string{}
	if c.username != "" {
		headers["Authorization"] = "Basic " + basicAuthHeader(c.username, c.password)
	}
	if limit <= 0 {
		limit = defaultWebDAVSizeThreshold
	}
	downloadCtx, cancelDownload := context.WithTimeout(ctx, webdavDownloadBudget(limit))
	defer cancelDownload()
	resp, err := connectorRequest(downloadCtx, connectorRequestOptions{
		Method:        http.MethodGet,
		RawURL:        fileURL,
		Headers:       headers,
		HeaderTimeout: webdavDownloadHeaderTimeout,
		Base:          c.httpClient,
	})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &webdavStatusError{status: resp.StatusCode, url: fileURL}
	}
	body := newIdleTimeoutReader(resp.Body, webdavBodyIdleTimeout, cancelDownload)
	defer body.Stop()
	// One byte past the limit is what proves a body is oversized. At
	// math.MaxInt64 that extra byte cannot exist, and limit+1 would overflow to
	// a negative count, which makes LimitReader report EOF before reading.
	readLimit := limit
	if limit < math.MaxInt64 {
		readLimit = limit + 1
	}
	blob, err := io.ReadAll(io.LimitReader(body, readLimit))
	if err != nil {
		return nil, err
	}
	if int64(len(blob)) > limit {
		return nil, fmt.Errorf("%w: webdav response exceeds maximum size of %d bytes", errWebDAVResponseTooLarge, limit)
	}
	return blob, nil
}

// webdavDownloadBudget returns the total time one download may take: the floor
// budget plus the time a body of the allowed size needs at the minimum accepted
// rate. A caller with a shorter deadline still wins through the parent context,
// and the result never exceeds the connector lock lifetime that bounds a task.
func webdavDownloadBudget(limit int64) time.Duration {
	budget := webdavDownloadFloorTimeout
	if limit <= 0 || webdavDownloadMinRate <= 0 {
		return budget
	}
	rate := float64(webdavDownloadMinRate)
	if float64(limit)/rate > float64(math.MaxInt64)/float64(time.Second) {
		return webdavMaxDownloadBudget
	}
	transfer := time.Duration(float64(limit) / rate * float64(time.Second))
	if transfer > webdavMaxDownloadBudget-budget {
		return webdavMaxDownloadBudget
	}
	return budget + transfer
}

// idleTimeoutReader cancels its request when a read waits longer than idle, so
// a body that stops arriving ends the transfer instead of parking the caller.
// The deadline restarts on every completed read, which keeps a slow but
// progressing download alive.
type idleTimeoutReader struct {
	body  io.Reader
	timer *time.Timer
	idle  time.Duration
}

func newIdleTimeoutReader(body io.Reader, idle time.Duration, expire func()) *idleTimeoutReader {
	r := &idleTimeoutReader{body: body, idle: idle}
	r.timer = time.AfterFunc(idle, expire)
	return r
}

func (r *idleTimeoutReader) Read(p []byte) (int, error) {
	n, err := r.body.Read(p)
	r.timer.Reset(r.idle)
	return n, err
}

func (r *idleTimeoutReader) Stop() {
	r.timer.Stop()
}

// resolve joins a server-relative path or href onto the configured base URL.
func (c *webdavClient) resolve(target string) (string, error) {
	base, err := url.Parse(c.baseURL)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return "", fmt.Errorf("invalid WebDAV base URL")
	}
	return resolveWebDAVURL(c.baseURL, target)
}

// resolveWebDAVURL joins a target onto a WebDAV base URL without letting a
// leading slash discard a non-root mount path.
func resolveWebDAVURL(baseURL, target string) (string, error) {
	base, err := url.Parse(baseURL)
	if err != nil {
		return "", err
	}
	ref, err := url.Parse(target)
	if err != nil {
		return "", err
	}
	if ref.IsAbs() || ref.Host != "" {
		if ref.Scheme == "" {
			ref.Scheme = base.Scheme
		}
		if ref.Scheme != base.Scheme || ref.Host != base.Host {
			return "", fmt.Errorf("webdav href resolves to a different origin than base URL: %s", ref.String())
		}
		return ref.String(), nil
	}
	resolved := *base
	switch {
	case base.Path == "" || base.Path == "/":
		resolved.Path = ref.Path
	case ref.Path == base.Path || strings.HasPrefix(ref.Path, base.Path+"/"):
		resolved.Path = ref.Path
	default:
		resolved.Path = strings.TrimRight(base.Path, "/") + "/" + strings.TrimLeft(ref.Path, "/")
	}
	resolved.RawPath = ""
	resolved.RawQuery = ref.RawQuery
	resolved.Fragment = ref.Fragment
	return resolved.String(), nil
}

type webdavStatusError struct {
	status int
	url    string
}

func (e *webdavStatusError) Error() string {
	return fmt.Sprintf("webdav request failed with status %d for %s", e.status, e.url)
}

type webdavMultistatus struct {
	Responses []webdavResponse `xml:"response"`
}

type webdavResponse struct {
	Href     string         `xml:"href"`
	Propstat webdavPropstat `xml:"propstat"`
}

type webdavPropstat struct {
	Prop webdavProp `xml:"prop"`
}

type webdavProp struct {
	ResourceType    webdavResourceType `xml:"resourcetype"`
	ContentLength   string             `xml:"getcontentlength"`
	GetLastModified string             `xml:"getlastmodified"`
}

type webdavResourceType struct {
	Collection *string `xml:"collection"`
}

// parseWebDAVMultistatus converts a PROPFIND multistatus document into files.
func parseWebDAVMultistatus(data []byte, baseURL string) ([]webdavFile, error) {
	var status webdavMultistatus
	if err := xml.Unmarshal(data, &status); err != nil {
		return nil, fmt.Errorf("failed to parse WebDAV PROPFIND response: %w", err)
	}
	if _, err := url.Parse(baseURL); err != nil {
		return nil, fmt.Errorf("invalid WebDAV base URL")
	}
	files := make([]webdavFile, 0, len(status.Responses))
	for _, response := range status.Responses {
		href := strings.TrimSpace(response.Href)
		if href == "" {
			continue
		}
		fileURL, err := resolveWebDAVURL(baseURL, href)
		if err != nil {
			continue
		}
		file := webdavFile{
			url:   fileURL,
			isDir: response.Propstat.Prop.ResourceType.Collection != nil,
		}
		if raw := strings.TrimSpace(response.Propstat.Prop.ContentLength); raw != "" {
			if size, err := strconv.ParseInt(raw, 10, 64); err == nil && size >= 0 {
				file.size = size
				file.hasSize = true
			}
		}
		if modified := parseFeedTime(response.Propstat.Prop.GetLastModified); !modified.IsZero() {
			file.modified = modified
			file.hasModified = true
		}
		files = append(files, file)
	}
	return files, nil
}

// webdavBasenameCounts counts basename occurrences across a listing.
func webdavBasenameCounts(files []webdavFile) map[string]int {
	counts := map[string]int{}
	for _, file := range files {
		counts[webdavBasename(file.url)]++
	}
	return counts
}

// webdavSemanticIdentifier prefers the file name, or the relative path when
// the name is not unique within one listing.
func webdavSemanticIdentifier(file webdavFile, remotePath string, nameCounts map[string]int) string {
	fileName := webdavBasename(file.url)
	if nameCounts[fileName] <= 1 {
		return fileName
	}
	parsed, err := url.Parse(file.url)
	if err != nil {
		return fileName
	}
	relative := strings.TrimPrefix(parsed.Path, remotePath)
	relative = strings.TrimPrefix(relative, "/")
	if relative == "" {
		return fileName
	}
	return strings.ReplaceAll(relative, "/", " / ")
}

func webdavBasename(fileURL string) string {
	parsed, err := url.Parse(fileURL)
	if err != nil {
		return ""
	}
	return path.Base(parsed.Path)
}

// webDAVPathKey normalizes a URL or server path to a comparable path key.
func webDAVPathKey(value string) string {
	parsed, err := url.Parse(value)
	if err != nil {
		return value
	}
	key := strings.TrimRight(parsed.Path, "/")
	if key == "" {
		return "/"
	}
	return key
}

func webdavExtension(fileURL string) string {
	parsed, err := url.Parse(fileURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(path.Ext(parsed.Path))
}

// normalizeWebDAVPath normalizes a remote path the same way as the connector config.
func normalizeWebDAVPath(remotePath string) string {
	remotePath = strings.TrimSpace(remotePath)
	if remotePath == "" {
		return "/"
	}
	if !strings.HasPrefix(remotePath, "/") {
		remotePath = "/" + remotePath
	}
	if strings.HasSuffix(remotePath, "/") && remotePath != "/" {
		remotePath = strings.TrimRight(remotePath, "/")
	}
	return remotePath
}

// webDAVSizeThreshold returns the configured blob size threshold. Both the sync
// listing and the download bound use it verbatim, so a file the threshold allows
// must sync. Prune deliberately ignores it: its retain set answers whether the
// source still exists, and dropping an oversized file there would let
// DeleteStale remove a stored document whose source is still present.
func webDAVSizeThreshold() int64 {
	if n := common.GetEnvInt("BLOB_STORAGE_SIZE_THRESHOLD", 0); n > 0 {
		return int64(n)
	}
	return int64(defaultWebDAVSizeThreshold)
}
