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
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestRSSConnectorOpenSyncFullAndIncremental verifies full and windowed sync.
func TestRSSConnectorOpenSyncFullAndIncremental(t *testing.T) {
	connector, err := NewRSSConnector(map[string]any{"feed_url": "https://example.com/feed.xml", "batch_size": 1})
	if err != nil {
		t.Fatalf("NewRSSConnector failed: %v", err)
	}
	connector.fetchFeed = staticRSSFeed

	fullSession, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, WindowEnd: mustTime(t, "2026-01-05T00:00:00Z")})
	if err != nil {
		t.Fatalf("OpenSync full failed: %v", err)
	}
	first, err := fullSession.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch first failed: %v", err)
	}
	if len(first.Documents) != 1 || first.Documents[0].SourceID != expectedRSSSourceID("entry-old") {
		t.Fatalf("unexpected first full batch: %+v", first.Documents)
	}
	second, err := fullSession.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch second failed: %v", err)
	}
	if len(second.Documents) != 1 || second.Documents[0].SourceID != expectedRSSSourceID("entry-new") {
		t.Fatalf("unexpected second full batch: %+v", second.Documents)
	}
	if _, err = fullSession.NextBatch(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("NextBatch EOF = %v", err)
	}

	start := mustTime(t, "2026-01-02T00:00:00Z")
	incrementalSession, err := connector.OpenSync(t.Context(), SyncRequest{WindowStart: &start, WindowEnd: mustTime(t, "2026-01-04T00:00:00Z")})
	if err != nil {
		t.Fatalf("OpenSync incremental failed: %v", err)
	}
	batch, err := incrementalSession.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch incremental failed: %v", err)
	}
	if len(batch.Documents) != 1 {
		t.Fatalf("incremental batch len = %d, want 1", len(batch.Documents))
	}
	doc := batch.Documents[0]
	if doc.SourceID != expectedRSSSourceID("entry-new") {
		t.Fatalf("incremental source id = %s", doc.SourceID)
	}
	if doc.SemanticIdentifier != "New title" {
		t.Fatalf("semantic identifier = %q", doc.SemanticIdentifier)
	}
	if string(doc.Blob) != "New title\n\nNew body" {
		t.Fatalf("blob = %q", string(doc.Blob))
	}
	if doc.Metadata["link"] != "https://example.com/new" {
		t.Fatalf("link metadata = %v", doc.Metadata["link"])
	}
	if doc.Fingerprint == "" {
		t.Fatalf("fingerprint is empty")
	}
}

func TestRSSConnectorFingerprintTracksMetadata(t *testing.T) {
	read := func(t *testing.T, fields string) SourceDocument {
		t.Helper()
		c, err := NewRSSConnector(map[string]any{"feed_url": "https://example.com/feed.xml"})
		if err != nil {
			t.Fatal(err)
		}
		c.fetchFeed = func(context.Context, string) ([]byte, error) {
			return []byte(`<rss version="2.0"><channel><item>
<guid isPermaLink="false">release</guid><title>Release</title><description>Notes</description>` +
				fields + `</item></channel></rss>`), nil
		}
		start := mustTime(t, "2026-01-02T00:00:00Z")
		documents := firstSyncBatch(t, c, SyncRequest{WindowStart: &start})
		if len(documents) != 1 {
			t.Fatalf("documents = %+v, want one", documents)
		}
		return documents[0]
	}

	const fields = `<category>beta</category><link>https://example.com/v1</link><author>Lee</author>`
	base := read(t, fields)
	if base.Fingerprint == "" || read(t, fields).Fingerprint != base.Fingerprint {
		t.Fatal("an unchanged entry must have a stable, nonempty fingerprint")
	}
	for _, tc := range []struct{ key, old, new string }{
		{"categories", "beta", "stable"},
		{"link", "/v1", "/v2"},
		{"author", "Lee", "Chen"},
		{"categories", "<category>beta</category>", ""},
	} {
		t.Run(tc.key, func(t *testing.T) {
			next := read(t, strings.Replace(fields, tc.old, tc.new, 1))
			if next.SourceID != base.SourceID || string(next.Blob) != string(base.Blob) {
				t.Fatalf("metadata edit changed identity or body: %+v", next)
			}
			if reflect.DeepEqual(next.Metadata[tc.key], base.Metadata[tc.key]) {
				t.Fatalf("expected %s to change", tc.key)
			}
			if next.Fingerprint == base.Fingerprint {
				t.Fatalf("%s changed from %v to %v but fingerprint stayed %s", tc.key, base.Metadata[tc.key], next.Metadata[tc.key], next.Fingerprint)
			}
		})
	}
}

func TestRSSConnectorIncrementalSyncIncludesUndatedItems(t *testing.T) {
	c, err := NewRSSConnector(map[string]any{"feed_url": "https://example.com/feed.xml", "batch_size": 1})
	if err != nil {
		t.Fatal(err)
	}
	c.fetchFeed = func(context.Context, string) ([]byte, error) {
		return []byte(`<rss version="2.0"><channel>
<title>Release notes</title><link>https://example.com</link><description>Product release notes</description>
<item><guid isPermaLink="false">undated</guid><title>Undated</title><description>New content</description></item>
<item><guid isPermaLink="false">at-start</guid><title>Already synced</title><pubDate>Fri, 02 Jan 2026 00:00:00 +0000</pubDate></item>
<item><guid isPermaLink="false">at-end</guid><title>Current window</title><pubDate>Sun, 04 Jan 2026 00:00:00 +0000</pubDate></item>
<item><guid isPermaLink="false">future</guid><title>Future</title><pubDate>Mon, 05 Jan 2026 00:00:00 +0000</pubDate></item>
</channel></rss>`), nil
	}
	start := mustTime(t, "2026-01-02T00:00:00Z")
	request := SyncRequest{WindowStart: &start, WindowEnd: mustTime(t, "2026-01-04T00:00:00Z")}
	open := func(t *testing.T, req SyncRequest) SyncSession {
		t.Helper()
		session, err := c.OpenSync(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = session.Close() })
		return session
	}

	t.Run("undated_item_and_resume", func(t *testing.T) {
		session := open(t, request)
		batch, err := session.NextBatch(t.Context())
		wantID := expectedRSSSourceID("undated")
		if err != nil || len(batch.Documents) != 1 || batch.Documents[0].SourceID != wantID {
			t.Fatalf("first batch = %+v, err = %v, want %s", batch, err, wantID)
		}
		doc := batch.Documents[0]
		if !doc.UpdatedAt.IsZero() || doc.Fingerprint == "" || string(doc.Blob) != "Undated\n\nNew content" {
			t.Fatalf("unexpected undated document: %+v", doc)
		}
		if batch.Checkpoint == nil || batch.Checkpoint.SourceID != wantID {
			t.Fatalf("checkpoint = %+v, want %s", batch.Checkpoint, wantID)
		}
		resume := request
		resume.Resume = batch.Checkpoint
		resumed := open(t, resume)
		batch, err = resumed.NextBatch(t.Context())
		if wantID := expectedRSSSourceID("at-end"); err != nil || len(batch.Documents) != 1 || batch.Documents[0].SourceID != wantID {
			t.Fatalf("after resume = %+v, err = %v, want %s", batch, err, wantID)
		}
		if _, err := resumed.NextBatch(t.Context()); !errors.Is(err, io.EOF) {
			t.Fatalf("resumed session end = %v, want EOF", err)
		}
	})

	t.Run("dated_items_keep_original_window", func(t *testing.T) {
		session := open(t, request)
		var dated []string
		for {
			batch, err := session.NextBatch(t.Context())
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, doc := range batch.Documents {
				if !doc.UpdatedAt.IsZero() {
					dated = append(dated, doc.SourceID)
				}
			}
		}
		if wantID := expectedRSSSourceID("at-end"); len(dated) != 1 || dated[0] != wantID {
			t.Fatalf("dated documents = %v, want only %s", dated, wantID)
		}
	})
}

// TestRSSConnectorOpenPrune verifies complete slim snapshot generation.
func TestRSSConnectorOpenPrune(t *testing.T) {
	connector, err := NewRSSConnector(map[string]any{"feed_url": "https://example.com/feed.xml", "batch_size": 10})
	if err != nil {
		t.Fatalf("NewRSSConnector failed: %v", err)
	}
	connector.fetchFeed = staticRSSFeed
	session, err := connector.OpenPrune(t.Context(), PruneRequest{})
	if err != nil {
		t.Fatalf("OpenPrune failed: %v", err)
	}
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	if len(batch.Documents) != 3 {
		t.Fatalf("prune snapshot len = %d, want 3", len(batch.Documents))
	}
	if batch.Documents[0].SourceID != expectedRSSSourceID("entry-old") ||
		batch.Documents[1].SourceID != expectedRSSSourceID("entry-new") ||
		batch.Documents[2].SourceID != expectedRSSSourceID("entry-future") {
		t.Fatalf("unexpected prune ids: %+v", batch.Documents)
	}
}

// TestRSSConnectorOpenSyncResumesAfterCheckpoint verifies retry resumes after committed entries.
func TestRSSConnectorOpenSyncResumesAfterCheckpoint(t *testing.T) {
	connector, err := NewRSSConnector(map[string]any{"feed_url": "https://example.com/feed.xml", "batch_size": 2})
	if err != nil {
		t.Fatalf("NewRSSConnector failed: %v", err)
	}
	connector.fetchFeed = staticRSSFeed

	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, WindowEnd: mustTime(t, "2026-01-07T00:00:00Z")})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	first, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch first failed: %v", err)
	}
	if len(first.Documents) != 2 {
		t.Fatalf("first batch len = %d, want 2", len(first.Documents))
	}
	if first.Checkpoint == nil || first.Checkpoint.SourceID != expectedRSSSourceID("entry-new") {
		t.Fatalf("first checkpoint = %+v, want entry-new", first.Checkpoint)
	}

	resumed, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, WindowEnd: mustTime(t, "2026-01-07T00:00:00Z"), Resume: first.Checkpoint})
	if err != nil {
		t.Fatalf("resume OpenSync failed: %v", err)
	}
	second, err := resumed.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("resume NextBatch failed: %v", err)
	}
	if len(second.Documents) != 1 || second.Documents[0].SourceID != expectedRSSSourceID("entry-future") {
		t.Fatalf("resume documents = %+v, want entry-future", second.Documents)
	}
	if second.Checkpoint == nil || second.Checkpoint.SourceID != expectedRSSSourceID("entry-future") {
		t.Fatalf("resume checkpoint = %+v, want entry-future", second.Checkpoint)
	}
	if _, err = resumed.NextBatch(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("resume EOF = %v", err)
	}
}

func TestRSSConnectorReadsDeclaredXMLEncoding(t *testing.T) {
	const rss = `<rss version="2.0"><channel><item><guid>entry</guid><title>%s</title><description>%s</description></item></channel></rss>`
	const atom = `<feed xmlns="http://www.w3.org/2005/Atom"><entry><id>entry</id><title>%s</title><content>%s</content></entry></feed>`
	tests := []struct {
		name, declaration, feed, title, body, want, wantError string
	}{
		{"ISO-8859-1 RSS", `<?xml version="1.0" encoding="ISO-8859-1"?>`, rss, "Caf\xe9", "Lettre d'\xe9t\xe9", "Café\n\nLettre d'été", ""},
		{"windows-1252 Atom", `<?xml version="1.0" encoding="windows-1252"?>`, atom, "It\x92s news", "Price: \x80", "It’s news\n\nPrice: €", ""},
		{"default UTF-8", "", rss, "中文", "Café", "中文\n\nCafé", ""},
		{"unknown charset", `<?xml version="1.0" encoding="x-no-such-charset"?>`, rss, "News", "Body", "", "x-no-such-charset"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := syncSingleRSSItem(t, tc.declaration+fmt.Sprintf(tc.feed, tc.title, tc.body))
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("OpenSync error = %v, want %q", err, tc.wantError)
				}
				return
			}
			if err != nil {
				t.Fatalf("OpenSync failed: %v", err)
			}
			if doc.SourceID != expectedRSSSourceID("entry") || string(doc.Blob) != tc.want {
				t.Fatalf("document ID or text incorrect: %q, %q; want %q, %q", doc.SourceID, doc.Blob, expectedRSSSourceID("entry"), tc.want)
			}
		})
	}
}

func TestRSSConnectorPrefersItemElementsOverExtensions(t *testing.T) {
	const feed = `<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:g="http://base.google.com/ns/1.0" xmlns:media="http://search.yahoo.com/mrss/"%s><channel><item>%s</item></channel></rss>`
	const own = `<title>Release 2.1</title><link>https://example.com/2.1</link><description>Faster imports.</description>`
	const caption = `<media:title>Screenshot</media:title><media:description>The import page.</media:description>`
	const extension = `<g:title>Release 2.1</g:title><g:link>https://example.com/2.1</g:link><g:description>Faster imports.</g:description>`
	tests := []struct {
		name, xmlns, item string
	}{
		{"link", "", own + `<atom:link href="https://example.com/2.1" rel="standout"/>`},
		{"title", "", own + `<media:title>Screenshot</media:title>`},
		{"description", "", own + `<media:description>The import page.</media:description>`},
		{"empty extension", "", own + `<media:description/>`},
		{"unknown extension", "", own + `<x:title xmlns:x="https://example.com/ns">Screenshot</x:title>`},
		{"default namespace", ` xmlns="http://backend.userland.com/rss2"`, own + caption},
		{"extension first", "", caption + own},
		{"repeated element", "", `<title>Draft</title>` + own + `<title/>`},
		{"extension only", "", extension},
		{"own elements empty", "", `<title/><link/><description/>` + extension},
		{"padded text", "", "<title>\n Release 2.1\n</title><link>\n https://example.com/2.1\n</link><description>\n Faster imports.\n</description>"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := syncSingleRSSItem(t, fmt.Sprintf(feed, tc.xmlns, tc.item))
			if err != nil {
				t.Fatalf("OpenSync failed: %v", err)
			}
			if doc.Metadata["link"] != "https://example.com/2.1" {
				t.Errorf("link metadata = %v", doc.Metadata["link"])
			}
			if string(doc.Blob) != "Release 2.1\n\nFaster imports." {
				t.Errorf("blob = %q", doc.Blob)
			}
		})
	}
}

// A new ID for a stored document would import its item a second time.
func TestRSSConnectorKeepsSourceIDWithoutGUID(t *testing.T) {
	const own = `<title>Release 2.1</title><link>https://example.com/2.1</link>`
	tests := []struct {
		name, item, idText string
	}{
		{"own link", own, "https://example.com/2.1"},
		{"cleared link", own + `<atom:link xmlns:atom="http://www.w3.org/2005/Atom" href="https://example.com/2.1"/>`, "Release 2.1"},
		{"replaced title", `<title>Release 2.1</title><media:title xmlns:media="http://search.yahoo.com/mrss/">Screenshot</media:title>`, "Screenshot"},
		{"cleared link and title", own + `<x:link xmlns:x="https://example.com/ns"/><x:title xmlns:x="https://example.com/ns"/>`, "https://example.com/2.1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := syncSingleRSSItem(t, `<rss><channel><item>`+tc.item+`</item></channel></rss>`)
			if err != nil {
				t.Fatalf("OpenSync failed: %v", err)
			}
			if doc.SourceID != expectedRSSSourceID(tc.idText) {
				t.Errorf("source ID %s is not made from %q", doc.SourceID, tc.idText)
			}
		})
	}
}

func TestRSSConnectorOpenSyncResumeRejectsMissingCheckpoint(t *testing.T) {
	connector, err := NewRSSConnector(map[string]any{"feed_url": "https://example.com/feed.xml", "batch_size": 2})
	if err != nil {
		t.Fatalf("NewRSSConnector failed: %v", err)
	}
	connector.fetchFeed = staticRSSFeed

	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, Resume: &SyncCheckpoint{}})
	if session != nil || err == nil || !errors.Is(err, ErrSyncResumeInvalid) {
		t.Fatalf("resume OpenSync = session %v, err %v, want ErrSyncResumeInvalid", session, err)
	}
}

func TestRSSConnectorValidateConnectorSetting(t *testing.T) {
	connector, err := NewRSSConnector(map[string]any{"feed_url": "https://example.com/feed.xml"})
	if err != nil {
		t.Fatalf("NewRSSConnector failed: %v", err)
	}
	connector.fetchFeed = staticRSSFeed
	if err := connector.ValidateConnectorSetting(t.Context(), nil); err != nil {
		t.Fatalf("ValidateConnectorSetting failed: %v", err)
	}
}

// syncSingleRSSItem runs a full sync of a feed with one item. It returns the
// item's document, or the error from OpenSync.
func syncSingleRSSItem(t *testing.T, feed string) (SourceDocument, error) {
	t.Helper()
	connector, err := NewRSSConnector(map[string]any{"feed_url": "https://example.com/feed.xml"})
	if err != nil {
		t.Fatal(err)
	}
	connector.fetchFeed = func(context.Context, string) ([]byte, error) {
		return []byte(feed), nil
	}
	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
	if err != nil {
		return SourceDocument{}, err
	}
	batch, err := session.NextBatch(t.Context())
	if err != nil || len(batch.Documents) != 1 {
		t.Fatalf("NextBatch = %+v, %v, want one document", batch, err)
	}
	return batch.Documents[0], nil
}

// staticRSSFeed returns a fixed RSS feed for tests.
func staticRSSFeed(ctx context.Context, feedURL string) ([]byte, error) {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0">
  <channel>
    <title>Feed</title>
    <item>
      <guid>entry-old</guid>
      <title>Old title</title>
      <link>https://example.com/old</link>
      <pubDate>Thu, 01 Jan 2026 00:00:00 +0000</pubDate>
      <description><![CDATA[<p>Old body</p>]]></description>
    </item>
    <item>
      <guid>entry-new</guid>
      <title>New title</title>
      <link>https://example.com/new</link>
      <pubDate>Sat, 03 Jan 2026 00:00:00 +0000</pubDate>
      <description><![CDATA[<p>New body</p>]]></description>
      <category>news</category>
    </item>
    <item>
      <guid>entry-future</guid>
      <title>Future title</title>
      <link>https://example.com/future</link>
      <pubDate>Tue, 06 Jan 2026 00:00:00 +0000</pubDate>
      <description><![CDATA[<p>Future body</p>]]></description>
    </item>
  </channel>
</rss>`), nil
}

// expectedRSSSourceID returns Python-compatible RSS source ID.
func expectedRSSSourceID(value string) string {
	sum := md5.Sum([]byte(value))
	return "rss:" + hex.EncodeToString(sum[:])
}

// mustTime parses a test timestamp.
func mustTime(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatalf("parse time %q: %v", value, err)
	}
	return parsed
}

func TestRSSConnectorAtomHTMLContentAndSummary(t *testing.T) {
	const content = `<content type="html">&lt;p&gt;Post &amp;amp; details&lt;/p&gt;</content>`
	const media = `<media:content url="https://example.com/post.png" type="image/png"/>`
	const caption = `<media:content url="https://example.com/post.png"><media:title>Screenshot</media:title></media:content>`
	const summary = `<summary>Release notes</summary>`
	const extension = `<x:summary>Preview</x:summary>`
	tests := []struct {
		name, body, want string
	}{
		{"media after content", content + media, "Post & details"},
		{"media before content", media + content, "Post & details"},
		{"nested caption after content", content + caption, "Post & details"},
		{"caption before summary", caption + summary, "Release notes"},
		{"summary before extension", summary + extension, "Release notes"},
		{"extension only", extension, "Preview"},
		{"extension before content", `<x:content type="text">Noise</x:content>` + content, "Post & details"},
		{"extension after summary", summary + caption, "Release notes"},
		{"empty own content", caption + `<content/>` + summary, "Release notes"},
		{"alternate prefix", `<a:content xmlns:a="http://www.w3.org/2005/Atom">Main</a:content>` + caption, "Main"},
		{"content before summary", content + summary + media, "Post & details"},
		{"escaped content", `<content type="html">&lt;p&gt;Hello &amp;amp; welcome&lt;/p&gt;&lt;p&gt;Second&lt;/p&gt;</content>`, "Hello & welcome\n\nSecond"},
		{"escaped summary", `<summary type="html">&lt;p&gt;Summary &amp;amp; details&lt;/p&gt;</summary>`, "Summary & details"},
		{"CDATA content", `<content type="html"><![CDATA[<p>Hello &amp; welcome</p>]]></content>`, "Hello & welcome"},
		{"CDATA summary", `<summary type="html"><![CDATA[<p>Summary</p>]]></summary>`, "Summary"},
		{"text/html", `<content type="text/html">&lt;b&gt;Bold&lt;/b&gt;</content>`, "Bold"},
		{"script", `<content type="html">&lt;script&gt;hidden()&lt;/script&gt;&lt;p&gt;Visible&lt;/p&gt;</content>`, "Visible"},
		{"literal markup", `<content type="html">&lt;p&gt;Use &amp;lt;String&amp;gt;&lt;/p&gt;</content>`, "Use <String>"},
		{"numeric references", `<content type="html">&#x3C;p&#x3E;First&#x3C;/p&#x3E;<![CDATA[<p>Second</p>]]></content>`, "First\n\nSecond"},
		{"xhtml", `<content type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml"><p>Hello &amp; welcome</p></div></content>`, "Hello & welcome"},
		{"plain text", `<content type="text">Use &lt;token&gt; &amp; &amp;amp;</content>`, "Use <token> & &amp;"},
		{"default text", `<summary>Tom &amp; Jerry</summary>`, "Tom & Jerry"},
		{"empty content falls back", `<content type="html"/><summary type="html">&lt;p&gt;Fallback&lt;/p&gt;</summary>`, "Fallback"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			feed := `<feed xmlns="http://www.w3.org/2005/Atom" xmlns:media="http://search.yahoo.com/mrss/" xmlns:x="urn:example"><entry><id>entry</id><title>Title</title>` + tc.body + `</entry></feed>`
			doc, err := syncSingleRSSItem(t, feed)
			if err != nil {
				t.Fatalf("OpenSync failed: %v", err)
			}
			if want := "Title\n\n" + tc.want; string(doc.Blob) != want {
				t.Errorf("blob = %q, want %q", doc.Blob, want)
			}
			if doc.SourceID != expectedRSSSourceID("entry") {
				t.Errorf("source ID = %q, want %q", doc.SourceID, expectedRSSSourceID("entry"))
			}
		})
	}
}

func TestRSSConnectorAtomMediaKeepsBodyFingerprint(t *testing.T) {
	read := func(feed string) SourceDocument {
		t.Helper()
		doc, err := syncSingleRSSItem(t, feed)
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	const entry = `<id>post</id><title>Post</title><content>Full text</content>`
	const media = `<media:content xmlns:media="http://search.yahoo.com/mrss/" url="https://example.com/photo.jpg"/>`
	plain := read("<feed><entry>" + entry + "</entry></feed>")
	illustrated := read("<feed><entry>" + entry + media + "</entry></feed>")
	if plain.Fingerprint == "" || illustrated.Fingerprint != plain.Fingerprint {
		t.Fatalf("adding media changed the entry fingerprint from %q to %q", plain.Fingerprint, illustrated.Fingerprint)
	}
}
