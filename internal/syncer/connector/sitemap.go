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
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"go.uber.org/zap"
	"golang.org/x/net/html"

	"ragflow/internal/common"
	"ragflow/internal/utility"
)

const (
	defaultSitemapBatchSize = 10
	defaultSitemapUserAgent = "RAGFlow-SitemapConnector/1.0"
	maxSitemapDepth         = 5
	maxSitemapFetches       = 1000
	maxSitemapRedirects     = 10
	maxSitemapFileSize      = 64 * 1024 * 1024
	sitemapFetchTimeout     = 60 * time.Second
)

// sitemapMaxDecompressedSize caps the decompressed size of a gzipped sitemap.
// It is a package variable so tests can shrink it without allocating 64 MiB.
var sitemapMaxDecompressedSize int64 = maxSitemapFileSize

// sitemapFetchFunc downloads one URL and returns its body and Content-Type.
type sitemapFetchFunc func(ctx context.Context, rawURL string) ([]byte, string, error)

// sitemapAssertURLSafe is the SSRF guard, indirected so tests can stub DNS resolution.
var sitemapAssertURLSafe = common.AssertURLSafe

// SitemapConnector ingests the web pages listed in a sitemap.xml.
//
// It supports plain and gzip-compressed (.xml.gz) urlset sitemaps and
// sitemapindex files (recursively, up to maxSitemapDepth levels), incremental polling via <lastmod>, HTML to Markdown
// extraction, PDF documents served directly, and optional discovery of PDF
// links inside HTML pages. Sitemaps are a public XML standard (sitemaps.org),
// so there is no vendor SDK: every request is a plain HTTP GET guarded by the
// shared SSRF checks.
type SitemapConnector struct {
	sitemapURL          string
	batchSize           int
	userAgent           string
	urlFilter           *regexp.Regexp
	urlExcludeFilter    *regexp.Regexp
	followPDFLinks      bool
	restrictPDFToDomain bool

	fetch sitemapFetchFunc
}

// NewSitemapConnector creates a sitemap connector from connector config.
func NewSitemapConnector(config map[string]any) (*SitemapConnector, error) {
	sitemapURL := strings.TrimSpace(stringConfig(config["sitemap_url"]))
	userAgent := strings.TrimSpace(stringConfig(config["user_agent"]))
	if userAgent == "" {
		userAgent = defaultSitemapUserAgent
	}

	var urlFilter *regexp.Regexp
	if pattern := strings.TrimSpace(stringConfig(config["url_filter"])); pattern != "" {
		compiled, err := regexp.Compile(pattern)
		if err != nil {
			return nil, fmt.Errorf("url_filter is not a valid regex: %w", err)
		}
		urlFilter = compiled
	}

	var urlExcludeFilter *regexp.Regexp
	if pattern := strings.TrimSpace(stringConfig(config["url_exclude_filter"])); pattern != "" {
		compiled, err := regexp.Compile(pattern)
		if err != nil {
			return nil, fmt.Errorf("url_exclude_filter is not a valid regex: %w", err)
		}
		urlExcludeFilter = compiled
	}

	connector := &SitemapConnector{
		sitemapURL:          sitemapURL,
		batchSize:           configInt(config["batch_size"], defaultSitemapBatchSize),
		userAgent:           userAgent,
		urlFilter:           urlFilter,
		urlExcludeFilter:    urlExcludeFilter,
		followPDFLinks:      configBoolDefault(config["follow_pdf_links"], false),
		restrictPDFToDomain: configBoolDefault(config["restrict_pdf_to_domain"], true),
	}
	connector.fetch = connector.fetchRemote
	return connector, nil
}

// Validate validates sitemap settings and checks that the root sitemap can be
// fetched and parsed. A sitemap that lists no URL at all is valid here: a site
// that has removed its last page must still reach OpenPrune so the stale
// documents are deleted. A sitemap that lists URLs of which none passes the
// filter is not, because prune would delete every indexed document for it, as
// it would after a mistyped filter edit; the same applies when the listing is
// empty only because part of the sitemap could not be read. Whether a saved
// configuration lists any matching URL at all is checked in
// ValidateConnectorSetting.
func (c *SitemapConnector) Validate(ctx context.Context) error {
	_, err := c.validate(ctx)
	return err
}

// errUnreadableEmptyListing is returned for a listing that is empty only because
// part of the sitemap could not be read. An empty listing is valid (the site may
// have removed its last page), but sync would complete such a listing with
// nothing to index and advance its window, so pages that did not change during
// the outage would never be picked up after it recovers.
var errUnreadableEmptyListing = errors.New("sitemap lists no URLs, but part of it could not be read (nested sitemap failed, was skipped or is malformed)")

// errNoMatchingURLs is returned for a sitemap that lists URLs of which none
// passes the filters: syncing it would index nothing, and pruning it would
// delete every indexed document.
var errNoMatchingURLs = errors.New("sitemap contains no URLs matching the filter")

func (c *SitemapConnector) validate(ctx context.Context) ([]sitemapEntry, error) {
	if c == nil {
		return nil, fmt.Errorf("sitemap connector is nil")
	}
	if c.sitemapURL == "" {
		return nil, fmt.Errorf("sitemap URL is required")
	}
	if err := validateSitemapURL(c.sitemapURL); err != nil {
		return nil, err
	}
	if c.batchSize <= 0 {
		return nil, fmt.Errorf("batch_size must be a positive integer")
	}
	entries, degraded, err := c.listEntriesDetailed(ctx, false)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 && degraded {
		return nil, errUnreadableEmptyListing
	}
	if len(entries) > 0 && !c.anyURLMatches(entries) {
		return nil, errNoMatchingURLs
	}
	return entries, nil
}

// ValidateConnectorSetting validates sitemap settings from an unsaved config and
// checks that the sitemap lists at least one URL accepted by the filter.
func (c *SitemapConnector) ValidateConnectorSetting(ctx context.Context, request map[string]any) error {
	ctx, cancel := context.WithTimeout(ctx, connectorSettingValidationTimeout)
	defer cancel()
	entries, err := c.validate(ctx)
	if err != nil {
		return err
	}
	if !c.anyURLMatches(entries) {
		return errNoMatchingURLs
	}
	return nil
}

// anyURLMatches reports whether at least one entry passes the URL filters.
func (c *SitemapConnector) anyURLMatches(entries []sitemapEntry) bool {
	for _, entry := range entries {
		if c.urlMatches(entry.loc) {
			return true
		}
	}
	return false
}

// OpenSync opens one sitemap sync session.
//
// Page bodies are fetched lazily, batch by batch, inside NextBatch so that a
// large sitemap never has to be materialized in memory. Documents carry a
// content fingerprint, so unchanged pages are skipped by the runner before
// being re-indexed even when the sitemap exposes no usable <lastmod>.
func (c *SitemapConnector) OpenSync(ctx context.Context, request SyncRequest) (SyncSession, error) {
	entries, degraded, err := c.listEntriesDetailed(ctx, false)
	if err != nil {
		return nil, err
	}
	// Validate runs before every task but lists the sitemap on its own, so a
	// child that fails only for this listing is caught here, not there.
	if len(entries) == 0 && degraded {
		return nil, errUnreadableEmptyListing
	}

	incremental := !request.FromBeginning && request.WindowStart != nil
	pending := make([]sitemapEntry, 0, len(entries))
	for _, entry := range entries {
		if incremental {
			// Pages without <lastmod> cannot be attributed to an incremental window;
			// they are only picked up by a full sync.
			if entry.lastmod.IsZero() {
				continue
			}
			if beforeOrAtWindowStart(entry.lastmodEnd(), request.WindowStart) || afterWindowEnd(entry.lastmod, request.WindowEnd) {
				continue
			}
		}
		pending = append(pending, entry)
	}

	session := &sitemapSyncSession{
		connector: c,
		pending:   pending,
		seen:      make(map[string]struct{}, len(entries)),
	}
	for _, entry := range entries {
		session.seen[entry.loc] = struct{}{}
	}
	if err := session.applyResume(request.Resume); err != nil {
		return nil, err
	}
	return session, nil
}

// OpenPrune opens one complete sitemap prune snapshot session.
//
// The retained set decides which indexed documents are deleted, so a listing
// that may be missing pages is an error here instead of a best-effort result:
// OpenPrune fails when a nested sitemap cannot be fetched or has an unusable
// location, when the walk hits a limit before reaching every referenced
// sitemap, or when a page needed for PDF discovery cannot be fetched.
//
// When PDF link discovery is enabled the HTML pages are fetched so that the
// discovered PDFs are part of the retained set; otherwise they would be pruned
// as stale right after being indexed.
func (c *SitemapConnector) OpenPrune(ctx context.Context, request PruneRequest) (PruneSession, error) {
	entries, err := c.listEntries(ctx, true)
	if err != nil {
		return nil, err
	}
	// Validate checks this too, but it lists the sitemap on its own: a response
	// that differs between the two requests, or a filter edited in between, must
	// not turn into a snapshot that retains nothing. A sitemap that lists no URL
	// at all is still a valid snapshot, since the site may have removed its last page.
	if len(entries) > 0 && !c.anyURLMatches(entries) {
		return nil, errNoMatchingURLs
	}

	documents := make([]SlimDocument, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		seen[entry.loc] = struct{}{}
		if !c.urlMatches(entry.loc) {
			continue
		}
		documents = append(documents, SlimDocument{SourceID: sitemapSourceID(entry.loc)})
	}

	if c.followPDFLinks {
		for _, entry := range entries {
			if !c.urlMatches(entry.loc) {
				continue
			}
			body, contentType, err := c.fetch(ctx, entry.loc)
			if err != nil {
				return nil, fmt.Errorf("sitemap prune snapshot is incomplete: failed to fetch %s for PDF discovery: %w", entry.loc, err)
			}
			if isPDFResponse(contentType, body) {
				continue
			}
			for _, pdfURL := range c.discoverPDFLinks(body, entry.loc) {
				if _, exists := seen[pdfURL]; exists {
					continue
				}
				seen[pdfURL] = struct{}{}
				documents = append(documents, SlimDocument{SourceID: sitemapSourceID(pdfURL)})
			}
		}
	}

	return &sitemapPruneSession{documents: documents, batchSize: c.batchSize}, nil
}

// listEntries walks the sitemap (and nested sitemap indexes) and returns the
// deduplicated entries in document order. URL filters are applied by callers.
//
// Every sitemap URL is fetched at most once (a sitemapindex that references
// itself or an ancestor is skipped) and the walk stops after maxSitemapFetches
// attempts, failed ones included, so one connector configuration cannot trigger
// unbounded egress. A sitemapindex reached again at a shallower depth than before is
// expanded again from its parsed copy, so that the depth limit applies to the
// shortest path to a sitemap rather than to whichever reference came first.
//
// By default the listing is best effort: a nested sitemap that cannot be
// fetched, or an entry without a location, is logged and skipped so that one
// bad child does not stop a sync. With complete set, any of those conditions,
// and any limit that leaves a referenced sitemap unvisited, is an error
// instead, because a caller that treats the result as the full set of live
// pages (prune) would otherwise delete the documents of the pages it missed.
// The same caller also gets strict XML parsing, so a malformed response cannot
// pass as an empty sitemap.
func (c *SitemapConnector) listEntries(ctx context.Context, complete bool) ([]sitemapEntry, error) {
	entries, _, err := c.listEntriesDetailed(ctx, complete)
	return entries, err
}

// listEntriesDetailed is listEntries that also reports whether the listing is
// degraded: part of the sitemap was skipped or read leniently (a nested sitemap
// failed or was invalid, a location was blank, a limit stopped the walk, or a
// document was malformed). A degraded listing that is empty must not be
// mistaken for a site that really lists no pages.
func (c *SitemapConnector) listEntriesDetailed(ctx context.Context, complete bool) ([]sitemapEntry, bool, error) {
	w := &sitemapWalk{
		connector: c,
		ctx:       ctx,
		complete:  complete,
		seen:      make(map[string]struct{}),
		visited:   make(map[string]int),
		documents: make(map[string]*sitemapDocument),
		unreached: make(map[string]struct{}),
	}
	if err := w.walk(c.sitemapURL, 0); err != nil {
		return nil, false, err
	}
	if err := w.checkUnreached(); err != nil {
		return nil, false, err
	}
	return w.entries, w.degraded, nil
}

// sitemapWalk is the state of one listEntriesDetailed call.
type sitemapWalk struct {
	connector *SitemapConnector
	ctx       context.Context
	complete  bool

	degraded bool
	entries  []sitemapEntry
	seen     map[string]struct{}
	// visited maps each sitemap URL to the shallowest depth it was reached at;
	// documents keeps the ones that were fetched and parsed.
	visited   map[string]int
	documents map[string]*sitemapDocument
	// unreached holds nested sitemaps that a limit stopped the walk from
	// fetching. One may still be reached through another reference, at a
	// shallower depth, later in the walk; the rest are a gap in the listing.
	unreached map[string]struct{}
	// fetched counts sitemap fetches started, failed ones included, so that a
	// sitemap index full of broken children cannot exceed maxSitemapFetches.
	fetched int
}

// walk visits one sitemap at the given depth and everything it references.
func (w *sitemapWalk) walk(sitemapURL string, depth int) error {
	if depth > maxSitemapDepth {
		common.Warn("sitemap: max depth reached, stopping", zap.String("url", sitemapURL))
		w.unreached[sitemapURL] = struct{}{}
		return nil
	}
	document, parsed := w.documents[sitemapURL]
	prevDepth, seenBefore := w.visited[sitemapURL]
	if seenBefore {
		if !parsed || !document.isIndex || prevDepth <= depth {
			// Already expanded at this depth or shallower, or it failed the
			// first time and is not retried.
			common.Warn("sitemap: nested sitemap already visited, skipping", zap.String("url", sitemapURL))
			return nil
		}
		w.visited[sitemapURL] = depth
		return w.expand(document, depth)
	}
	if w.fetched >= maxSitemapFetches {
		common.Warn("sitemap: maximum number of sitemap fetches reached, stopping",
			zap.String("url", sitemapURL), zap.Int("max", maxSitemapFetches))
		w.unreached[sitemapURL] = struct{}{}
		return nil
	}
	w.visited[sitemapURL] = depth
	document, err := w.load(sitemapURL, depth)
	if err != nil || document == nil {
		return err
	}
	return w.expand(document, depth)
}

// load fetches and parses one sitemap. The root, and every sitemap of a complete
// listing, must load: a failure is an error. In a best-effort listing a failing
// nested sitemap is logged and skipped (nil document, nil error) and the listing
// is marked degraded.
func (w *sitemapWalk) load(sitemapURL string, depth int) (*sitemapDocument, error) {
	if err := validateSitemapURL(sitemapURL); err != nil {
		if depth == 0 {
			return nil, err
		}
		if w.complete {
			return nil, fmt.Errorf("invalid nested sitemap URL %q: %w", sitemapURL, err)
		}
		common.Warn("sitemap: skipping invalid nested sitemap URL",
			zap.String("url", sitemapURL), zap.Error(err))
		w.degraded = true
		return nil, nil
	}
	w.fetched++
	body, _, err := w.connector.fetch(w.ctx, sitemapURL)
	if err != nil {
		if depth == 0 || w.complete {
			return nil, fmt.Errorf("failed to fetch sitemap %s: %w", sitemapURL, err)
		}
		common.Warn("sitemap: failed to fetch nested sitemap",
			zap.String("url", sitemapURL), zap.Error(err))
		w.degraded = true
		return nil, nil
	}
	document, err := parseSitemapXML(body, w.complete)
	if err != nil {
		return nil, fmt.Errorf("failed to parse sitemap XML from %s: %w", sitemapURL, err)
	}
	w.documents[sitemapURL] = document
	if document.blankLocs > 0 || document.lenient {
		w.degraded = true
	}
	if w.complete && document.blankLocs > 0 {
		return nil, fmt.Errorf("sitemap %s has %d entries without a <loc>", sitemapURL, document.blankLocs)
	}
	return document, nil
}

// expand walks the children of a sitemap index, or collects the entries of a
// urlset, deduplicated by location.
func (w *sitemapWalk) expand(document *sitemapDocument, depth int) error {
	if document.isIndex {
		for _, child := range document.sitemaps {
			if err := w.walk(child, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	for _, entry := range document.entries {
		if _, exists := w.seen[entry.loc]; exists {
			continue
		}
		w.seen[entry.loc] = struct{}{}
		w.entries = append(w.entries, entry)
	}
	return nil
}

// checkUnreached handles the sitemaps a limit kept the walk from fetching. A
// limit only leaves a gap in the listing for a sitemap that no other reference
// reached: a cycle back to the root, or a sitemap that a shorter path visited
// later, is not one. A gap is an error for a complete listing and marks a
// best-effort one as degraded.
func (w *sitemapWalk) checkUnreached() error {
	for sitemapURL := range w.unreached {
		if _, done := w.visited[sitemapURL]; done {
			continue
		}
		if w.complete {
			return fmt.Errorf("sitemap listing is incomplete: %s was not fetched because the depth or fetch limit was reached", sitemapURL)
		}
		w.degraded = true
	}
	return nil
}

// urlMatches reports whether a URL passes the optional url_filter regex and
// is not rejected by the optional url_exclude_filter regex.
func (c *SitemapConnector) urlMatches(rawURL string) bool {
	if c.urlFilter != nil && !c.urlFilter.MatchString(rawURL) {
		return false
	}
	return c.urlExcludeFilter == nil || !c.urlExcludeFilter.MatchString(rawURL)
}

// buildDocument downloads one URL and converts it into a source document.
// It returns nil when the page must be skipped (fetch error or empty content).
func (c *SitemapConnector) buildDocument(ctx context.Context, rawURL string, lastmod time.Time, parentURL string) (*SourceDocument, []string) {
	if err := validateSitemapURL(rawURL); err != nil {
		common.Warn("sitemap: skipping invalid page URL", zap.String("url", rawURL), zap.Error(err))
		return nil, nil
	}
	body, contentType, err := c.fetch(ctx, rawURL)
	if err != nil {
		common.Warn("sitemap: failed to fetch page", zap.String("url", rawURL), zap.Error(err))
		return nil, nil
	}

	updatedAt := lastmod
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}

	var (
		blob      []byte
		extension string
		pdfLinks  []string
	)
	if isPDFResponse(contentType, body) {
		if len(body) == 0 {
			common.Debug("sitemap: empty PDF, skipping", zap.String("url", rawURL))
			return nil, nil
		}
		blob = body
		extension = ".pdf"
	} else {
		if c.followPDFLinks {
			pdfLinks = c.discoverPDFLinks(body, rawURL)
		}
		text, err := sitemapHTMLToMarkdown(body)
		if err != nil {
			common.Warn("sitemap: failed to parse page", zap.String("url", rawURL), zap.Error(err))
			return nil, pdfLinks
		}
		if strings.TrimSpace(text) == "" {
			common.Debug("sitemap: empty content, skipping", zap.String("url", rawURL))
			return nil, pdfLinks
		}
		blob = []byte(text)
		extension = ".md"
	}

	metadata := map[string]any{
		"sitemap_url": c.sitemapURL,
		"url":         rawURL,
	}
	if parentURL != "" {
		metadata["parent_url"] = parentURL
	}
	return &SourceDocument{
		SourceID:           sitemapSourceID(rawURL),
		SemanticIdentifier: sitemapSemanticIdentifier(rawURL),
		Extension:          extension,
		Blob:               blob,
		UpdatedAt:          updatedAt,
		SizeBytes:          int64(len(blob)),
		Metadata:           metadata,
		Fingerprint:        contentFingerprint(blob),
	}, pdfLinks
}

// discoverPDFLinks returns the absolute PDF links found in an HTML page that
// pass the optional same-domain restriction and are not rejected by
// url_exclude_filter.
func (c *SitemapConnector) discoverPDFLinks(body []byte, pageURL string) []string {
	links := extractPDFLinks(body, pageURL)
	if !c.restrictPDFToDomain && c.urlExcludeFilter == nil {
		return links
	}
	sitemapHost := hostOf(c.sitemapURL)
	filtered := links[:0]
	for _, link := range links {
		if c.urlExcludeFilter != nil && c.urlExcludeFilter.MatchString(link) {
			continue
		}
		if c.restrictPDFToDomain && hostOf(link) != sitemapHost {
			continue
		}
		filtered = append(filtered, link)
	}
	return filtered
}

// fetchRemote downloads rawURL with SSRF protection, manual redirect handling
// that re-validates every hop, the configured User-Agent, and a hard size cap.
func (c *SitemapConnector) fetchRemote(ctx context.Context, rawURL string) ([]byte, string, error) {
	currentURL := rawURL
	for redirects := 0; redirects <= maxSitemapRedirects; redirects++ {
		hostname, resolvedIP, err := sitemapAssertURLSafe(currentURL)
		if err != nil {
			return nil, "", err
		}
		client := utility.PinnedHTTPClient(hostname, resolvedIP, sitemapFetchTimeout)
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, currentURL, nil)
		if err != nil {
			return nil, "", fmt.Errorf("failed to create request: %w", err)
		}
		req.Header.Set("User-Agent", c.userAgent)
		resp, err := client.Do(req) // `#nosec` G107
		if err != nil {
			return nil, "", fmt.Errorf("failed to fetch URL: %w", err)
		}

		switch resp.StatusCode {
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
			location := resp.Header.Get("Location")
			resp.Body.Close()
			if location == "" {
				return nil, "", fmt.Errorf("redirect response missing Location header")
			}
			base, parseErr := url.Parse(currentURL)
			if parseErr != nil {
				return nil, "", parseErr
			}
			next, resolveErr := base.Parse(location)
			if resolveErr != nil {
				return nil, "", resolveErr
			}
			currentURL = next.String()
			continue
		}

		if resp.StatusCode >= 400 {
			resp.Body.Close()
			return nil, "", fmt.Errorf("remote URL returned HTTP %d", resp.StatusCode)
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxSitemapFileSize+1))
		contentType := strings.ToLower(resp.Header.Get("Content-Type"))
		resp.Body.Close()
		if readErr != nil {
			return nil, "", fmt.Errorf("failed to read remote content: %w", readErr)
		}
		if int64(len(data)) > maxSitemapFileSize {
			return nil, "", fmt.Errorf("remote file exceeds the maximum allowed size of %d bytes", maxSitemapFileSize)
		}
		return data, contentType, nil
	}
	return nil, "", fmt.Errorf("exceeded %d redirects fetching %s", maxSitemapRedirects, rawURL)
}

// sitemapSyncSession streams sitemap pages and then the PDFs discovered in them.
type sitemapSyncSession struct {
	connector *SitemapConnector

	pending []sitemapEntry // sitemap URLs still to fetch
	index   int

	seen        map[string]struct{}
	pendingPDFs []sitemapPDFLink // discovered PDFs, emitted after the sitemap pass
	pdfIndex    int
}

// sitemapPDFLink is a PDF discovered inside an HTML page.
type sitemapPDFLink struct {
	url       string
	parentURL string
}

// NextBatch fetches and returns the next batch of documents.
func (s *sitemapSyncSession) NextBatch(ctx context.Context) (SyncBatch, error) {
	batchSize := s.connector.batchSize
	documents := make([]SourceDocument, 0, batchSize)

	for s.index < len(s.pending) && len(documents) < batchSize {
		if err := ctx.Err(); err != nil {
			return SyncBatch{}, err
		}
		entry := s.pending[s.index]
		s.index++
		if !s.connector.urlMatches(entry.loc) {
			continue
		}
		doc, pdfLinks := s.connector.buildDocument(ctx, entry.loc, entry.lastmod, "")
		for _, pdfURL := range pdfLinks {
			if _, exists := s.seen[pdfURL]; exists {
				continue
			}
			s.seen[pdfURL] = struct{}{}
			s.pendingPDFs = append(s.pendingPDFs, sitemapPDFLink{url: pdfURL, parentURL: entry.loc})
		}
		if doc != nil {
			documents = append(documents, *doc)
		}
	}

	if len(documents) == 0 {
		for s.pdfIndex < len(s.pendingPDFs) && len(documents) < batchSize {
			if err := ctx.Err(); err != nil {
				return SyncBatch{}, err
			}
			link := s.pendingPDFs[s.pdfIndex]
			s.pdfIndex++
			doc, _ := s.connector.buildDocument(ctx, link.url, time.Time{}, link.parentURL)
			if doc != nil {
				documents = append(documents, *doc)
			}
		}
	}

	if len(documents) == 0 {
		return SyncBatch{}, io.EOF
	}
	return SyncBatch{Documents: documents, Checkpoint: sitemapSyncCheckpoint(documents[len(documents)-1])}, nil
}

// Close closes the sitemap sync session.
func (s *sitemapSyncSession) Close() error {
	return nil
}

// applyResume advances past the last committed sitemap page when retrying a task.
//
// Only sitemap-listed URLs can anchor a partial resume. A checkpoint taken
// during the PDF pass anchors on the PDF itself (see sitemapSyncCheckpoint);
// that anchor is not a sitemap-listed URL, so ErrSyncResumeInvalid is returned
// here and the runner restarts the whole window. Skipping past the parent page
// instead would silently drop any of its PDFs that were not committed yet.
func (s *sitemapSyncSession) applyResume(checkpoint *SyncCheckpoint) error {
	if checkpoint == nil {
		return nil
	}
	sourceID := firstNonEmpty(checkpoint.SourceID, checkpoint.Cursor)
	if sourceID == "" {
		return fmt.Errorf("sitemap sync checkpoint has no source anchor: %w", ErrSyncResumeInvalid)
	}
	for index, entry := range s.pending {
		if sitemapSourceID(entry.loc) == sourceID {
			s.index = index + 1
			return nil
		}
	}
	return fmt.Errorf("sitemap resume anchor %q was not found in the current sitemap: %w", sourceID, ErrSyncResumeInvalid)
}

// sitemapSyncCheckpoint returns a resume point after a committed document.
//
// The anchor is the document's own SourceID, never the parent page. A
// checkpoint taken during the PDF pass therefore anchors on the PDF itself;
// that anchor is not a sitemap-listed URL, so applyResume reports
// ErrSyncResumeInvalid and the runner restarts the window instead of skipping
// the parent page and silently dropping the PDFs that had not been committed
// yet (those PDFs are only known again once the parent page is re-fetched).
func sitemapSyncCheckpoint(doc SourceDocument) *SyncCheckpoint {
	updatedAt := doc.UpdatedAt
	return &SyncCheckpoint{
		Cursor:    doc.SourceID,
		SourceID:  doc.SourceID,
		UpdatedAt: &updatedAt,
	}
}

type sitemapPruneSession struct {
	documents []SlimDocument
	batchSize int
	index     int
}

// NextBatch returns the next sitemap prune snapshot batch.
func (s *sitemapPruneSession) NextBatch(ctx context.Context) (PruneBatch, error) {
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

// Close closes the sitemap prune session.
func (s *sitemapPruneSession) Close() error {
	return nil
}

// sitemapEntry is one <url> element of a urlset.
type sitemapEntry struct {
	loc     string
	lastmod time.Time
	// dateOnly is set when <lastmod> has no time of day (YYYY-MM-DD).
	dateOnly bool
}

// lastmodEnd returns the time OpenSync compares with the window start. A date
// without a time covers the whole day in the site's unstated time zone, and that
// day ends last at UTC-12, 36 hours after the UTC midnight stored in lastmod;
// comparing that end keeps a page edited on that day after the previous sync
// started. Other values are compared as parsed.
func (e sitemapEntry) lastmodEnd() time.Time {
	if e.dateOnly {
		return e.lastmod.Add(36 * time.Hour)
	}
	return e.lastmod
}

// sitemapDocument is a parsed sitemap or sitemap index.
type sitemapDocument struct {
	isIndex  bool
	sitemaps []string
	entries  []sitemapEntry
	// blankLocs counts <sitemap> or <url> elements dropped for a missing or
	// blank <loc>. The page or child sitemap they stand for may still exist.
	blankLocs int
	// lenient is set when the payload is not a well-formed sitemap and was only
	// readable with the lenient parser, which may have dropped content.
	lenient bool
}

type sitemapXMLRoot struct {
	XMLName  xml.Name
	Sitemaps []sitemapXMLLoc `xml:"sitemap"`
	URLs     []sitemapXMLURL `xml:"url"`
}

type sitemapXMLLoc struct {
	Loc string `xml:"loc"`
}

type sitemapXMLURL struct {
	Loc     string `xml:"loc"`
	Lastmod string `xml:"lastmod"`
}

// decodeSitemapPayload transparently gunzips .xml.gz payloads (detected by the
// gzip magic bytes) and bounds the decompressed size.
func decodeSitemapPayload(data []byte) ([]byte, error) {
	if len(data) < 2 || data[0] != 0x1f || data[1] != 0x8b {
		return data, nil
	}
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to open gzipped sitemap: %w", err)
	}
	defer reader.Close()

	decompressed, err := io.ReadAll(io.LimitReader(reader, sitemapMaxDecompressedSize+1))
	if err != nil {
		return nil, fmt.Errorf("failed to decompress gzipped sitemap: %w", err)
	}
	if int64(len(decompressed)) > sitemapMaxDecompressedSize {
		return nil, fmt.Errorf("decompressed sitemap exceeds the maximum allowed size of %d bytes", sitemapMaxDecompressedSize)
	}
	return decompressed, nil
}

// parseSitemapXML parses a urlset or sitemapindex payload, gzipped or plain.
//
// With strict set, anything that is not a well-formed, structurally valid
// sitemap is an error (see checkStrictSitemapStructure). Only such a document
// can yield a valid empty listing; prune relies on that, because an empty
// listing makes it delete every indexed document.
//
// Without strict the parser is best effort, which suits a sync that indexes
// whatever it can read: a document that fails the strict checks is read
// leniently and flagged (sitemapDocument.lenient) so callers can tell that
// content may be missing.
func parseSitemapXML(data []byte, strict bool) (*sitemapDocument, error) {
	data, err := decodeSitemapPayload(data)
	if err != nil {
		return nil, err
	}
	// XML allows one UTF-8 byte order mark at the very start, and the decoder
	// reports it as text. Drop it here so only a misplaced one is rejected.
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	document, err := decodeSitemapDocument(data, true)
	if err == nil || strict {
		return document, err
	}
	document, err = decodeSitemapDocument(data, false)
	if err != nil {
		return nil, err
	}
	document.lenient = true
	return document, nil
}

func decodeSitemapDocument(data []byte, strict bool) (*sitemapDocument, error) {
	if strict {
		// encoding/xml drops whatever it does not bind (unknown elements with
		// everything inside them, text, and everything after the first root),
		// so a decoded document can look complete without being so.
		if err := checkStrictSitemapStructure(data); err != nil {
			return nil, err
		}
	}
	var root sitemapXMLRoot
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.Strict = strict
	if err := decoder.Decode(&root); err != nil {
		return nil, err
	}
	document := &sitemapDocument{}
	switch strings.ToLower(root.XMLName.Local) {
	case "sitemapindex":
		document.isIndex = true
		for _, item := range root.Sitemaps {
			loc := strings.TrimSpace(item.Loc)
			if loc == "" {
				document.blankLocs++
				continue
			}
			document.sitemaps = append(document.sitemaps, loc)
		}
	case "urlset":
		for _, item := range root.URLs {
			loc := strings.TrimSpace(item.Loc)
			if loc == "" {
				document.blankLocs++
				continue
			}
			lastmod, dateOnly := parseSitemapLastmod(item.Lastmod)
			document.entries = append(document.entries, sitemapEntry{loc: loc, lastmod: lastmod, dateOnly: dateOnly})
		}
	default:
		return nil, fmt.Errorf("unexpected root element <%s>", root.XMLName.Local)
	}
	return document, nil
}

// checkStrictSitemapStructure walks every token of a payload and accepts only
// a well-formed document of this shape:
//
//	<urlset>      one root, whose children are all <url>
//	<sitemapindex> one root, whose children are all <sitemap>
//
// Inside an entry any other element is allowed (<loc>, <lastmod>, and the
// extension elements such as image:image or news:news), but not another <url>
// or <sitemap>, at any depth, since the decoder reads only direct children.
// Text outside the entries, a second root, content after the root other than
// whitespace, comments and processing instructions, and mismatched or stray
// tags (the strict decoder reports those) are errors.
func checkStrictSitemapStructure(data []byte) error {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.Strict = true
	var shape sitemapShape
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			if !shape.seenRoot {
				return fmt.Errorf("no root element")
			}
			return nil
		}
		if err != nil {
			return err
		}
		if err := shape.accept(token); err != nil {
			return err
		}
	}
}

// sitemapShape tracks where checkStrictSitemapStructure is in the document.
type sitemapShape struct {
	depth     int
	seenRoot  bool
	rootName  string
	childName string // the only element allowed directly under the root
}

func (s *sitemapShape) accept(token xml.Token) error {
	switch t := token.(type) {
	case xml.StartElement:
		err := s.start(t.Name.Local)
		s.depth++
		return err
	case xml.EndElement:
		s.depth--
	case xml.CharData:
		if s.depth <= 1 && len(bytes.TrimSpace(t)) > 0 {
			return fmt.Errorf("unexpected text outside the sitemap entries")
		}
	case xml.Directive:
		if s.seenRoot {
			return fmt.Errorf("unexpected directive after the root element")
		}
	}
	return nil
}

func (s *sitemapShape) start(local string) error {
	switch {
	case s.depth == 0:
		return s.startRoot(local)
	case s.depth == 1:
		if local != s.childName {
			return fmt.Errorf("unexpected <%s> element in <%s>", local, s.rootName)
		}
	case strings.EqualFold(local, "url") || strings.EqualFold(local, "sitemap"):
		return fmt.Errorf("unexpected nested <%s> element inside <%s>", local, s.childName)
	}
	return nil
}

func (s *sitemapShape) startRoot(local string) error {
	if s.seenRoot {
		return fmt.Errorf("unexpected content after the root element")
	}
	switch strings.ToLower(local) {
	case "urlset":
		s.childName = "url"
	case "sitemapindex":
		s.childName = "sitemap"
	default:
		return fmt.Errorf("unexpected root element <%s>", local)
	}
	s.seenRoot = true
	s.rootName = local
	return nil
}

// parseSitemapLastmod parses W3C Datetime values used by <lastmod> and reports
// whether the value is a date without a time.
func parseSitemapLastmod(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
		"2006-01-02T15:04Z07:00",
		"2006-01-02T15:04",
		time.DateOnly,
	}
	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC(), layout == time.DateOnly
		}
	}
	common.Debug("sitemap: unrecognised lastmod format", zap.String("value", value))
	return time.Time{}, false
}

// validateSitemapURL checks scheme/host shape and the SSRF guard.
func validateSitemapURL(rawURL string) error {
	if rawURL == "" {
		return fmt.Errorf("URL is required")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return fmt.Errorf("URL must be a valid http or https URL: %q", rawURL)
	}
	if _, _, err := sitemapAssertURLSafe(rawURL); err != nil {
		return err
	}
	return nil
}

// isPDFResponse reports whether a response is a PDF by Content-Type or magic bytes.
func isPDFResponse(contentType string, body []byte) bool {
	return strings.Contains(strings.ToLower(contentType), "application/pdf") || utility.BytesLooksLikePDF(body)
}

// sitemapSourceID returns the stable MD5-keyed sitemap document ID ("sitemap:<md5>").
func sitemapSourceID(rawURL string) string {
	sum := md5.Sum([]byte(rawURL))
	return "sitemap:" + hex.EncodeToString(sum[:])
}

// sitemapSemanticIdentifier strips the scheme so the name is a valid storage key.
func sitemapSemanticIdentifier(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	identifier := parsed.Host + parsed.Path
	if parsed.RawQuery != "" {
		identifier += "?" + parsed.RawQuery
	}
	if parsed.Fragment != "" {
		identifier += "#" + parsed.Fragment
	}
	identifier = strings.Trim(identifier, "/")
	if identifier == "" {
		return rawURL
	}
	return identifier
}

// hostOf returns the lower-cased host of a URL, or "" when unparsable.
func hostOf(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Host)
}

// sitemapHTMLToMarkdown converts a page to Markdown, dropping navigation chrome.
func sitemapHTMLToMarkdown(body []byte) (string, error) {
	converter := newMarkdownConverter()
	converter.Remove("script", "style", "noscript", "nav", "header", "footer", "aside", "form", "iframe", "svg")
	out, err := converter.ConvertString(string(body))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// extractPDFLinks returns absolute <a href> links whose path ends in .pdf
// (query strings and fragments are ignored, so "/manual.pdf?download=1" counts).
func extractPDFLinks(body []byte, pageURL string) []string {
	base, err := url.Parse(pageURL)
	if err != nil {
		return nil
	}
	var links []string
	tokenizer := html.NewTokenizer(bytes.NewReader(body))
	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			return links
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokenizer.Token()
			if token.Data != "a" {
				continue
			}
			for _, attr := range token.Attr {
				if attr.Key != "href" {
					continue
				}
				resolved, err := base.Parse(strings.TrimSpace(attr.Val))
				if err != nil || !strings.HasSuffix(strings.ToLower(resolved.Path), ".pdf") {
					continue
				}
				links = append(links, resolved.String())
			}
		}
	}
}
