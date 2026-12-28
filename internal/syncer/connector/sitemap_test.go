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
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// sitemapFixture is an in-memory site: URL -> (Content-Type, body).
type sitemapFixture map[string][2]string

func (f sitemapFixture) fetch(ctx context.Context, rawURL string) ([]byte, string, error) {
	entry, ok := f[rawURL]
	if !ok {
		return nil, "", fmt.Errorf("not found: %s", rawURL)
	}
	return []byte(entry[1]), entry[0], nil
}

const sitemapTestIndex = `<?xml version="1.0" encoding="UTF-8"?>
<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <sitemap><loc>https://example.com/sitemap-pages.xml</loc></sitemap>
  <sitemap><loc>https://example.com/sitemap-missing.xml</loc></sitemap>
  <sitemap><loc>https://example.com/sitemap.xml</loc></sitemap>
  <sitemap><loc>https://example.com/sitemap-pages.xml</loc></sitemap>
</sitemapindex>`

const sitemapTestURLSet = `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url><loc>https://example.com/old</loc><lastmod>2026-01-01</lastmod></url>
  <url><loc>https://example.com/new</loc><lastmod>2026-01-03T10:00:00.123Z</lastmod></url>
  <url><loc>https://example.com/future</loc><lastmod>2026-01-06T00:00:00+00:00</lastmod></url>
  <url><loc>https://example.com/undated</loc></url>
  <url><loc>https://example.com/brochure.pdf</loc><lastmod>2026-01-02</lastmod></url>
  <url><loc>https://example.com/new</loc></url>
</urlset>`

func newSitemapTestConnector(t *testing.T, config map[string]any, fixture sitemapFixture) *SitemapConnector {
	t.Helper()
	restore := sitemapAssertURLSafe
	sitemapAssertURLSafe = func(rawURL string) (string, string, error) { return "example.com", "203.0.113.10", nil }
	t.Cleanup(func() { sitemapAssertURLSafe = restore })

	if _, ok := config["sitemap_url"]; !ok {
		config["sitemap_url"] = "https://example.com/sitemap.xml"
	}
	connector, err := NewSitemapConnector(config)
	if err != nil {
		t.Fatalf("NewSitemapConnector failed: %v", err)
	}
	connector.fetch = fixture.fetch
	return connector
}

func defaultSitemapFixture() sitemapFixture {
	return sitemapFixture{
		"https://example.com/sitemap.xml":                       {"application/xml", sitemapTestIndex},
		"https://example.com/sitemap-pages.xml":                 {"application/xml", sitemapTestURLSet},
		"https://example.com/old":                               {"text/html; charset=utf-8", `<html><head><title>Old</title></head><body><nav><a href="/">Home</a></nav><main><h1>Old page</h1><p>Old body</p></main><footer>Footer</footer></body></html>`},
		"https://example.com/new":                               {"text/html", `<html><body><main><h1>New page</h1><p>New body with <a href="/docs/guide.pdf">a guide</a> and <a href="https://cdn.other.org/ext.pdf">an external one</a> and <a href="/docs/manual.pdf?download=1#page=2">a download link</a>.</p></main></body></html>`},
		"https://example.com/future":                            {"text/html", `<html><body><p>Future body</p></body></html>`},
		"https://example.com/undated":                           {"text/html", `<html><body><p>Undated body</p></body></html>`},
		"https://example.com/brochure.pdf":                      {"application/pdf", "%PDF-1.4 brochure"},
		"https://example.com/docs/guide.pdf":                    {"application/octet-stream", "%PDF-1.7 guide"},
		"https://cdn.other.org/ext.pdf":                         {"application/pdf", "%PDF-1.7 external"},
		"https://example.com/docs/manual.pdf?download=1#page=2": {"application/pdf", "%PDF-1.7 manual"},
	}
}

// completeSitemapFixture is defaultSitemapFixture without the child sitemap
// that cannot be fetched, so every sitemap the index references is reachable.
func completeSitemapFixture() sitemapFixture {
	fixture := defaultSitemapFixture()
	fixture["https://example.com/sitemap.xml"] = [2]string{"application/xml", strings.Replace(sitemapTestIndex, "  <sitemap><loc>https://example.com/sitemap-missing.xml</loc></sitemap>\n", "", 1)}
	return fixture
}

func drainSitemapSession(t *testing.T, session SyncSession) ([]SyncBatch, []SourceDocument) {
	t.Helper()
	var (
		batches   []SyncBatch
		documents []SourceDocument
	)
	for {
		batch, err := session.NextBatch(context.Background())
		if errors.Is(err, io.EOF) {
			return batches, documents
		}
		if err != nil {
			t.Fatalf("NextBatch failed: %v", err)
		}
		batches = append(batches, batch)
		documents = append(documents, batch.Documents...)
	}
}

func sitemapDocIDs(documents []SourceDocument) []string {
	ids := make([]string, 0, len(documents))
	for _, doc := range documents {
		ids = append(ids, doc.Metadata["url"].(string))
	}
	return ids
}

func expectedSitemapSourceID(rawURL string) string {
	sum := md5.Sum([]byte(rawURL))
	return "sitemap:" + hex.EncodeToString(sum[:])
}

// TestSitemapConnectorFullSync verifies index recursion, deduplication,
// HTML to Markdown conversion, PDF detection, and batch checkpoints.
func TestSitemapConnectorFullSync(t *testing.T) {
	connector := newSitemapTestConnector(t, map[string]any{"batch_size": 2}, defaultSitemapFixture())

	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, WindowEnd: mustTime(t, "2026-01-05T00:00:00Z")})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	batches, documents := drainSitemapSession(t, session)

	want := []string{"https://example.com/old", "https://example.com/new", "https://example.com/future", "https://example.com/undated", "https://example.com/brochure.pdf"}
	if got := sitemapDocIDs(documents); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("documents = %v, want %v", got, want)
	}
	if len(batches) != 3 {
		t.Fatalf("batches = %d, want 3", len(batches))
	}
	if batches[0].Checkpoint == nil || batches[0].Checkpoint.SourceID != expectedSitemapSourceID("https://example.com/new") {
		t.Fatalf("first checkpoint = %+v", batches[0].Checkpoint)
	}

	old := documents[0]
	if old.SourceID != expectedSitemapSourceID("https://example.com/old") {
		t.Fatalf("source id = %s", old.SourceID)
	}
	if old.SemanticIdentifier != "example.com/old" {
		t.Fatalf("semantic identifier = %q", old.SemanticIdentifier)
	}
	if old.Extension != ".md" {
		t.Fatalf("extension = %q, want .md", old.Extension)
	}
	if body := string(old.Blob); !strings.Contains(body, "# Old page") || !strings.Contains(body, "Old body") || strings.Contains(body, "Home") || strings.Contains(body, "Footer") {
		t.Fatalf("markdown body = %q", body)
	}
	if old.UpdatedAt != mustTime(t, "2026-01-01T00:00:00Z") {
		t.Fatalf("updated at = %v", old.UpdatedAt)
	}
	if old.Fingerprint == "" || old.Metadata["sitemap_url"] != "https://example.com/sitemap.xml" {
		t.Fatalf("fingerprint/metadata = %q / %v", old.Fingerprint, old.Metadata)
	}

	pdf := documents[4]
	if pdf.Extension != ".pdf" || string(pdf.Blob) != "%PDF-1.4 brochure" {
		t.Fatalf("pdf document = %+v", pdf)
	}
	if pdf.SemanticIdentifier != "example.com/brochure.pdf" {
		t.Fatalf("pdf semantic identifier = %q", pdf.SemanticIdentifier)
	}
}

// TestSitemapConnectorIncrementalSync verifies <lastmod> window filtering.
func TestSitemapConnectorIncrementalSync(t *testing.T) {
	connector := newSitemapTestConnector(t, map[string]any{}, defaultSitemapFixture())

	// At 12:00 UTC on 2026-01-02, 2026-01-01 has ended in every time zone but
	// 2026-01-02 has not: old falls before the window and brochure.pdf does not.
	start := mustTime(t, "2026-01-02T12:00:00Z")
	session, err := connector.OpenSync(t.Context(), SyncRequest{WindowStart: &start, WindowEnd: mustTime(t, "2026-01-04T00:00:00Z")})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	_, documents := drainSitemapSession(t, session)

	want := []string{"https://example.com/new", "https://example.com/brochure.pdf"}
	if got := sitemapDocIDs(documents); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("incremental documents = %v, want %v", got, want)
	}
	if documents[0].UpdatedAt != mustTime(t, "2026-01-03T10:00:00.123Z") {
		t.Fatalf("fractional lastmod not preserved: %v", documents[0].UpdatedAt)
	}
}

// TestSitemapConnectorIncrementalSyncDateOnlyLastmod verifies that a <lastmod>
// without a time keeps a page in the window until that day has ended in every
// time zone. A page edited after the previous sync started still carries the
// same date.
func TestSitemapConnectorIncrementalSyncDateOnlyLastmod(t *testing.T) {
	fixture := sitemapFixture{
		"https://example.com/sitemap.xml": {"application/xml", `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url><loc>https://example.com/today</loc><lastmod>2026-01-02</lastmod></url>
  <url><loc>https://example.com/yesterday</loc><lastmod>2026-01-01</lastmod></url>
</urlset>`},
		"https://example.com/today":     {"text/html", `<html><body><p>Today body</p></body></html>`},
		"https://example.com/yesterday": {"text/html", `<html><body><p>Yesterday body</p></body></html>`},
	}
	connector := newSitemapTestConnector(t, map[string]any{}, fixture)

	cases := []struct {
		name        string
		windowStart string
		want        []string
	}{
		// The previous sync started at 15:00 UTC on 2026-01-02, and /today was
		// edited after it. 2026-01-01 had ended in every time zone by 12:00 UTC.
		{"same day", "2026-01-02T15:00:00Z", []string{"https://example.com/today"}},
		// 02:00 UTC is 21:00 on 2026-01-01 in New York (UTC-5), so a site that
		// dates pages in local time can still stamp an edit 2026-01-01.
		{"previous day west of UTC", "2026-01-02T02:00:00Z", []string{"https://example.com/today", "https://example.com/yesterday"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start := mustTime(t, tc.windowStart)
			session, err := connector.OpenSync(t.Context(), SyncRequest{WindowStart: &start, WindowEnd: start.Add(5 * time.Minute)})
			if err != nil {
				t.Fatalf("OpenSync failed: %v", err)
			}
			_, documents := drainSitemapSession(t, session)
			if got := sitemapDocIDs(documents); strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("incremental documents = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestSitemapConnectorURLFilter verifies the url_filter regex and its validation.
func TestSitemapConnectorURLFilter(t *testing.T) {
	connector := newSitemapTestConnector(t, map[string]any{"url_filter": `/(old|new)$`}, defaultSitemapFixture())
	if err := connector.Validate(t.Context()); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	_, documents := drainSitemapSession(t, session)
	want := []string{"https://example.com/old", "https://example.com/new"}
	if got := sitemapDocIDs(documents); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("filtered documents = %v, want %v", got, want)
	}

	if _, err := NewSitemapConnector(map[string]any{"sitemap_url": "https://example.com/sitemap.xml", "url_filter": "("}); err == nil {
		t.Fatalf("invalid regex accepted")
	}

	noMatch := newSitemapTestConnector(t, map[string]any{"url_filter": `/nothing-here$`}, defaultSitemapFixture())
	if err := noMatch.ValidateConnectorSetting(t.Context(), nil); err == nil || !strings.Contains(err.Error(), "no URLs matching") {
		t.Fatalf("ValidateConnectorSetting with non-matching filter = %v", err)
	}
}

// TestSitemapConnectorFollowPDFLinks verifies PDF discovery, domain restriction,
// deduplication, and the PDF-anchored checkpoint of the PDF pass.
func TestSitemapConnectorFollowPDFLinks(t *testing.T) {
	restricted := newSitemapTestConnector(t, map[string]any{"follow_pdf_links": true, "url_filter": "/new$"}, defaultSitemapFixture())
	session, err := restricted.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	batches, documents := drainSitemapSession(t, session)
	want := []string{"https://example.com/new", "https://example.com/docs/guide.pdf", "https://example.com/docs/manual.pdf?download=1#page=2"}
	if got := sitemapDocIDs(documents); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("restricted documents = %v, want %v", got, want)
	}
	guide := documents[1]
	if guide.Extension != ".pdf" || guide.Metadata["parent_url"] != "https://example.com/new" {
		t.Fatalf("discovered pdf = %+v", guide)
	}
	// The PDF-pass checkpoint anchors on the PDF itself, not on the parent
	// page, so a retry cannot skip the parent and drop uncommitted PDFs.
	last := batches[len(batches)-1]
	wantPDFAnchor := expectedSitemapSourceID("https://example.com/docs/manual.pdf?download=1#page=2")
	if last.Checkpoint == nil || last.Checkpoint.SourceID != wantPDFAnchor {
		t.Fatalf("pdf pass checkpoint = %+v, want pdf anchor %q", last.Checkpoint, wantPDFAnchor)
	}

	open := newSitemapTestConnector(t, map[string]any{"follow_pdf_links": "true", "restrict_pdf_to_domain": false, "url_filter": "/new$"}, defaultSitemapFixture())
	session, err = open.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	_, documents = drainSitemapSession(t, session)
	want = []string{"https://example.com/new", "https://example.com/docs/guide.pdf", "https://cdn.other.org/ext.pdf", "https://example.com/docs/manual.pdf?download=1#page=2"}
	if got := sitemapDocIDs(documents); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("unrestricted documents = %v, want %v", got, want)
	}
}

// TestSitemapConnectorOpenPrune verifies the slim snapshot, including discovered PDFs.
func TestSitemapConnectorOpenPrune(t *testing.T) {
	connector := newSitemapTestConnector(t, map[string]any{"batch_size": 10}, completeSitemapFixture())
	session, err := connector.OpenPrune(t.Context(), PruneRequest{})
	if err != nil {
		t.Fatalf("OpenPrune failed: %v", err)
	}
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	if len(batch.Documents) != 5 || batch.Documents[0].SourceID != expectedSitemapSourceID("https://example.com/old") {
		t.Fatalf("prune snapshot = %+v", batch.Documents)
	}
	if _, err := session.NextBatch(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("prune EOF = %v", err)
	}

	withPDFs := newSitemapTestConnector(t, map[string]any{"batch_size": 10, "follow_pdf_links": true}, completeSitemapFixture())
	session, err = withPDFs.OpenPrune(t.Context(), PruneRequest{})
	if err != nil {
		t.Fatalf("OpenPrune failed: %v", err)
	}
	batch, err = session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	if len(batch.Documents) != 7 || batch.Documents[5].SourceID != expectedSitemapSourceID("https://example.com/docs/guide.pdf") {
		t.Fatalf("prune snapshot with pdf discovery = %+v", batch.Documents)
	}
}

// TestSitemapConnectorResume verifies retry resumes after the committed anchor.
func TestSitemapConnectorResume(t *testing.T) {
	connector := newSitemapTestConnector(t, map[string]any{"batch_size": 2}, defaultSitemapFixture())
	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	first, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}

	resumed, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, Resume: first.Checkpoint})
	if err != nil {
		t.Fatalf("resume OpenSync failed: %v", err)
	}
	_, documents := drainSitemapSession(t, resumed)
	want := []string{"https://example.com/future", "https://example.com/undated", "https://example.com/brochure.pdf"}
	if got := sitemapDocIDs(documents); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("resumed documents = %v, want %v", got, want)
	}

	if _, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, Resume: &SyncCheckpoint{}}); !errors.Is(err, ErrSyncResumeInvalid) {
		t.Fatalf("empty resume anchor error = %v", err)
	}
	if _, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, Resume: &SyncCheckpoint{SourceID: "sitemap:gone"}}); !errors.Is(err, ErrSyncResumeInvalid) {
		t.Fatalf("unknown resume anchor error = %v", err)
	}
}

// TestSitemapConnectorResumeAfterPDFPass verifies that a checkpoint taken during
// the PDF pass anchors on the PDF itself and cannot resume past it: the anchor is
// not a sitemap-listed URL, so OpenSync reports ErrSyncResumeInvalid and the
// runner restarts the window. Anchoring on the parent page instead would skip the
// parent and silently drop any of its PDFs that had not been committed yet.
func TestSitemapConnectorResumeAfterPDFPass(t *testing.T) {
	connector := newSitemapTestConnector(t, map[string]any{
		"batch_size":       1,
		"follow_pdf_links": true,
		"url_filter":       "/new$",
	}, defaultSitemapFixture())
	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	batches, documents := drainSitemapSession(t, session)
	if len(documents) != 3 { // new page + guide.pdf + manual.pdf
		t.Fatalf("documents = %d, want 3", len(documents))
	}

	// batches: [new], [guide.pdf], [manual.pdf]. The first PDF-pass batch
	// checkpoint must anchor on the PDF itself.
	pdfBatch := batches[1]
	if pdfBatch.Checkpoint == nil {
		t.Fatalf("pdf pass batch has no checkpoint")
	}
	if got, want := pdfBatch.Checkpoint.SourceID, expectedSitemapSourceID("https://example.com/docs/guide.pdf"); got != want {
		t.Fatalf("pdf pass checkpoint = %q, want %q", got, want)
	}

	// Resuming from a PDF anchor must be rejected so the runner restarts the
	// window instead of skipping the parent page and losing manual.pdf.
	if _, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, Resume: pdfBatch.Checkpoint}); !errors.Is(err, ErrSyncResumeInvalid) {
		t.Fatalf("resume from pdf anchor error = %v, want ErrSyncResumeInvalid", err)
	}
}

// TestSitemapConnectorValidate verifies configuration and reachability checks.
func TestSitemapConnectorValidate(t *testing.T) {
	fixture := defaultSitemapFixture()
	connector := newSitemapTestConnector(t, map[string]any{}, fixture)
	if err := connector.ValidateConnectorSetting(t.Context(), nil); err != nil {
		t.Fatalf("ValidateConnectorSetting failed: %v", err)
	}

	cases := map[string]map[string]any{
		"missing url":  {"sitemap_url": ""},
		"ftp scheme":   {"sitemap_url": "ftp://example.com/sitemap.xml"},
		"unreachable":  {"sitemap_url": "https://example.com/missing.xml"},
		"empty urlset": {"sitemap_url": "https://example.com/empty.xml"},
		"not xml":      {"sitemap_url": "https://example.com/not-xml"},
	}
	fixture["https://example.com/empty.xml"] = [2]string{"application/xml", `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"></urlset>`}
	fixture["https://example.com/not-xml"] = [2]string{"text/html", `<html><body>nope</body></html>`}
	for name, config := range cases {
		t.Run(name, func(t *testing.T) {
			connector := newSitemapTestConnector(t, config, fixture)
			if err := connector.ValidateConnectorSetting(t.Context(), nil); err == nil {
				t.Fatalf("ValidateConnectorSetting accepted %v", config)
			}
		})
	}
}

// TestSitemapConnectorSkipsBrokenPages verifies fetch failures and empty pages
// are skipped without aborting the sync.
func TestSitemapConnectorSkipsBrokenPages(t *testing.T) {
	fixture := defaultSitemapFixture()
	delete(fixture, "https://example.com/old")
	fixture["https://example.com/new"] = [2]string{"text/html", `<html><body><nav>only chrome</nav></body></html>`}
	connector := newSitemapTestConnector(t, map[string]any{}, fixture)

	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	_, documents := drainSitemapSession(t, session)
	want := []string{"https://example.com/future", "https://example.com/undated", "https://example.com/brochure.pdf"}
	if got := sitemapDocIDs(documents); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("documents = %v, want %v", got, want)
	}
}

// TestSitemapConnectorValidateAcceptsEmptySitemap verifies that task validation
// lets a valid but empty sitemap through, so a prune task can delete the
// documents of a site that removed its last page, while saving the settings
// still requires at least one matching URL.
func TestSitemapConnectorValidateAcceptsEmptySitemap(t *testing.T) {
	fixture := sitemapFixture{"https://example.com/sitemap.xml": {"application/xml", `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"></urlset>`}}
	connector := newSitemapTestConnector(t, map[string]any{}, fixture)
	if err := connector.Validate(t.Context()); err != nil {
		t.Fatalf("Validate rejected an empty sitemap: %v", err)
	}
	if err := connector.ValidateConnectorSetting(t.Context(), nil); err == nil {
		t.Fatal("ValidateConnectorSetting accepted an empty sitemap")
	}
	if got := sitemapPruneSourceIDs(t, connector); len(got) != 0 {
		t.Fatalf("prune snapshot of an empty sitemap = %v, want none", got)
	}

	unreachable := newSitemapTestConnector(t, map[string]any{"sitemap_url": "https://example.com/missing.xml"}, fixture)
	if err := unreachable.Validate(t.Context()); err == nil {
		t.Fatal("Validate accepted an unreachable sitemap")
	}
}

// TestSitemapConnectorOpenPruneRejectsIncompleteListing verifies that a prune
// snapshot that may be missing live pages is refused, because the runner
// deletes every indexed document absent from it, while a sync over the same
// source still returns the pages it could list.
func TestSitemapConnectorOpenPruneRejectsIncompleteListing(t *testing.T) {
	const urlsetOpen = `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`
	const indexOpen = `<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`
	healthy := [2]string{"application/xml", urlsetOpen + `<url><loc>https://example.com/a</loc></url></urlset>`}
	page := [2]string{"text/html", "<html><body><p>page</p></body></html>"}

	cases := map[string]struct {
		fixture sitemapFixture
		config  map[string]any
		wantErr string
		wantURL []string // pages a sync still returns
	}{
		"child sitemap fetch fails": {
			fixture: sitemapFixture{
				"https://example.com/sitemap.xml": {"application/xml", indexOpen + `<sitemap><loc>https://example.com/ok.xml</loc></sitemap><sitemap><loc>https://example.com/down.xml</loc></sitemap></sitemapindex>`},
				"https://example.com/ok.xml":      healthy,
				"https://example.com/a":           page,
			},
			wantErr: "down.xml",
			wantURL: []string{"https://example.com/a"},
		},
		"child sitemap URL is not allowed": {
			fixture: sitemapFixture{
				"https://example.com/sitemap.xml": {"application/xml", indexOpen + `<sitemap><loc>https://example.com/ok.xml</loc></sitemap><sitemap><loc>ftp://example.com/bad.xml</loc></sitemap></sitemapindex>`},
				"https://example.com/ok.xml":      healthy,
				"https://example.com/a":           page,
			},
			wantErr: "bad.xml",
			wantURL: []string{"https://example.com/a"},
		},
		"child sitemap without a location": {
			fixture: sitemapFixture{
				"https://example.com/sitemap.xml": {"application/xml", indexOpen + `<sitemap><loc>https://example.com/ok.xml</loc></sitemap><sitemap><loc>  </loc></sitemap></sitemapindex>`},
				"https://example.com/ok.xml":      healthy,
				"https://example.com/a":           page,
			},
			wantErr: "without a <loc>",
			wantURL: []string{"https://example.com/a"},
		},
		"page without a location": {
			fixture: sitemapFixture{
				"https://example.com/sitemap.xml": {"application/xml", urlsetOpen + `<url><loc>https://example.com/a</loc></url><url><lastmod>2026-01-01</lastmod></url></urlset>`},
				"https://example.com/a":           page,
			},
			wantErr: "without a <loc>",
			wantURL: []string{"https://example.com/a"},
		},
		"page fetch for PDF discovery fails": {
			fixture: sitemapFixture{
				"https://example.com/sitemap.xml": {"application/xml", urlsetOpen + `<url><loc>https://example.com/a</loc></url><url><loc>https://example.com/b</loc></url></urlset>`},
				"https://example.com/a":           {"text/html", `<html><body><p>a</p><a href="/a.pdf">pdf</a></body></html>`},
			},
			config:  map[string]any{"follow_pdf_links": true},
			wantErr: "https://example.com/b",
			wantURL: []string{"https://example.com/a"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			config := map[string]any{}
			for key, value := range tc.config {
				config[key] = value
			}
			connector := newSitemapTestConnector(t, config, tc.fixture)
			if _, err := connector.OpenPrune(t.Context(), PruneRequest{}); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("OpenPrune error = %v, want one containing %q", err, tc.wantErr)
			}
			if tc.config == nil {
				if got := sitemapSyncURLs(t, connector); !slices.Equal(got, tc.wantURL) {
					t.Fatalf("sync documents = %v, want %v", got, tc.wantURL)
				}
			}
		})
	}
}

// TestSitemapConnectorOpenPruneNestingLimits verifies that a prune snapshot is
// refused when the depth or fetch limit left a referenced sitemap unfetched,
// and that the outcome does not depend on the order of the references.
func TestSitemapConnectorOpenPruneNestingLimits(t *testing.T) {
	const indexOpen = `<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`
	leaf := [2]string{"application/xml", `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc>https://example.com/a</loc></url></urlset>`}
	chain := func(refs ...string) sitemapFixture {
		// root -> index-0 -> ... -> index-(maxSitemapDepth-1) -> leaf puts the
		// leaf one level deeper than the walk follows.
		fixture := sitemapFixture{"https://example.com/leaf.xml": leaf}
		for i := 0; i < maxSitemapDepth; i++ {
			next := fmt.Sprintf("https://example.com/index-%d.xml", i+1)
			if i == maxSitemapDepth-1 {
				next = "https://example.com/leaf.xml"
			}
			fixture[fmt.Sprintf("https://example.com/index-%d.xml", i)] = [2]string{"application/xml", indexOpen + `<sitemap><loc>` + next + `</loc></sitemap></sitemapindex>`}
		}
		var root strings.Builder
		root.WriteString(indexOpen)
		for _, ref := range refs {
			root.WriteString(`<sitemap><loc>` + ref + `</loc></sitemap>`)
		}
		root.WriteString(`</sitemapindex>`)
		fixture["https://example.com/sitemap.xml"] = [2]string{"application/xml", root.String()}
		return fixture
	}
	const (
		deepChain = "https://example.com/index-0.xml"
		direct    = "https://example.com/leaf.xml"
	)

	t.Run("only reachable beyond the depth limit", func(t *testing.T) {
		connector := newSitemapTestConnector(t, map[string]any{}, chain(deepChain))
		if _, err := connector.OpenPrune(t.Context(), PruneRequest{}); err == nil || !strings.Contains(err.Error(), "leaf.xml") {
			t.Fatalf("OpenPrune error = %v, want an incomplete listing error naming leaf.xml", err)
		}
	})
	for name, refs := range map[string][]string{
		"also referenced directly, deep chain first": {deepChain, direct},
		"also referenced directly, direct first":     {direct, deepChain},
	} {
		t.Run(name, func(t *testing.T) {
			connector := newSitemapTestConnector(t, map[string]any{}, chain(refs...))
			want := expectedSitemapSourceIDs("https://example.com/a")
			if got := sitemapPruneSourceIDs(t, connector); !slices.Equal(got, want) {
				t.Fatalf("prune snapshot = %v, want %v", got, want)
			}
		})
	}

	// A shared intermediate index first reached near the depth limit, and again
	// by a shorter path later, must be expanded by the shorter path whichever
	// reference comes first.
	t.Run("shared index reached by a shorter path later", func(t *testing.T) {
		const shared = "https://example.com/shared.xml"
		for name, refs := range map[string][]string{
			"deep chain first":   {deepChain, shared},
			"shared index first": {shared, deepChain},
		} {
			t.Run(name, func(t *testing.T) {
				fixture := chain(refs...)
				// index-(maxSitemapDepth-2) -> shared -> leaf puts leaf past the limit by that path.
				fixture[fmt.Sprintf("https://example.com/index-%d.xml", maxSitemapDepth-2)] = [2]string{"application/xml", indexOpen + `<sitemap><loc>` + shared + `</loc></sitemap></sitemapindex>`}
				fixture[shared] = [2]string{"application/xml", indexOpen + `<sitemap><loc>` + direct + `</loc></sitemap></sitemapindex>`}
				connector := newSitemapTestConnector(t, map[string]any{}, fixture)
				want := expectedSitemapSourceIDs("https://example.com/a")
				if got := sitemapPruneSourceIDs(t, connector); !slices.Equal(got, want) {
					t.Fatalf("prune snapshot = %v, want %v", got, want)
				}
			})
		}
	})

	t.Run("fetch limit leaves children unfetched", func(t *testing.T) {
		var children strings.Builder
		wide := sitemapFixture{}
		for i := 0; i < maxSitemapFetches+5; i++ {
			fmt.Fprintf(&children, "<sitemap><loc>https://example.com/child-%d.xml</loc></sitemap>", i)
			wide[fmt.Sprintf("https://example.com/child-%d.xml", i)] = [2]string{"application/xml", fmt.Sprintf(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc>https://example.com/page-%d</loc></url></urlset>`, i)}
		}
		wide["https://example.com/sitemap.xml"] = [2]string{"application/xml", indexOpen + children.String() + `</sitemapindex>`}
		connector := newSitemapTestConnector(t, map[string]any{}, wide)
		if _, err := connector.OpenPrune(t.Context(), PruneRequest{}); err == nil || !strings.Contains(err.Error(), "incomplete") {
			t.Fatalf("OpenPrune error = %v, want an incomplete listing error", err)
		}
	})
}

// TestSitemapConnectorOpenPruneRejectsMalformedXML verifies that a response
// the lenient parser would read as an empty sitemap is refused for prune, since
// an empty snapshot deletes every indexed document, while a valid empty
// sitemap is still accepted and a sync keeps reading the leniently parsed one.
func TestSitemapConnectorOpenPruneRejectsMalformedXML(t *testing.T) {
	const ns = ` xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"`
	cases := map[string]string{
		"mismatched end tag":           `<urlset` + ns + `></sitemapindex>`,
		"url inside a sitemapindex":    `<sitemapindex` + ns + `><url><loc>https://example.com/a</loc></url></sitemapindex>`,
		"sitemap inside a urlset":      `<urlset` + ns + `><sitemap><loc>https://example.com/child.xml</loc></sitemap></urlset>`,
		"mismatched child end tag":     `<urlset` + ns + `><url><loc>https://example.com/a</lastmod></url></urlset>`,
		"truncated document":           `<urlset` + ns + `><url><loc>https://example.com/a</loc></url>`,
		"unknown entity in a location": `<urlset` + ns + `><url><loc>https://example.com/a&nbsp;b</loc></url></urlset>`,
		// Decode stops after the first root element, so these were accepted as an
		// empty snapshot when only the root was checked.
		"second root after an empty urlset":   `<urlset` + ns + `/><urlset` + ns + `><url><loc>https://example.com/a</loc></url></urlset>`,
		"stray end tag after an empty urlset": `<urlset` + ns + `/></sitemapindex>`,
		"text after an empty urlset":          `<urlset` + ns + `/>garbage`,
		"unknown wrapper around urls":         `<urlset` + ns + `><group><url><loc>https://example.com/a</loc></url></group></urlset>`,
		"unknown wrapper in a sitemapindex":   `<sitemapindex` + ns + `><group><sitemap><loc>https://example.com/child.xml</loc></sitemap></group></sitemapindex>`,
		"url nested in a url":                 `<urlset` + ns + `><url><loc>https://example.com/a</loc><url><loc>https://example.com/b</loc></url></url></urlset>`,
		// Text and wrapped entries that encoding/xml discards without a trace.
		"text before an empty urlset":         `garbage<urlset` + ns + `/>`,
		"text inside an empty urlset":         `<urlset` + ns + `>garbage</urlset>`,
		"wrapped url nested in a url":         `<urlset` + ns + `><url><loc>https://example.com/a</loc><wrap><url><loc>https://example.com/b</loc></url></wrap></url></urlset>`,
		"wrapped sitemap nested in a sitemap": `<sitemapindex` + ns + `><sitemap><loc>https://example.com/a.xml</loc><wrap><sitemap><loc>https://example.com/b.xml</loc></sitemap></wrap></sitemap></sitemapindex>`,
		"url element that is not lower case":  `<urlset` + ns + `><URL><loc>https://example.com/a</loc></URL></urlset>`,
		"directive after the root":            `<urlset` + ns + `/><!DOCTYPE urlset>`,
		"no root element":                     `<!-- empty -->`,
		"byte order mark after whitespace":    " \xef\xbb\xbf<urlset" + ns + `/>`,
		"byte order mark inside the urlset":   `<urlset` + ns + `>` + "\xef\xbb\xbf" + `</urlset>`,
		"second byte order mark at the start": "\xef\xbb\xbf\xef\xbb\xbf<urlset" + ns + `/>`,
		"sitemap nested in a sitemap":         `<sitemapindex` + ns + `><sitemap><loc>https://example.com/a.xml</loc><sitemap><loc>https://example.com/b.xml</loc></sitemap></sitemap></sitemapindex>`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			fixture := sitemapFixture{"https://example.com/sitemap.xml": {"application/xml", body}}
			connector := newSitemapTestConnector(t, map[string]any{}, fixture)
			if _, err := connector.OpenPrune(t.Context(), PruneRequest{}); err == nil || !strings.Contains(err.Error(), "failed to parse sitemap XML") {
				t.Fatalf("OpenPrune error = %v, want a parse error", err)
			}
		})
	}

	t.Run("lenient sync still reads the same body", func(t *testing.T) {
		fixture := sitemapFixture{
			"https://example.com/sitemap.xml": {"application/xml", `<urlset` + ns + `><url><loc>https://example.com/a</loc></url><url><loc>https://example.com/b</lastmod></url></urlset>`},
		}
		connector := newSitemapTestConnector(t, map[string]any{}, fixture)
		entries, err := connector.listEntries(t.Context(), false)
		if err != nil || len(entries) == 0 {
			t.Fatalf("listEntries(complete=false) = %v, %v, want the entries it could read", entries, err)
		}
	})

	t.Run("well-formed documents with extension elements and trailing whitespace are accepted", func(t *testing.T) {
		body := "<?xml version=\"1.0\"?>\n<!-- generated -->\n<urlset" + ns + ` xmlns:image="http://www.google.com/schemas/sitemap-image/1.1">` +
			`<url><loc>https://example.com/a</loc><image:image><image:loc>https://example.com/a.png</image:loc></image:image></url></urlset>` +
			"\n<!-- end -->\n"
		fixture := sitemapFixture{"https://example.com/sitemap.xml": {"application/xml", body}}
		connector := newSitemapTestConnector(t, map[string]any{}, fixture)
		if got := sitemapPruneSourceIDs(t, connector); len(got) != 1 {
			t.Fatalf("prune snapshot = %v, want the one page", got)
		}
	})

	t.Run("a leading byte order mark is accepted", func(t *testing.T) {
		const bom = "\xef\xbb\xbf"
		for name, tc := range map[string]struct {
			body string
			want int
		}{
			"empty urlset":     {bom + `<urlset` + ns + `></urlset>`, 0},
			"urlset with page": {bom + `<?xml version="1.0"?><urlset` + ns + `><url><loc>https://example.com/a</loc></url></urlset>`, 1},
		} {
			fixture := sitemapFixture{"https://example.com/sitemap.xml": {"application/xml", tc.body}}
			connector := newSitemapTestConnector(t, map[string]any{}, fixture)
			if got := sitemapPruneSourceIDs(t, connector); len(got) != tc.want {
				t.Fatalf("%s: prune snapshot = %v, want %d pages", name, got, tc.want)
			}
			if err := connector.Validate(t.Context()); err != nil {
				t.Fatalf("%s: Validate = %v, want nil (a BOM is not an unreadable listing)", name, err)
			}
		}
		gz := sitemapFixture{"https://example.com/sitemap.xml.gz": {"application/gzip", string(gzipSitemapBytes(t, bom+`<urlset`+ns+`></urlset>`))}}
		connector := newSitemapTestConnector(t, map[string]any{"sitemap_url": "https://example.com/sitemap.xml.gz"}, gz)
		if got := sitemapPruneSourceIDs(t, connector); len(got) != 0 {
			t.Fatalf("gzipped sitemap with a BOM: prune snapshot = %v, want none", got)
		}
	})

	t.Run("valid empty urlset is an empty snapshot", func(t *testing.T) {
		fixture := sitemapFixture{"https://example.com/sitemap.xml": {"application/xml", `<urlset` + ns + `></urlset>`}}
		connector := newSitemapTestConnector(t, map[string]any{}, fixture)
		if got := sitemapPruneSourceIDs(t, connector); len(got) != 0 {
			t.Fatalf("prune snapshot of an empty urlset = %v, want none", got)
		}
	})

	t.Run("valid empty sitemapindex is an empty snapshot", func(t *testing.T) {
		fixture := sitemapFixture{"https://example.com/sitemap.xml": {"application/xml", `<sitemapindex` + ns + `></sitemapindex>`}}
		connector := newSitemapTestConnector(t, map[string]any{}, fixture)
		if got := sitemapPruneSourceIDs(t, connector); len(got) != 0 {
			t.Fatalf("prune snapshot of an empty sitemapindex = %v, want none", got)
		}
	})
}

// TestParseSitemapLastmod verifies the accepted W3C Datetime shapes.
func TestParseSitemapLastmod(t *testing.T) {
	cases := map[string]string{
		"2026-01-02":                      "2026-01-02T00:00:00Z",
		"2026-01-02T03:04:05Z":            "2026-01-02T03:04:05Z",
		"2026-01-02T03:04:05.789Z":        "2026-01-02T03:04:05.789Z",
		"2026-01-02T03:04:05+02:00":       "2026-01-02T01:04:05Z",
		"2026-01-02T03:04:05.123456+0200": "",
		"2026-01-02T03:04":                "2026-01-02T03:04:00Z",
		"yesterday":                       "",
	}
	for input, want := range cases {
		got, dateOnly := parseSitemapLastmod(input)
		if dateOnly != (input == "2026-01-02") {
			t.Fatalf("parseSitemapLastmod(%q) date only = %v", input, dateOnly)
		}
		if want == "" {
			if !got.IsZero() {
				t.Fatalf("parseSitemapLastmod(%q) = %v, want zero", input, got)
			}
			continue
		}
		if got.IsZero() || got.Format("2006-01-02T15:04:05.999Z07:00") != want {
			t.Fatalf("parseSitemapLastmod(%q) = %v, want %s", input, got, want)
		}
	}
}

// TestSitemapSemanticIdentifier verifies query and fragment are preserved.
func TestSitemapSemanticIdentifier(t *testing.T) {
	cases := map[string]string{
		"https://example.com/":               "example.com",
		"https://example.com/a/b/":           "example.com/a/b",
		"https://example.com/a?page=2#top":   "example.com/a?page=2#top",
		"https://example.com/a?page=2":       "example.com/a?page=2",
		"https://example.com/docs/guide.pdf": "example.com/docs/guide.pdf",
	}
	for input, want := range cases {
		if got := sitemapSemanticIdentifier(input); got != want {
			t.Fatalf("sitemapSemanticIdentifier(%q) = %q, want %q", input, got, want)
		}
	}
}

// TestSitemapConnectorListEntriesBoundsFetches verifies that nested sitemap
// indexes referencing themselves or an ancestor are fetched once, and that the
// walk stops at maxSitemapFetches.
func TestSitemapConnectorListEntriesBoundsFetches(t *testing.T) {
	fetches := map[string]int{}
	fixture := defaultSitemapFixture()
	connector := newSitemapTestConnector(t, map[string]any{}, fixture)
	connector.fetch = func(ctx context.Context, rawURL string) ([]byte, string, error) {
		fetches[rawURL]++
		return fixture.fetch(ctx, rawURL)
	}

	entries, err := connector.listEntries(t.Context(), false)
	if err != nil {
		t.Fatalf("listEntries failed: %v", err)
	}
	if len(entries) != 5 {
		t.Fatalf("entries = %d, want 5", len(entries))
	}
	for rawURL, count := range fetches {
		if count != 1 {
			t.Fatalf("%s fetched %d times, want once", rawURL, count)
		}
	}

	// A wide index tree stops at the fetch cap instead of exploding.
	var children strings.Builder
	for i := 0; i < maxSitemapFetches+50; i++ {
		fmt.Fprintf(&children, "<sitemap><loc>https://example.com/child-%d.xml</loc></sitemap>", i)
	}
	wide := sitemapFixture{"https://example.com/sitemap.xml": {"application/xml", `<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` + children.String() + `</sitemapindex>`}}
	for i := 0; i < maxSitemapFetches+50; i++ {
		wide[fmt.Sprintf("https://example.com/child-%d.xml", i)] = [2]string{"application/xml", fmt.Sprintf(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc>https://example.com/page-%d</loc></url></urlset>`, i)}
	}
	total := 0
	capped := newSitemapTestConnector(t, map[string]any{}, wide)
	capped.fetch = func(ctx context.Context, rawURL string) ([]byte, string, error) {
		total++
		return wide.fetch(ctx, rawURL)
	}
	entries, err = capped.listEntries(t.Context(), false)
	if err != nil {
		t.Fatalf("listEntries (wide) failed: %v", err)
	}
	if total != maxSitemapFetches {
		t.Fatalf("fetches = %d, want %d", total, maxSitemapFetches)
	}
	if len(entries) != maxSitemapFetches-1 {
		t.Fatalf("entries = %d, want %d", len(entries), maxSitemapFetches-1)
	}
}

func gzipSitemapBytes(t *testing.T, payload string) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := gzip.NewWriter(&buf)
	if _, err := writer.Write([]byte(payload)); err != nil {
		t.Fatalf("gzip write failed: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("gzip close failed: %v", err)
	}
	return buf.Bytes()
}

// sitemapSyncURLs runs a full OpenSync and returns the sorted synced page URLs.
func sitemapSyncURLs(t *testing.T, connector *SitemapConnector) []string {
	t.Helper()
	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, WindowEnd: mustTime(t, "2026-01-05T00:00:00Z")})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	_, documents := drainSitemapSession(t, session)
	ids := sitemapDocIDs(documents)
	slices.Sort(ids)
	return ids
}

// sitemapPruneSourceIDs runs OpenPrune and returns the sorted retained source IDs.
func sitemapPruneSourceIDs(t *testing.T, connector *SitemapConnector) []string {
	t.Helper()
	session, err := connector.OpenPrune(t.Context(), PruneRequest{})
	if err != nil {
		t.Fatalf("OpenPrune failed: %v", err)
	}
	var ids []string
	for {
		batch, err := session.NextBatch(context.Background())
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("prune NextBatch failed: %v", err)
		}
		for _, doc := range batch.Documents {
			ids = append(ids, doc.SourceID)
		}
	}
	slices.Sort(ids)
	return ids
}

func expectedSitemapSourceIDs(urls ...string) []string {
	ids := make([]string, 0, len(urls))
	for _, rawURL := range urls {
		ids = append(ids, expectedSitemapSourceID(rawURL))
	}
	slices.Sort(ids)
	return ids
}

func TestSitemapConnectorGzippedSitemap(t *testing.T) {
	index := `<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><sitemap><loc>https://example.com/pages.xml.gz</loc></sitemap></sitemapindex>`
	pages := `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc>https://example.com/a</loc></url><url><loc>https://example.com/b</loc></url></urlset>`
	html := `<html><body><main><p>body</p></main></body></html>`
	fixture := sitemapFixture{
		"https://example.com/sitemap.xml.gz": {"application/gzip", string(gzipSitemapBytes(t, index))},
		"https://example.com/pages.xml.gz":   {"application/octet-stream", string(gzipSitemapBytes(t, pages))},
		"https://example.com/a":              {"text/html", html},
		"https://example.com/b":              {"text/html", html},
	}
	connector := newSitemapTestConnector(t, map[string]any{"sitemap_url": "https://example.com/sitemap.xml.gz"}, fixture)

	if err := connector.Validate(t.Context()); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	want := []string{"https://example.com/a", "https://example.com/b"}
	if got := sitemapSyncURLs(t, connector); !slices.Equal(got, want) {
		t.Fatalf("synced URLs = %v, want %v", got, want)
	}
	if got := sitemapPruneSourceIDs(t, connector); !slices.Equal(got, expectedSitemapSourceIDs(want...)) {
		t.Fatalf("prune IDs = %v", got)
	}
}

// TestSitemapConnectorGzippedSitemapOverHTTP drives fetchRemote against a real
// HTTP server for both raw .xml.gz bytes and HTTP transport compression.
func TestSitemapConnectorGzippedSitemapOverHTTP(t *testing.T) {
	var serverURL string
	mux := http.NewServeMux()
	urlset := func() string {
		return `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc>` + serverURL + `/a</loc></url></urlset>`
	}
	mux.HandleFunc("/sitemap.xml.gz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(gzipSitemapBytes(t, urlset()))
	})
	mux.HandleFunc("/transport.xml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(gzipSitemapBytes(t, urlset()))
	})
	mux.HandleFunc("/a", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body><main><p>page a</p></main></body></html>`))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	serverURL = server.URL

	restore := sitemapAssertURLSafe
	sitemapAssertURLSafe = func(rawURL string) (string, string, error) { return "127.0.0.1", "127.0.0.1", nil }
	t.Cleanup(func() { sitemapAssertURLSafe = restore })

	for _, path := range []string{"/sitemap.xml.gz", "/transport.xml"} {
		t.Run(path, func(t *testing.T) {
			connector, err := NewSitemapConnector(map[string]any{"sitemap_url": serverURL + path})
			if err != nil {
				t.Fatalf("NewSitemapConnector failed: %v", err)
			}
			if err := connector.Validate(t.Context()); err != nil {
				t.Fatalf("Validate failed: %v", err)
			}
			want := []string{serverURL + "/a"}
			if got := sitemapSyncURLs(t, connector); !slices.Equal(got, want) {
				t.Fatalf("synced URLs = %v, want %v", got, want)
			}
			if got := sitemapPruneSourceIDs(t, connector); !slices.Equal(got, expectedSitemapSourceIDs(want...)) {
				t.Fatalf("prune IDs = %v", got)
			}
		})
	}
}

func TestSitemapConnectorGzippedSitemapErrors(t *testing.T) {
	if _, err := parseSitemapXML([]byte{0x1f, 0x8b, 0x00, 0x01, 0x02}, false); err == nil {
		t.Fatal("expected error for corrupt gzip header")
	}

	valid := gzipSitemapBytes(t, `<urlset><url><loc>https://example.com/a</loc></url></urlset>`+strings.Repeat(" ", 4096))
	truncated := valid[:len(valid)-12]
	if _, err := parseSitemapXML(truncated, false); err == nil || !strings.Contains(err.Error(), "failed to decompress") {
		t.Fatalf("expected decompress error for truncated stream, got %v", err)
	}
	badCRC := slices.Clone(valid)
	badCRC[len(badCRC)-8] ^= 0xff
	if _, err := parseSitemapXML(badCRC, false); err == nil || !strings.Contains(err.Error(), "failed to decompress") {
		t.Fatalf("expected decompress error for bad CRC, got %v", err)
	}

	restore := sitemapMaxDecompressedSize
	sitemapMaxDecompressedSize = 1024
	t.Cleanup(func() { sitemapMaxDecompressedSize = restore })
	bomb := gzipSitemapBytes(t, `<urlset>`+strings.Repeat(" ", 4096)+`</urlset>`)
	if _, err := parseSitemapXML(bomb, false); err == nil || !strings.Contains(err.Error(), "exceeds the maximum") {
		t.Fatalf("expected decompressed size error, got %v", err)
	}
}

func TestSitemapConnectorURLExcludeFilter(t *testing.T) {
	if _, err := NewSitemapConnector(map[string]any{"url_exclude_filter": "("}); err == nil || !strings.Contains(err.Error(), "url_exclude_filter") {
		t.Fatalf("expected url_exclude_filter regex error, got %v", err)
	}

	excludeOnly := newSitemapTestConnector(t, map[string]any{"url_exclude_filter": "/(old|new|brochure\\.pdf)$"}, completeSitemapFixture())
	wantExcludeOnly := []string{"https://example.com/future", "https://example.com/undated"}
	if got := sitemapSyncURLs(t, excludeOnly); !slices.Equal(got, wantExcludeOnly) {
		t.Fatalf("exclude-only synced URLs = %v, want %v", got, wantExcludeOnly)
	}
	if got := sitemapPruneSourceIDs(t, excludeOnly); !slices.Equal(got, expectedSitemapSourceIDs(wantExcludeOnly...)) {
		t.Fatalf("exclude-only prune IDs = %v", got)
	}

	both := newSitemapTestConnector(t, map[string]any{
		"url_filter":         "/(old|new)$",
		"url_exclude_filter": "/old$",
	}, completeSitemapFixture())
	if !both.urlMatches("https://example.com/new") || both.urlMatches("https://example.com/old") || both.urlMatches("https://example.com/undated") {
		t.Fatal("include and exclude filters must intersect")
	}
	wantBoth := []string{"https://example.com/new"}
	if got := sitemapSyncURLs(t, both); !slices.Equal(got, wantBoth) {
		t.Fatalf("intersection synced URLs = %v, want %v", got, wantBoth)
	}
	if got := sitemapPruneSourceIDs(t, both); !slices.Equal(got, expectedSitemapSourceIDs(wantBoth...)) {
		t.Fatalf("intersection prune IDs = %v", got)
	}

	none := newSitemapTestConnector(t, map[string]any{"url_exclude_filter": "example\\.com"}, completeSitemapFixture())
	if err := none.ValidateConnectorSetting(t.Context(), nil); err == nil {
		t.Fatal("expected ValidateConnectorSetting to fail when every URL is excluded")
	}
}

func TestSitemapConnectorURLExcludeFilterPDFLinks(t *testing.T) {
	const (
		guide  = "https://example.com/docs/guide.pdf"
		manual = "https://example.com/docs/manual.pdf?download=1#page=2"
		ext    = "https://cdn.other.org/ext.pdf"
	)
	pages := []string{"https://example.com/brochure.pdf", "https://example.com/future", "https://example.com/new", "https://example.com/old", "https://example.com/undated"}
	tests := []struct {
		name   string
		config map[string]any
		pdfs   []string
	}{
		{"same domain, exclude guide", map[string]any{"url_exclude_filter": `/docs/guide\.pdf`}, []string{manual}},
		{"any domain, no exclude", map[string]any{"restrict_pdf_to_domain": false}, []string{guide, manual, ext}},
		{"any domain, exclude external", map[string]any{"restrict_pdf_to_domain": false, "url_exclude_filter": `cdn\.other\.org`}, []string{guide, manual}},
		{"any domain, exclude guide", map[string]any{"restrict_pdf_to_domain": false, "url_exclude_filter": `/docs/guide\.pdf`}, []string{manual, ext}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			config := map[string]any{"follow_pdf_links": true}
			for key, value := range tc.config {
				config[key] = value
			}
			connector := newSitemapTestConnector(t, config, completeSitemapFixture())
			want := slices.Concat(pages, tc.pdfs)
			slices.Sort(want)
			if got := sitemapSyncURLs(t, connector); !slices.Equal(got, want) {
				t.Fatalf("synced URLs = %v, want %v", got, want)
			}
			if got := sitemapPruneSourceIDs(t, connector); !slices.Equal(got, expectedSitemapSourceIDs(want...)) {
				t.Fatalf("prune IDs = %v, want IDs of %v", got, want)
			}
		})
	}
}

// TestSitemapConnectorValidateRejectsUnreadableEmptyListing verifies that
// Validate accepts a sitemap that really lists no pages (so prune can clear the
// source) but not one that only looks empty because part of it could not be
// read. Sync completes an empty listing and advances its window, so pages that
// did not change while a child sitemap was down would never be indexed after it
// recovers.
func TestSitemapConnectorValidateRejectsUnreadableEmptyListing(t *testing.T) {
	const ns = ` xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"`
	const readable = `<urlset` + ns + `><url><loc>https://example.com/a</loc></url></urlset>`
	cases := []struct {
		name    string
		fixture sitemapFixture
		wantErr bool
	}{
		{
			name:    "valid empty urlset",
			fixture: sitemapFixture{"https://example.com/sitemap.xml": {"application/xml", `<urlset` + ns + `></urlset>`}},
		},
		{
			name:    "valid empty sitemapindex",
			fixture: sitemapFixture{"https://example.com/sitemap.xml": {"application/xml", `<sitemapindex` + ns + `></sitemapindex>`}},
		},
		{
			name: "index whose only child fails to fetch",
			fixture: sitemapFixture{"https://example.com/sitemap.xml": {"application/xml",
				`<sitemapindex` + ns + `><sitemap><loc>https://example.com/down.xml</loc></sitemap></sitemapindex>`}},
			wantErr: true,
		},
		{
			name: "index whose only child has an invalid URL",
			fixture: sitemapFixture{"https://example.com/sitemap.xml": {"application/xml",
				`<sitemapindex` + ns + `><sitemap><loc>ftp://example.com/child.xml</loc></sitemap></sitemapindex>`}},
			wantErr: true,
		},
		{
			name: "index whose only entry has no location",
			fixture: sitemapFixture{"https://example.com/sitemap.xml": {"application/xml",
				`<sitemapindex` + ns + `><sitemap><loc> </loc></sitemap></sitemapindex>`}},
			wantErr: true,
		},
		{
			name:    "malformed body that the lenient parser reads as empty",
			fixture: sitemapFixture{"https://example.com/sitemap.xml": {"application/xml", `<urlset` + ns + `></sitemapindex>`}},
			wantErr: true,
		},
		{
			name: "one child fails but another lists pages",
			fixture: sitemapFixture{
				"https://example.com/sitemap.xml": {"application/xml",
					`<sitemapindex` + ns + `><sitemap><loc>https://example.com/down.xml</loc></sitemap><sitemap><loc>https://example.com/ok.xml</loc></sitemap></sitemapindex>`},
				"https://example.com/ok.xml": {"application/xml", readable},
			},
		},
		{
			name:    "text before an empty urlset",
			fixture: sitemapFixture{"https://example.com/sitemap.xml": {"application/xml", `garbage<urlset` + ns + `/>`}},
			wantErr: true,
		},
		{
			name:    "chain of empty indexes whose last sitemap is past the depth limit",
			fixture: emptyIndexChain(ns, maxSitemapDepth+1, ""),
			wantErr: true,
		},
		{
			name:    "chain of empty indexes that cycles back to the root past the depth limit",
			fixture: emptyIndexChain(ns, maxSitemapDepth+1, "https://example.com/sitemap.xml"),
		},
		{
			name:    "malformed body that still lists pages",
			fixture: sitemapFixture{"https://example.com/sitemap.xml": {"application/xml", `<urlset` + ns + `><url><loc>https://example.com/a</loc></url></sitemapindex>`}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			connector := newSitemapTestConnector(t, map[string]any{}, tc.fixture)
			err := connector.Validate(t.Context())
			if tc.wantErr && (err == nil || !strings.Contains(err.Error(), "could not be read")) {
				t.Fatalf("Validate error = %v, want the unreadable-listing error", err)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("Validate = %v, want nil", err)
			}
		})
	}
}

// emptyIndexChain builds sitemap.xml -> i1 -> ... -> i<length-1>, every one an
// empty-of-pages sitemapindex. The last one references tail, a leaf urlset
// with no pages when tail is empty, or tail itself (a cycle) otherwise.
func emptyIndexChain(ns string, length int, tail string) sitemapFixture {
	fixture := sitemapFixture{}
	name := func(i int) string {
		if i == 0 {
			return "https://example.com/sitemap.xml"
		}
		return fmt.Sprintf("https://example.com/i%d.xml", i)
	}
	for i := 0; i < length; i++ {
		next := name(i + 1)
		if i == length-1 && tail != "" {
			next = tail
		}
		fixture[name(i)] = [2]string{"application/xml", `<sitemapindex` + ns + `><sitemap><loc>` + next + `</loc></sitemap></sitemapindex>`}
	}
	if tail == "" {
		fixture[name(length)] = [2]string{"application/xml", `<urlset` + ns + `></urlset>`}
	}
	return fixture
}

// TestSitemapConnectorValidateDegradationFollowsUnresolvedLimits verifies that
// hitting the depth limit only degrades the listing when the sitemap it stopped
// at was never reached another way.
func TestSitemapConnectorValidateDegradationFollowsUnresolvedLimits(t *testing.T) {
	const ns = ` xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"`
	// root -> c1 -> ... -> c<depth> -> leaf, with leaf also referenced by the
	// root directly, so the deep reference stops at the limit but the shallow
	// one reads the (empty) leaf.
	fixture := emptyIndexChain(ns, maxSitemapDepth+1, "")
	leaf := fmt.Sprintf("https://example.com/i%d.xml", maxSitemapDepth+1)
	fixture["https://example.com/sitemap.xml"] = [2]string{"application/xml",
		`<sitemapindex` + ns + `><sitemap><loc>https://example.com/i1.xml</loc></sitemap><sitemap><loc>` + leaf + `</loc></sitemap></sitemapindex>`}
	connector := newSitemapTestConnector(t, map[string]any{}, fixture)
	if err := connector.Validate(t.Context()); err != nil {
		t.Fatalf("Validate rejected an empty listing whose limit was resolved by a shorter path: %v", err)
	}
	if got := sitemapPruneSourceIDs(t, connector); len(got) != 0 {
		t.Fatalf("prune snapshot = %v, want none", got)
	}
}

// TestSitemapConnectorValidateRejectsSitemapWithoutMatchingURLs verifies that
// task validation, which runs before prune, still refuses a sitemap that lists
// pages when none passes the filter, so a mistyped filter cannot make prune
// delete every indexed document, while a sitemap that lists nothing passes.
func TestSitemapConnectorValidateRejectsSitemapWithoutMatchingURLs(t *testing.T) {
	const ns = ` xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"`
	pages := sitemapFixture{"https://example.com/sitemap.xml": {"application/xml",
		`<urlset` + ns + `><url><loc>https://example.com/blog/a</loc></url></urlset>`}}
	empty := sitemapFixture{"https://example.com/sitemap.xml": {"application/xml", `<urlset` + ns + `></urlset>`}}
	for name, tc := range map[string]struct {
		fixture sitemapFixture
		config  map[string]any
		wantErr bool
	}{
		"pages, none match the filter":      {pages, map[string]any{"url_filter": "/docs/"}, true},
		"pages, all excluded":               {pages, map[string]any{"url_exclude_filter": "/blog/"}, true},
		"pages, some match":                 {pages, map[string]any{"url_filter": "/blog/"}, false},
		"pages, no filter":                  {pages, map[string]any{}, false},
		"no pages with a filter configured": {empty, map[string]any{"url_filter": "/docs/"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			connector := newSitemapTestConnector(t, tc.config, tc.fixture)
			err := connector.Validate(t.Context())
			if tc.wantErr && (err == nil || !strings.Contains(err.Error(), "no URLs matching the filter")) {
				t.Fatalf("Validate error = %v, want the no-matching-URL error", err)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("Validate = %v, want nil", err)
			}
		})
	}
}

// TaskCoordinator runs Validate and then OpenPrune, and each lists the sitemap
// on its own. When the second listing differs from the first (or the filter was
// edited in between), a sitemap that lists pages but none the filter accepts
// must be refused by OpenPrune itself: an empty snapshot deletes every indexed
// document. A sitemap that lists no page at all is still a valid snapshot.
func TestSitemapConnectorOpenPruneRejectsSitemapWithoutMatchingURLs(t *testing.T) {
	const ns = ` xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"`
	pages := sitemapFixture{"https://example.com/sitemap.xml": {"application/xml",
		`<urlset` + ns + `><url><loc>https://example.com/blog/a</loc></url></urlset>`}}
	empty := sitemapFixture{"https://example.com/sitemap.xml": {"application/xml", `<urlset` + ns + `></urlset>`}}
	for name, tc := range map[string]struct {
		fixture  sitemapFixture
		config   map[string]any
		wantErr  bool
		wantDocs int
	}{
		"pages, none match the filter": {pages, map[string]any{"url_filter": "/docs/"}, true, 0},
		"pages, all excluded":          {pages, map[string]any{"url_exclude_filter": "/blog/"}, true, 0},
		"pages, some match":            {pages, map[string]any{"url_filter": "/blog/"}, false, 1},
		"pages, no filter":             {pages, map[string]any{}, false, 1},
		"no pages with a filter":       {empty, map[string]any{"url_filter": "/docs/"}, false, 0},
	} {
		t.Run(name, func(t *testing.T) {
			connector := newSitemapTestConnector(t, tc.config, tc.fixture)
			session, err := connector.OpenPrune(t.Context(), PruneRequest{})
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "no URLs matching the filter") {
					t.Fatalf("OpenPrune error = %v, want the no-matching-URL error", err)
				}
				if session != nil {
					t.Fatalf("OpenPrune returned a snapshot together with an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("OpenPrune failed: %v", err)
			}
			batch, err := session.NextBatch(t.Context())
			if err != nil && !errors.Is(err, io.EOF) {
				t.Fatalf("NextBatch failed: %v", err)
			}
			if len(batch.Documents) != tc.wantDocs {
				t.Fatalf("snapshot documents = %d, want %d", len(batch.Documents), tc.wantDocs)
			}
		})
	}
}

// A nested sitemap that fails to fetch still costs a request, so an index of
// many broken children must stop at maxSitemapFetches like one of working ones,
// and the unattempted rest must make the empty listing count as unreadable.
func TestSitemapConnectorListEntriesCountsFailedFetchesTowardLimit(t *testing.T) {
	var children strings.Builder
	for i := 0; i < maxSitemapFetches+50; i++ {
		fmt.Fprintf(&children, "<sitemap><loc>https://example.com/down-%d.xml</loc></sitemap>", i)
	}
	fixture := sitemapFixture{"https://example.com/sitemap.xml": {"application/xml",
		`<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` + children.String() + `</sitemapindex>`}}
	attempts := 0
	connector := newSitemapTestConnector(t, map[string]any{}, fixture)
	connector.fetch = func(ctx context.Context, rawURL string) ([]byte, string, error) {
		attempts++
		return fixture.fetch(ctx, rawURL)
	}

	entries, degraded, err := connector.listEntriesDetailed(t.Context(), false)
	if err != nil {
		t.Fatalf("listEntriesDetailed failed: %v", err)
	}
	if attempts != maxSitemapFetches {
		t.Fatalf("fetch attempts = %d, want %d", attempts, maxSitemapFetches)
	}
	if len(entries) != 0 || !degraded {
		t.Fatalf("entries = %d, degraded = %v, want an empty degraded listing", len(entries), degraded)
	}
}

// OpenSync lists the sitemap on its own after Validate, so a child that fails
// only for that second listing must not complete the sync with nothing: the
// runner would advance the window and unchanged pages would never be indexed
// once the child recovers.
func TestSitemapConnectorOpenSyncRejectsUnreadableEmptyListing(t *testing.T) {
	const ns = ` xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"`
	root := "https://example.com/sitemap.xml"
	cases := []struct {
		name    string
		fixture sitemapFixture
		wantErr bool
	}{
		{
			name: "index whose only child fails to fetch",
			fixture: sitemapFixture{root: {"application/xml",
				`<sitemapindex` + ns + `><sitemap><loc>https://example.com/down.xml</loc></sitemap></sitemapindex>`}},
			wantErr: true,
		},
		{
			name:    "malformed body that the lenient parser reads as empty",
			fixture: sitemapFixture{root: {"application/xml", `<urlset` + ns + `></sitemapindex>`}},
			wantErr: true,
		},
		{
			name:    "valid empty urlset completes with nothing to index",
			fixture: sitemapFixture{root: {"application/xml", `<urlset` + ns + `></urlset>`}},
		},
		{
			name: "one child fails but another lists pages",
			fixture: sitemapFixture{
				root: {"application/xml",
					`<sitemapindex` + ns + `><sitemap><loc>https://example.com/down.xml</loc></sitemap><sitemap><loc>https://example.com/ok.xml</loc></sitemap></sitemapindex>`},
				"https://example.com/ok.xml": {"application/xml", `<urlset` + ns + `><url><loc>https://example.com/a</loc></url></urlset>`},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			connector := newSitemapTestConnector(t, map[string]any{}, tc.fixture)
			if tc.wantErr {
				_, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
				if !errors.Is(err, errUnreadableEmptyListing) {
					t.Fatalf("OpenSync error = %v, want errUnreadableEmptyListing", err)
				}
				return
			}
			if _, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true}); err != nil {
				t.Fatalf("OpenSync = %v, want nil", err)
			}
		})
	}
}
