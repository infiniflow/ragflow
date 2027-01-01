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
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestConfluenceConnectorSyncPagesCommentsAndAttachments(t *testing.T) {
	server := newConfluenceFixtureServer(t, http.StatusOK)
	defer server.Close()

	connector := newTestConfluenceConnector(t, server.URL, map[string]any{
		"index_mode":        "page",
		"page_id":           "123",
		"index_recursively": true,
		"batch_size":        10,
	})
	session := openConfluenceTestSync(t, connector, SyncRequest{
		FromBeginning: true,
		WindowEnd:     confluenceTestTime(t, "2026-01-03T00:00:00Z"),
	})

	batch := nextConfluenceTestBatch(t, session)
	if len(batch.Documents) != 2 {
		t.Fatalf("len(documents) = %d, want 2", len(batch.Documents))
	}

	page := batch.Documents[0]
	if page.SourceID != server.URL+"/wiki/display/SPACE/Page" {
		t.Fatalf("page SourceID = %q", page.SourceID)
	}
	if page.SemanticIdentifier != "Engineering / Root / Page" {
		t.Fatalf("page SemanticIdentifier = %q", page.SemanticIdentifier)
	}
	if !strings.Contains(string(page.Blob), "Hello Confluence") || !strings.Contains(string(page.Blob), "Comment text") {
		t.Fatalf("page blob did not include page and comment text: %q", string(page.Blob))
	}
	if !strings.Contains(string(page.Blob), "Use &lt; for < and &amp; for &") ||
		!strings.Contains(string(page.Blob), "/export?id=1&copy=2") {
		t.Fatalf("page or comment entities decoded incorrectly: %q", page.Blob)
	}
	if page.Extension != ".txt" {
		t.Fatalf("page Extension = %q", page.Extension)
	}
	if page.Metadata["space"] != "Engineering" {
		t.Fatalf("page metadata = %#v", page.Metadata)
	}
	if page.Fingerprint != contentFingerprint(page.Blob) {
		t.Fatalf("page fingerprint mismatch")
	}

	attachment := batch.Documents[1]
	if attachment.SourceID != server.URL+"/wiki/download/attachments/file.txt?version=1" {
		t.Fatalf("attachment SourceID = %q", attachment.SourceID)
	}
	if attachment.Extension != ".txt" {
		t.Fatalf("attachment Extension = %q", attachment.Extension)
	}
	if attachment.SemanticIdentifier != "Engineering / Root / Page / file.txt" {
		t.Fatalf("attachment SemanticIdentifier = %q", attachment.SemanticIdentifier)
	}
	if string(attachment.Blob) != "attachment bytes" {
		t.Fatalf("attachment Blob = %q", string(attachment.Blob))
	}
	if attachment.Metadata["parent_page_id"] != page.SourceID {
		t.Fatalf("attachment metadata = %#v", attachment.Metadata)
	}
	if batch.Checkpoint == nil || batch.Checkpoint.SourceID != attachment.SourceID {
		t.Fatalf("checkpoint = %#v", batch.Checkpoint)
	}

	if _, err := session.NextBatch(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("second NextBatch() error = %v, want EOF", err)
	}
}

func TestConfluenceConnectorResume(t *testing.T) {
	server := newConfluenceFixtureServer(t, http.StatusOK)
	defer server.Close()

	connector := newTestConfluenceConnector(t, server.URL, map[string]any{"batch_size": 1})
	session := openConfluenceTestSync(t, connector, SyncRequest{
		FromBeginning: true,
		WindowEnd:     confluenceTestTime(t, "2026-01-03T00:00:00Z"),
	})
	first := nextConfluenceTestBatch(t, session)

	resumed := openConfluenceTestSync(t, connector, SyncRequest{
		FromBeginning: true,
		WindowEnd:     confluenceTestTime(t, "2026-01-03T00:00:00Z"),
		Resume:        first.Checkpoint,
	})
	batch := nextConfluenceTestBatch(t, resumed)
	if len(batch.Documents) != 1 || batch.Documents[0].Extension != ".txt" || batch.Documents[0].SourceID == first.Documents[0].SourceID {
		t.Fatalf("resumed batch = %#v first = %#v", batch.Documents, first.Documents)
	}
}

func TestConfluenceConnectorOpenSyncResumeRejectsMissingCheckpoint(t *testing.T) {
	server := newConfluenceFixtureServer(t, http.StatusOK)
	defer server.Close()

	connector := newTestConfluenceConnector(t, server.URL, map[string]any{"batch_size": 1})
	session, err := connector.OpenSync(context.Background(), SyncRequest{
		FromBeginning: true,
		WindowEnd:     confluenceTestTime(t, "2026-01-03T00:00:00Z"),
		Resume:        &SyncCheckpoint{},
	})
	if session != nil || err == nil || !errors.Is(err, ErrSyncResumeInvalid) {
		t.Fatalf("resume OpenSync = session %v, err %v, want ErrSyncResumeInvalid", session, err)
	}
}

func TestConfluenceConnectorPrune(t *testing.T) {
	server := newConfluenceFixtureServer(t, http.StatusOK)
	defer server.Close()

	connector := newTestConfluenceConnector(t, server.URL, nil)
	session, err := connector.OpenPrune(context.Background(), PruneRequest{})
	if err != nil {
		t.Fatalf("OpenPrune() error = %v", err)
	}
	defer func() { _ = session.Close() }()

	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch() error = %v", err)
	}
	got := map[string]bool{}
	for _, doc := range batch.Documents {
		got[doc.SourceID] = true
	}
	for _, want := range []string{
		server.URL + "/wiki/display/SPACE/Page",
		server.URL + "/wiki/download/attachments/file.txt?version=1",
	} {
		if !got[want] {
			t.Fatalf("missing prune source id %q in %#v", want, batch.Documents)
		}
	}
}

func TestConfluenceConnectorValidateSpace(t *testing.T) {
	server := newConfluenceFixtureServer(t, http.StatusOK)
	defer server.Close()

	for _, tc := range []struct {
		name    string
		cloud   bool
		key     string
		wantErr bool
	}{
		{"cloud", true, "SPACE", false},
		{"unknown cloud space", true, "MISSING", true},
		{"data center", false, "SPACE", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestConfluenceConnector(t, server.URL, map[string]any{
				"is_cloud": tc.cloud, "index_mode": "space", "space": tc.key,
			})
			err := c.Validate(context.Background())
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "invalid Confluence space key") {
					t.Fatalf("expected invalid space key, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestConfluenceConnectorValidateMapsUnauthorized(t *testing.T) {
	server := newConfluenceFixtureServer(t, http.StatusUnauthorized)
	defer server.Close()

	connector := newTestConfluenceConnector(t, server.URL, nil)
	err := connector.ValidateConnectorSetting(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "invalid or expired") {
		t.Fatalf("ValidateConnectorSetting() error = %v", err)
	}
}

func newTestConfluenceConnector(t *testing.T, wikiBase string, overrides map[string]any) *ConfluenceConnector {
	t.Helper()
	config := map[string]any{
		"wiki_base":  wikiBase,
		"is_cloud":   true,
		"batch_size": 10,
		"credentials": map[string]any{
			"confluence_username":     "user@example.com",
			"confluence_access_token": "token",
		},
	}
	for key, value := range overrides {
		config[key] = value
	}
	connector, err := NewConfluenceConnector(config)
	if err != nil {
		t.Fatalf("NewConfluenceConnector() error = %v", err)
	}
	return connector
}

func newConfluenceFixtureServer(t *testing.T, validateStatus int) *httptest.Server {
	t.Helper()
	withConnectorLoopbackTestHook(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if validateStatus != http.StatusOK && r.URL.Path == "/wiki/api/v2/spaces" {
			http.Error(w, "unauthorized", validateStatus)
			return
		}
		if !confluenceHasBasicAuth(r, "user@example.com", "token") {
			http.Error(w, "bad auth", http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == "/wiki/api/v2/spaces" && r.URL.Query().Get("keys") == "MISSING":
			writeConfluenceJSON(t, w, map[string]any{"results": []any{}})
		case r.URL.Path == "/wiki/api/v2/spaces", r.URL.Path == "/rest/api/space":
			writeConfluenceJSON(t, w, map[string]any{"results": []map[string]any{{"key": "SPACE", "name": "Engineering"}}})
		case r.URL.Path == "/rest/api/space/SPACE":
			writeConfluenceJSON(t, w, map[string]any{"key": "SPACE", "name": "Engineering"})
		case r.URL.Path == "/wiki/rest/api/user/current":
			writeConfluenceJSON(t, w, map[string]any{"timeZone": "UTC"})
		case r.URL.Path == "/wiki/rest/api/settings/systemInfo":
			writeConfluenceJSON(t, w, map[string]any{"defaultTimeZone": "UTC"})
		case r.URL.Path == "/wiki/rest/api/content/search":
			cql := r.URL.Query().Get("cql")
			switch {
			case strings.Contains(cql, "type=page"):
				writeConfluenceJSON(t, w, map[string]any{"results": []map[string]any{confluenceFixturePage()}})
			case strings.Contains(cql, "type=comment"):
				writeConfluenceJSON(t, w, map[string]any{"results": []map[string]any{confluenceFixtureComment()}})
			case strings.Contains(cql, "type=attachment"):
				writeConfluenceJSON(t, w, map[string]any{"results": []map[string]any{confluenceFixtureAttachment()}})
			default:
				t.Errorf("Unexpected CQL: %q", cql)
				http.Error(w, "unexpected cql", http.StatusInternalServerError)
			}
		case r.URL.Path == "/wiki/download/attachments/file.txt":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("attachment bytes"))
		default:
			t.Errorf("unexpected request %s", r.URL.String())
			http.Error(w, "unexpected request", http.StatusInternalServerError)
		}
	}))
	return server
}

func confluenceHasBasicAuth(r *http.Request, username, password string) bool {
	const prefix = "Basic "
	raw := r.Header.Get("Authorization")
	if !strings.HasPrefix(raw, prefix) {
		return false
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(raw, prefix))
	if err != nil {
		return false
	}
	return string(decoded) == username+":"+password
}

func writeConfluenceJSON(t *testing.T, w http.ResponseWriter, payload any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		t.Errorf("encode fixture: %v", err)
	}
}

func confluenceFixturePage() map[string]any {
	return map[string]any{
		"id":    123,
		"type":  "page",
		"title": "Page",
		"body":  map[string]any{"storage": map[string]any{"value": "<p>Hello <strong>Confluence</strong></p><p>Use &amp;lt; for &lt; and &amp;amp; for &amp;</p>"}},
		"space": map[string]any{"key": "SPACE", "name": "Engineering"},
		"ancestors": []map[string]any{
			{"title": "Root"},
		},
		"version":  map[string]any{"when": "2026-01-01T10:00:00Z"},
		"metadata": map[string]any{"labels": map[string]any{"results": []map[string]any{{"name": "docs"}}}},
		"_links":   map[string]any{"webui": "/display/SPACE/Page"},
	}
}

func confluenceFixtureComment() map[string]any {
	return map[string]any{
		"id":      456,
		"type":    "comment",
		"title":   "Comment",
		"body":    map[string]any{"storage": map[string]any{"value": "<p>Comment text: /export?id=1&amp;copy=2</p>"}},
		"version": map[string]any{"when": "2026-01-01T11:00:00Z"},
		"_links":  map[string]any{"webui": "/display/SPACE/Page?focusedCommentId=c1"},
	}
}

func confluenceFixtureAttachment() map[string]any {
	return map[string]any{
		"id":    789,
		"type":  "attachment",
		"title": "file.txt",
		"space": map[string]any{"key": "SPACE", "name": "Engineering"},
		"metadata": map[string]any{
			"mediaType": "text/plain",
			"labels":    map[string]any{"results": []map[string]any{{"name": "file"}}},
		},
		"extensions": map[string]any{"fileSize": 16},
		"version":    map[string]any{"when": "2026-01-01T12:00:00Z"},
		"_links": map[string]any{
			"webui":    "/download/attachments/file.txt?version=1",
			"download": "/download/attachments/file.txt?version=1",
		},
	}
}

func confluenceTestTime(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatalf("parse test time %q: %v", value, err)
	}
	return parsed
}

func TestBuildConfluenceDocumentIDAddsWikiForCloud(t *testing.T) {
	got := buildConfluenceDocumentID("https://example.atlassian.net", "/display/SPACE/Page", true)
	want := "https://example.atlassian.net/wiki/display/SPACE/Page"
	if got != want {
		t.Fatalf("buildConfluenceDocumentID() = %q, want %q", got, want)
	}

	got = buildConfluenceDocumentID("https://example.atlassian.net/wiki", "/display/SPACE/Page", true)
	if got != want {
		t.Fatalf("buildConfluenceDocumentID() with wiki base = %q, want %q", got, want)
	}
}

func TestConfluenceCQLPathEscapesQuery(t *testing.T) {
	raw := confluenceCQLPath("type=page and space='A B'", "version", 10)
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse path: %v", err)
	}
	if parsed.Query().Get("cql") != "type=page and space='A B'" {
		t.Fatalf("cql = %q", parsed.Query().Get("cql"))
	}
}

func TestConfluenceCQLQuoteEscapesBackslashes(t *testing.T) {
	got := confluenceCQLQuote(`path\name's`)
	want := `path\\name\'s`
	if got != want {
		t.Fatalf("confluenceCQLQuote() = %q, want %q", got, want)
	}
}

// TestConfluenceCQLUpperBoundCoversWholeMinute pins the exclusive upper bound for
// pages and attachments. CQL cannot express the seconds of the window end, so an
// inclusive `<=` on the truncated value drops the rest of that minute and the
// next window's lower bound skips those pages and attachments forever. The
// bound also falls back to confluenceCQLZonePadding when the instance does not
// report the time zone it reads the offset-less literal in.
func TestConfluenceCQLUpperBoundCoversWholeMinute(t *testing.T) {
	connector := newTestConfluenceConnector(t, "https://example.atlassian.net/wiki", map[string]any{
		"index_mode": "page",
		"page_id":    "123",
	})
	end := mustTime(t, "2026-01-04T00:00:30Z")

	cases := map[string]string{
		"page":       connector.pageCQL(nil, end, false),
		"attachment": connector.attachmentCQL("123", nil, end, false),
	}
	for name, cql := range cases {
		if !strings.Contains(cql, `lastmodified < '2026-01-05 00:01'`) {
			t.Fatalf("%s CQL = %q, want an exclusive bound at the next minute tick, widened by the zone padding", name, cql)
		}
		if strings.Contains(cql, `lastmodified <=`) {
			t.Fatalf("%s CQL = %q, want no inclusive upper bound", name, cql)
		}
	}
}

// TestConfluenceCQLBoundsCoverAnyServerTimeZone pins the padded fallback, used
// when the instance does not report its zone: Confluence reads the offset-less
// CQL literal in that zone, so the query has to contain the intended absolute
// window whatever the zone is. inConfluenceWindow then drops the candidates
// outside the window.
func TestConfluenceCQLBoundsCoverAnyServerTimeZone(t *testing.T) {
	connector := newTestConfluenceConnector(t, "https://example.atlassian.net/wiki", map[string]any{
		"index_mode": "page",
		"page_id":    "123",
	})
	start := mustTime(t, "2026-01-04T09:30:15Z")
	end := mustTime(t, "2026-01-04T10:00:30Z")

	cases := map[string]string{
		"page":       connector.pageCQL(&start, end, false),
		"attachment": connector.attachmentCQL("123", &start, end, false),
	}
	zones := []*time.Location{
		time.UTC,
		time.FixedZone("UTC+14", 14*60*60),
		time.FixedZone("UTC-12", -12*60*60),
		time.FixedZone("UTC+5:30", 5*60*60+30*60),
	}
	for name, cql := range cases {
		lower, upper, ok := confluenceCQLBounds(t, cql)
		if !ok {
			t.Fatalf("%s CQL = %q, want both lastmodified bounds", name, cql)
		}
		for _, zone := range zones {
			// A literal with no offset is read as wall-clock time in the
			// server's zone, so rebuild the same clock fields in that zone.
			if got := confluenceInZone(lower, zone); got.After(start.Truncate(time.Minute)) {
				t.Fatalf("%s CQL lower bound %q reads as %v in %v, after the window start %v: pages inside the window would be missed", name, cql, got, zone, start)
			}
			if got := confluenceInZone(upper, zone); !got.After(end) {
				t.Fatalf("%s CQL upper bound %q reads as %v in %v, before the window end %v: rows inside the window would be dropped", name, cql, got, zone, end)
			}
		}
	}
}

// confluenceInZone reads a CQL literal, parsed here as UTC clock fields, as the
// same wall-clock time in zone. That is how Confluence reads an offset-less
// literal configured with that time zone.
func confluenceInZone(literal time.Time, zone *time.Location) time.Time {
	return time.Date(literal.Year(), literal.Month(), literal.Day(), literal.Hour(), literal.Minute(), 0, 0, zone)
}

// confluenceCQLBounds parses the two lastmodified literals out of a CQL string
// and reads them as UTC, which is how they are formatted.
func confluenceCQLBounds(t *testing.T, cql string) (time.Time, time.Time, bool) {
	t.Helper()
	lower := confluenceCQLLiteral(t, cql, "lastmodified >= '")
	upper := confluenceCQLLiteral(t, cql, "lastmodified < '")
	if lower.IsZero() || upper.IsZero() {
		return time.Time{}, time.Time{}, false
	}
	return lower, upper, true
}

func confluenceCQLLiteral(t *testing.T, cql, prefix string) time.Time {
	t.Helper()
	index := strings.Index(cql, prefix)
	if index < 0 {
		return time.Time{}
	}
	rest := cql[index+len(prefix):]
	end := strings.Index(rest, "'")
	if end < 0 {
		return time.Time{}
	}
	parsed, err := time.ParseInLocation("2006-01-02 15:04", rest[:end], time.UTC)
	if err != nil {
		t.Fatalf("CQL = %q, bound %q does not parse: %v", cql, rest[:end], err)
	}
	return parsed
}

func TestConfluenceSemanticIdentifierAlwaysUsesFullPath(t *testing.T) {
	// Every identifier carries the full hierarchical path: space, ancestors, title.
	got := confluenceSemanticIdentifier("Engineering", []string{"Root"}, "Page")
	if got != "Engineering / Root / Page" {
		t.Fatalf("first occurrence identifier = %q, want full path", got)
	}
	if again := confluenceSemanticIdentifier("Engineering", []string{"Root"}, "Page"); again != got {
		t.Fatalf("later occurrence identifier = %q, want stable %q", again, got)
	}
	if bare := confluenceSemanticIdentifier("", nil, "Standalone"); bare != "Standalone" {
		t.Fatalf("no-space identifier = %q, want title only", bare)
	}
	if unnamed := confluenceSemanticIdentifier("Space", nil, ""); unnamed != "Space / Untitled" {
		t.Fatalf("untitled identifier = %q, want Space / Untitled", unnamed)
	}
}

func TestConfluenceWindowKeepsWhatTheCQLAlreadyReturned(t *testing.T) {
	// CQL accepts minute precision only, so pageCQL asks for everything from the
	// start of the waterline minute. The previous run's upper bound is the same
	// minute, so a page updated just before the waterline is covered by neither
	// run unless filtering accepts the same lower bound the query sent.
	start := mustTime(t, "2026-10-27T10:05:30Z")
	end := mustTime(t, "2026-10-27T10:06:00Z")
	if got := confluenceCQLTime(start); got != "2026-10-27 10:05" {
		t.Fatalf("confluenceCQLTime(%v) = %q, want minute precision", start, got)
	}
	inside := mustTime(t, "2026-10-27T10:05:10Z")
	if !inConfluenceWindow(inside, &start, end) {
		t.Fatalf("page updated at %v was dropped although the CQL lower bound covers it", inside)
	}
	before := mustTime(t, "2026-10-27T10:04:59Z")
	if inConfluenceWindow(before, &start, end) {
		t.Fatalf("page updated at %v belongs to the previous window", before)
	}
}

// TestConfluenceCQLBoundsUseReportedTimeZone pins that the bounds are formatted
// in the zone the instance reports, each bound with its own offset, so a window
// that crosses a DST change still asks the server for exactly the intended
// instants instead of a padded range.
func TestConfluenceCQLBoundsUseReportedTimeZone(t *testing.T) {
	connector := newTestConfluenceConnector(t, "https://example.atlassian.net/wiki", map[string]any{
		"index_mode": "page",
		"page_id":    "123",
	})
	connector.getJSON = func(ctx context.Context, path string, out any) error {
		if path != "rest/api/user/current" {
			return errors.New("unexpected path " + path)
		}
		return json.Unmarshal([]byte(`{"timeZone":"America/New_York"}`), out)
	}
	if connector.resolveCQLZone(context.Background()) == nil {
		t.Fatalf("resolveCQLZone() = nil, want the reported zone")
	}

	// 01:30 EST to 03:30 EDT: the window spans the 2026-03-08 spring-forward.
	start := mustTime(t, "2026-03-08T06:30:00Z")
	end := mustTime(t, "2026-03-08T07:30:00Z")
	for name, cql := range map[string]string{
		"page":       connector.pageCQL(&start, end, false),
		"attachment": connector.attachmentCQL("123", &start, end, false),
	} {
		if !strings.Contains(cql, `lastmodified >= '2026-03-08 01:30'`) {
			t.Fatalf("%s CQL = %q, want the lower bound at 01:30 EST", name, cql)
		}
		if !strings.Contains(cql, `lastmodified < '2026-03-08 03:31'`) {
			t.Fatalf("%s CQL = %q, want the upper bound at 03:31 EDT", name, cql)
		}
		if strings.Contains(cql, "2026-03-07") || strings.Contains(cql, "2026-03-09") {
			t.Fatalf("%s CQL = %q, want the exact window with no zone padding", name, cql)
		}
	}
}

func TestConfluenceLocationAcceptsInstanceZoneSettings(t *testing.T) {
	zone := confluenceLocation("Asia/Kolkata")
	if zone == nil {
		t.Fatalf("confluenceLocation(%q) = nil, want a location", "Asia/Kolkata")
	}
	if _, offset := time.Date(2026, 1, 4, 10, 0, 0, 0, zone).Zone(); offset != 5*60*60+30*60 {
		t.Fatalf("Asia/Kolkata offset = %d, want 19800", offset)
	}
	if zone := confluenceLocation("+05:30"); zone == nil {
		t.Fatalf("confluenceLocation(%q) = nil, want a fixed zone", "+05:30")
	} else if _, offset := time.Date(2026, 1, 4, 10, 0, 0, 0, zone).Zone(); offset != 5*60*60+30*60 {
		t.Fatalf("+05:30 offset = %d, want 19800", offset)
	}
	if zone := confluenceLocation(""); zone != nil {
		t.Fatalf("confluenceLocation(%q) = %v, want nil", "", zone)
	}
	if zone := confluenceLocation("Not/AZone"); zone != nil {
		t.Fatalf("confluenceLocation(%q) = %v, want nil", "Not/AZone", zone)
	}
}

// openConfluenceTestSync opens a Confluence sync session and closes it when the
// test ends.
func openConfluenceTestSync(t *testing.T, connector *ConfluenceConnector, request SyncRequest) SyncSession {
	t.Helper()
	session, err := connector.OpenSync(context.Background(), request)
	if err != nil {
		t.Fatalf("OpenSync() error = %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// nextConfluenceTestBatch returns the next batch of a Confluence sync session.
func nextConfluenceTestBatch(t *testing.T, session SyncSession) SyncBatch {
	t.Helper()
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch() error = %v", err)
	}
	return batch
}

// TestConfluenceSyncQueriesWindowInReportedTimeZone is the regression test for
// #22260. The instance reports a zone ahead of UTC and the space holds more
// pages outside the window than one search may page through. Interpreting the
// offset-less literals in the reported zone asks for the window itself, so the
// in-window page arrives and no padded candidate is paged through.
func TestConfluenceSyncQueriesWindowInReportedTimeZone(t *testing.T) {
	zone, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatalf("load Asia/Kolkata: %v", err)
	}
	windowStart := mustTime(t, "2026-01-04T10:00:00Z")
	windowEnd := mustTime(t, "2026-01-04T10:05:00Z")

	pages := make([]confluenceWindowPage, 0, maxConfluenceSearchPages+2)
	for i := 0; i <= maxConfluenceSearchPages; i++ {
		pages = append(pages, confluenceWindowPage{
			id:    fmt.Sprintf("%d", 1000+i),
			title: fmt.Sprintf("Older%d", i),
			when:  windowStart.Add(-2 * time.Hour).Add(time.Duration(i) * time.Second),
		})
	}
	pages = append(pages, confluenceWindowPage{id: "2000", title: "InWindow", when: windowStart.Add(2 * time.Minute)})

	server, counters := newConfluenceWindowFixtureServer(t, &confluenceWindowFixture{zoneName: "Asia/Kolkata", zone: zone, pages: pages})
	defer server.Close()

	connector := newTestConfluenceConnector(t, server.URL, map[string]any{"batch_size": 1})
	session := openConfluenceTestSync(t, connector, SyncRequest{WindowStart: &windowStart, WindowEnd: windowEnd})

	batch := nextConfluenceTestBatch(t, session)
	if len(batch.Documents) != 1 || batch.Documents[0].SourceID != server.URL+"/wiki/display/SPACE/InWindow" {
		t.Fatalf("documents = %#v, want only the in-window page", batch.Documents)
	}
	if !strings.Contains(counters.pageCQL, `lastmodified >= '2026-01-04 15:30'`) ||
		!strings.Contains(counters.pageCQL, `lastmodified < '2026-01-04 15:36'`) {
		t.Fatalf("page CQL = %q, want the window formatted in the reported zone", counters.pageCQL)
	}
	if counters.pageSearches != 1 {
		t.Fatalf("page searches = %d, want 1: no candidate outside the window may be paged through", counters.pageSearches)
	}
	if _, err := session.NextBatch(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("second NextBatch() error = %v, want EOF", err)
	}
}

// TestConfluenceSyncPadsBoundsWhenZoneIsUnknown covers the fallback: an instance
// that reports no zone keeps the widened bounds, and the candidates the padding
// admits are dropped before any comment, body or attachment work.
func TestConfluenceSyncPadsBoundsWhenZoneIsUnknown(t *testing.T) {
	windowStart := mustTime(t, "2026-01-04T10:00:00Z")
	windowEnd := mustTime(t, "2026-01-04T10:05:00Z")
	pages := []confluenceWindowPage{
		{id: "1", title: "BeforeWindowA", when: windowStart.Add(-90 * time.Minute)},
		{id: "2", title: "BeforeWindowB", when: windowStart.Add(-30 * time.Minute)},
		{id: "3", title: "InWindow", when: windowStart.Add(2 * time.Minute)},
	}
	server, counters := newConfluenceWindowFixtureServer(t, &confluenceWindowFixture{zone: time.UTC, pages: pages})
	defer server.Close()

	connector := newTestConfluenceConnector(t, server.URL, map[string]any{"batch_size": 10})
	session := openConfluenceTestSync(t, connector, SyncRequest{WindowStart: &windowStart, WindowEnd: windowEnd})

	batch := nextConfluenceTestBatch(t, session)
	if len(batch.Documents) != 1 || batch.Documents[0].SourceID != server.URL+"/wiki/display/SPACE/InWindow" {
		t.Fatalf("documents = %#v, want only the in-window page", batch.Documents)
	}
	if !strings.Contains(counters.pageCQL, `lastmodified >= '2026-01-03 10:00'`) {
		t.Fatalf("page CQL = %q, want the padded lower bound", counters.pageCQL)
	}
	if counters.commentSearches != 1 {
		t.Fatalf("comment searches = %d, want 1: out-of-window candidates must not be built", counters.commentSearches)
	}
}

// TestConfluenceSyncPagesThroughPaddedCandidates covers the padded fallback on a
// space where more candidates sit before the window than one search's default
// page ceiling covers. The padding still admits them, so the search budget is
// sized in candidates and the sync reaches the in-window page instead of failing
// on every retry from the same waterline.
func TestConfluenceSyncPagesThroughPaddedCandidates(t *testing.T) {
	windowStart := mustTime(t, "2026-01-04T10:00:00Z")
	windowEnd := mustTime(t, "2026-01-04T10:05:00Z")

	pages := make([]confluenceWindowPage, 0, maxConfluenceSearchPages+2)
	for i := 0; i <= maxConfluenceSearchPages; i++ {
		pages = append(pages, confluenceWindowPage{
			id:    fmt.Sprintf("%d", 3000+i),
			title: fmt.Sprintf("Padded%d", i),
			when:  windowStart.Add(-90 * time.Minute).Add(time.Duration(i) * time.Second),
		})
	}
	pages = append(pages, confluenceWindowPage{id: "4000", title: "InWindow", when: windowStart.Add(2 * time.Minute)})

	server, counters := newConfluenceWindowFixtureServer(t, &confluenceWindowFixture{zone: time.UTC, pages: pages})
	defer server.Close()

	connector := newTestConfluenceConnector(t, server.URL, map[string]any{"batch_size": 1})
	session := openConfluenceTestSync(t, connector, SyncRequest{WindowStart: &windowStart, WindowEnd: windowEnd})

	batch := nextConfluenceTestBatch(t, session)
	if len(batch.Documents) != 1 || batch.Documents[0].SourceID != server.URL+"/wiki/display/SPACE/InWindow" {
		t.Fatalf("documents = %#v, want only the in-window page", batch.Documents)
	}
	if !strings.Contains(counters.pageCQL, `lastmodified >= '2026-01-03 10:00'`) {
		t.Fatalf("page CQL = %q, want the padded lower bound", counters.pageCQL)
	}
	if counters.pageSearches != len(pages) {
		t.Fatalf("page searches = %d, want %d: every padded candidate is paged before the in-window page", counters.pageSearches, len(pages))
	}
}

// TestConfluenceSyncCoversRepeatedHourWindow covers a window that crosses a
// fall-back transition. Both bounds fall inside the repeated hour, where an
// offset-less literal names two instants and the second occurrence's wall clock
// is earlier than the first: formatted as-is the bounds reverse and the server
// returns nothing. Both are widened past the transition so the whole window is
// covered, and inConfluenceWindow still keeps only the intended rows.
func TestConfluenceSyncCoversRepeatedHourWindow(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("load America/New_York: %v", err)
	}
	windowStart := mustTime(t, "2026-11-01T05:50:00Z")
	windowEnd := mustTime(t, "2026-11-01T06:10:00Z")
	pages := []confluenceWindowPage{
		{id: "1", title: "BeforeWindow", when: mustTime(t, "2026-11-01T05:30:00Z")},
		{id: "2", title: "FirstOccurrence", when: mustTime(t, "2026-11-01T05:55:00Z")},
		{id: "3", title: "SecondOccurrence", when: mustTime(t, "2026-11-01T06:05:00Z")},
	}
	server, counters := newConfluenceWindowFixtureServer(t, &confluenceWindowFixture{zoneName: "America/New_York", zone: zone, pages: pages})
	defer server.Close()

	connector := newTestConfluenceConnector(t, server.URL, map[string]any{"batch_size": 10})
	session := openConfluenceTestSync(t, connector, SyncRequest{WindowStart: &windowStart, WindowEnd: windowEnd})

	batch := nextConfluenceTestBatch(t, session)
	got := make([]string, 0, len(batch.Documents))
	for _, doc := range batch.Documents {
		got = append(got, strings.TrimPrefix(doc.SourceID, server.URL+"/wiki/display/SPACE/"))
	}
	if strings.Join(got, ",") != "FirstOccurrence,SecondOccurrence" {
		t.Fatalf("documents = %v, want both pages inside the window", got)
	}
	if !strings.Contains(counters.pageCQL, `lastmodified >= '2026-11-01 00:50'`) {
		t.Fatalf("page CQL = %q, want the lower bound widened past the repeated hour", counters.pageCQL)
	}
	if !strings.Contains(counters.pageCQL, `lastmodified < '2026-11-01 02:11'`) {
		t.Fatalf("page CQL = %q, want the upper bound widened past the repeated hour", counters.pageCQL)
	}
}

// TestConfluenceSyncCoversWindowInsideRepeatedHour covers a window that sits
// inside the second occurrence of a repeated hour. Both bounds are ambiguous, so
// a server resolving the overlap to the earlier offset would return the first
// occurrence and drop the requested rows; the widened bounds contain both
// occurrences and inConfluenceWindow keeps the intended rows.
func TestConfluenceSyncCoversWindowInsideRepeatedHour(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("load America/New_York: %v", err)
	}
	windowStart := mustTime(t, "2026-11-01T06:05:00Z")
	windowEnd := mustTime(t, "2026-11-01T06:10:00Z")
	pages := []confluenceWindowPage{
		{id: "1", title: "FirstOccurrenceOnly", when: mustTime(t, "2026-11-01T05:07:00Z")},
		{id: "2", title: "InsideRepeatedHour", when: mustTime(t, "2026-11-01T06:07:00Z")},
	}
	server, counters := newConfluenceWindowFixtureServer(t, &confluenceWindowFixture{zoneName: "America/New_York", zone: zone, pages: pages})
	defer server.Close()

	connector := newTestConfluenceConnector(t, server.URL, map[string]any{"batch_size": 10})
	session := openConfluenceTestSync(t, connector, SyncRequest{WindowStart: &windowStart, WindowEnd: windowEnd})

	batch := nextConfluenceTestBatch(t, session)
	if len(batch.Documents) != 1 || batch.Documents[0].SourceID != server.URL+"/wiki/display/SPACE/InsideRepeatedHour" {
		t.Fatalf("documents = %#v, want only the page inside the second occurrence", batch.Documents)
	}
	if !strings.Contains(counters.pageCQL, `lastmodified >= '2026-11-01 00:05'`) {
		t.Fatalf("page CQL = %q, want the lower bound widened past the repeated hour", counters.pageCQL)
	}
	if !strings.Contains(counters.pageCQL, `lastmodified < '2026-11-01 02:11'`) {
		t.Fatalf("page CQL = %q, want the upper bound widened past the repeated hour", counters.pageCQL)
	}
}

// TestConfluenceSyncPadsBoundsWhenAccountZoneLookupFails pins the zone contract:
// CQL literals are read in the search account's zone, so when the account
// response fails the instance default is not a substitute, because the account
// may carry a zone of its own. The sync keeps the padded bounds, which contain
// the window whatever that zone is.
func TestConfluenceSyncPadsBoundsWhenAccountZoneLookupFails(t *testing.T) {
	zone, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatalf("load America/Los_Angeles: %v", err)
	}
	windowStart := mustTime(t, "2026-01-04T10:00:00Z")
	windowEnd := mustTime(t, "2026-01-04T10:05:00Z")
	pages := []confluenceWindowPage{
		{id: "1", title: "BeforeWindow", when: windowStart.Add(-2 * time.Hour)},
		{id: "2", title: "InWindow", when: windowStart.Add(2 * time.Minute)},
	}
	server, counters := newConfluenceWindowFixtureServer(t, &confluenceWindowFixture{
		zoneName:         "America/Los_Angeles",
		zone:             zone,
		pages:            pages,
		accountZoneFails: true,
	})
	defer server.Close()

	connector := newTestConfluenceConnector(t, server.URL, map[string]any{"batch_size": 10})
	session := openConfluenceTestSync(t, connector, SyncRequest{WindowStart: &windowStart, WindowEnd: windowEnd})

	batch := nextConfluenceTestBatch(t, session)
	if len(batch.Documents) != 1 || batch.Documents[0].SourceID != server.URL+"/wiki/display/SPACE/InWindow" {
		t.Fatalf("documents = %#v, want only the in-window page", batch.Documents)
	}
	if !strings.Contains(counters.pageCQL, `lastmodified >= '2026-01-03 10:00'`) {
		t.Fatalf("page CQL = %q, want the padded lower bound, not the instance default", counters.pageCQL)
	}
	if strings.Contains(counters.pageCQL, `'2026-01-03 02:00'`) {
		t.Fatalf("page CQL = %q, want no bound formatted in the instance default after a failed account lookup", counters.pageCQL)
	}
}

// confluenceWindowPage is one page the window fixture serves, ordered by
// lastmodified like a real Confluence search.
type confluenceWindowPage struct {
	id    string
	title string
	when  time.Time
}

type confluenceWindowCounters struct {
	pageSearches       int
	attachmentSearches int
	commentSearches    int
	pageCQL            string
}

// confluenceWindowFixture serves a search that reads the offset-less CQL
// lastmodified literals in zone, the way Confluence reads them, and returns only
// the pages inside the bounds.
type confluenceWindowFixture struct {
	t        *testing.T
	zoneName string
	zone     *time.Location
	pages    []confluenceWindowPage
	counters *confluenceWindowCounters
	// accountZoneFails makes the account endpoint fail while the instance keeps
	// reporting zoneName as its default: the case where the account may have a
	// zone of its own that the sync cannot read. An empty zoneName makes both
	// endpoints fail, standing in for an instance that reports no zone.
	accountZoneFails bool
}

// newConfluenceWindowFixtureServer serves the fixture and returns the server and
// the counters it records.
func newConfluenceWindowFixtureServer(t *testing.T, fixture *confluenceWindowFixture) (*httptest.Server, *confluenceWindowCounters) {
	t.Helper()
	withConnectorLoopbackTestHook(t)
	fixture.t = t
	fixture.counters = &confluenceWindowCounters{}
	server := httptest.NewServer(http.HandlerFunc(fixture.serve))
	return server, fixture.counters
}

func (f *confluenceWindowFixture) serve(w http.ResponseWriter, r *http.Request) {
	if !confluenceHasBasicAuth(r, "user@example.com", "token") {
		http.Error(w, "bad auth", http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/wiki/api/v2/spaces":
		writeConfluenceJSON(f.t, w, map[string]any{"results": []map[string]any{{"key": "SPACE", "name": "Engineering"}}})
	case "/wiki/rest/api/user/current":
		if f.accountZoneFails {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		f.writeZone(w, "timeZone", f.zoneName)
	case "/wiki/rest/api/settings/systemInfo":
		f.writeZone(w, "defaultTimeZone", f.zoneName)
	case "/wiki/rest/api/content/search":
		f.serveSearch(w, r)
	default:
		f.t.Errorf("unexpected request %s", r.URL.String())
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}
}

func (f *confluenceWindowFixture) writeZone(w http.ResponseWriter, field, name string) {
	if name == "" {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	writeConfluenceJSON(f.t, w, map[string]any{field: name})
}

func (f *confluenceWindowFixture) serveSearch(w http.ResponseWriter, r *http.Request) {
	cql := r.URL.Query().Get("cql")
	switch {
	case strings.Contains(cql, "type=page"):
		f.counters.pageSearches++
		if f.counters.pageCQL == "" {
			f.counters.pageCQL = cql
		}
		f.writePageResults(w, r, cql)
	case strings.Contains(cql, "type=attachment"):
		f.counters.attachmentSearches++
		writeConfluenceJSON(f.t, w, map[string]any{"results": []any{}})
	case strings.Contains(cql, "type=comment"):
		f.counters.commentSearches++
		writeConfluenceJSON(f.t, w, map[string]any{"results": []any{}})
	default:
		f.t.Errorf("unexpected CQL: %q", cql)
		http.Error(w, "unexpected cql", http.StatusInternalServerError)
	}
}

func (f *confluenceWindowFixture) writePageResults(w http.ResponseWriter, r *http.Request, cql string) {
	matched := f.matchedPages(cql)
	start := confluenceQueryInt(r, "start")
	limit := confluenceQueryInt(r, "limit")
	if limit <= 0 {
		limit = 25
	}
	end := start + limit
	if end > len(matched) {
		end = len(matched)
	}
	results := make([]map[string]any, 0, len(matched))
	if start < len(matched) {
		for _, page := range matched[start:end] {
			results = append(results, confluenceWindowPageJSON(page))
		}
	}
	links := map[string]any{}
	if end < len(matched) {
		values := url.Values{}
		values.Set("cql", cql)
		values.Set("limit", fmt.Sprint(limit))
		values.Set("start", fmt.Sprint(end))
		links["next"] = "/wiki/rest/api/content/search?" + values.Encode()
	}
	writeConfluenceJSON(f.t, w, map[string]any{"results": results, "_links": links})
}

func (f *confluenceWindowFixture) matchedPages(cql string) []confluenceWindowPage {
	lower, hasLower := confluenceCQLBoundInZone(f.t, cql, "lastmodified >= '", f.zone)
	upper, hasUpper := confluenceCQLBoundInZone(f.t, cql, "lastmodified < '", f.zone)
	matched := make([]confluenceWindowPage, 0, len(f.pages))
	for _, page := range f.pages {
		if hasLower && page.when.Before(lower) {
			continue
		}
		if hasUpper && !page.when.Before(upper) {
			continue
		}
		matched = append(matched, page)
	}
	return matched
}

func confluenceWindowPageJSON(page confluenceWindowPage) map[string]any {
	return map[string]any{
		"id":      page.id,
		"type":    "page",
		"title":   page.title,
		"body":    map[string]any{"storage": map[string]any{"value": "<p>" + page.title + "</p>"}},
		"space":   map[string]any{"key": "SPACE", "name": "Engineering"},
		"version": map[string]any{"when": page.when.UTC().Format(time.RFC3339)},
		"_links":  map[string]any{"webui": "/display/SPACE/" + page.title},
	}
}

func confluenceCQLBoundInZone(t *testing.T, cql, prefix string, zone *time.Location) (time.Time, bool) {
	t.Helper()
	index := strings.Index(cql, prefix)
	if index < 0 {
		return time.Time{}, false
	}
	rest := cql[index+len(prefix):]
	end := strings.Index(rest, "'")
	if end < 0 {
		t.Fatalf("CQL = %q, %q has no closing quote", cql, prefix)
	}
	parsed, err := time.ParseInLocation("2006-01-02 15:04", rest[:end], zone)
	if err != nil {
		t.Fatalf("CQL = %q, bound %q does not parse: %v", cql, rest[:end], err)
	}
	return parsed, true
}

func confluenceQueryInt(r *http.Request, key string) int {
	value, err := strconv.Atoi(r.URL.Query().Get(key))
	if err != nil {
		return 0
	}
	return value
}
