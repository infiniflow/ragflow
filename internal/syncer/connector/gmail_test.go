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
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestGmailConnectorOpenSync verifies Gmail thread expansion and incremental query construction.
func TestGmailConnectorOpenSync(t *testing.T) {
	connector := newFixtureGmailConnector()
	start := mustTime(t, "2026-01-02T00:00:00Z")
	end := mustTime(t, "2026-01-03T00:00:00Z")

	session, err := connector.OpenSync(t.Context(), SyncRequest{WindowStart: &start, WindowEnd: end})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	if connector.lastQuery != "after:1767312001 before:1767398400" {
		t.Fatalf("query = %q", connector.lastQuery)
	}
	if len(batch.Documents) != 1 {
		t.Fatalf("documents len = %d, want 1", len(batch.Documents))
	}
	doc := batch.Documents[0]
	if doc.SourceID != "thread-1" {
		t.Fatalf("source id = %q", doc.SourceID)
	}
	if doc.SemanticIdentifier != "Hello_World" {
		t.Fatalf("semantic identifier = %q", doc.SemanticIdentifier)
	}
	blob := string(doc.Blob)
	if !strings.Contains(blob, "Body text") ||
		!strings.Contains(blob, "from: Alice Example <alice@example.com>") ||
		!strings.Contains(blob, "to: Bob <bob@example.com>") ||
		!strings.Contains(blob, "subject: Hello/World") {
		t.Fatalf("blob = %q", string(doc.Blob))
	}
	if !doc.UpdatedAt.Equal(mustTime(t, "2026-01-02T03:04:05Z")) {
		t.Fatalf("updated at = %s", doc.UpdatedAt)
	}
	if doc.Metadata["external_user_emails"].([]string)[0] != "admin@example.com" {
		t.Fatalf("external user metadata = %v", doc.Metadata["external_user_emails"])
	}
	if doc.Fingerprint == "" {
		t.Fatalf("fingerprint is empty")
	}
	if _, err = session.NextBatch(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("NextBatch EOF = %v", err)
	}
}

// TestGmailConnectorOpenSyncResumesWithinPage verifies Gmail checkpoint resumes inside a list page.
func TestGmailConnectorOpenSyncResumesWithinPage(t *testing.T) {
	connector := newFixtureGmailConnector()
	connector.GmailConnector.batchSize = 2
	connector.GmailConnector.listThreadPage = func(ctx context.Context, userEmail, query, pageToken string, pageSize int) (gmailThreadListPage, error) {
		return gmailThreadListPage{Threads: []struct {
			ID string `json:"id"`
		}{{ID: "thread-1"}, {ID: "thread-2"}, {ID: "thread-3"}}}, nil
	}
	connector.GmailConnector.getThread = func(ctx context.Context, userEmail, threadID string) (gmailThread, error) {
		return gmailTestThread(threadID, "Fri, 02 Jan 2026 03:04:05 +0000")
	}

	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	first, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("first NextBatch failed: %v", err)
	}
	if len(first.Documents) != 2 {
		t.Fatalf("first documents len = %d, want 2", len(first.Documents))
	}
	if first.Checkpoint == nil || first.Checkpoint.SourceID != "thread-2" {
		t.Fatalf("first checkpoint = %+v, want thread-2", first.Checkpoint)
	}

	resumed, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, Resume: first.Checkpoint})
	if err != nil {
		t.Fatalf("resume OpenSync failed: %v", err)
	}
	second, err := resumed.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("resume NextBatch failed: %v", err)
	}
	if len(second.Documents) != 1 || second.Documents[0].SourceID != "thread-3" {
		t.Fatalf("resume documents = %+v, want thread-3", second.Documents)
	}
	if second.Checkpoint == nil || second.Checkpoint.SourceID != "thread-3" {
		t.Fatalf("resume checkpoint = %+v, want thread-3", second.Checkpoint)
	}
}

func TestGmailConnectorOpenSyncResumeRejectsMissingCheckpoint(t *testing.T) {
	connector := newFixtureGmailConnector()

	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, Resume: &SyncCheckpoint{}})
	if session != nil || err == nil || !errors.Is(err, ErrSyncResumeInvalid) {
		t.Fatalf("resume OpenSync = session %v, err %v, want ErrSyncResumeInvalid", session, err)
	}
}

// TestGmailConnectorResumeRejectsMissingRemoteAnchor verifies a deleted list item invalidates the saved anchor.
func TestGmailConnectorResumeRejectsMissingRemoteAnchor(t *testing.T) {
	connector := newFixtureGmailConnector()
	connector.GmailConnector.batchSize = 2
	connector.GmailConnector.listThreadPage = func(ctx context.Context, userEmail, query, pageToken string, pageSize int) (gmailThreadListPage, error) {
		return gmailThreadListPage{Threads: []struct {
			ID string `json:"id"`
		}{{ID: "thread-1"}, {ID: "thread-2"}, {ID: "thread-3"}}}, nil
	}
	connector.GmailConnector.getThread = func(ctx context.Context, userEmail, threadID string) (gmailThread, error) {
		return gmailTestThreadWithSubject(threadID, threadID, "Fri, 02 Jan 2026 03:04:05 +0000")
	}
	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	first, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("first NextBatch failed: %v", err)
	}
	if first.Checkpoint == nil || first.Checkpoint.SourceID != "thread-2" {
		t.Fatalf("first checkpoint = %+v, want thread-2", first.Checkpoint)
	}

	resumeListCalls := 0
	connector.GmailConnector.listThreadPage = func(ctx context.Context, userEmail, query, pageToken string, pageSize int) (gmailThreadListPage, error) {
		resumeListCalls++
		if pageToken != "" {
			t.Fatalf("resume used unexpected pageToken=%q", pageToken)
		}
		return gmailThreadListPage{Threads: []struct {
			ID string `json:"id"`
		}{{ID: "thread-1"}, {ID: "thread-3"}}}, nil
	}
	resumed, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true, Resume: first.Checkpoint})
	if err != nil {
		t.Fatalf("resume OpenSync failed: %v", err)
	}
	_, err = resumed.NextBatch(context.Background())
	if err == nil || !errors.Is(err, ErrSyncResumeInvalid) {
		t.Fatalf("resume NextBatch err = %v, want ErrSyncResumeInvalid", err)
	}
	if resumeListCalls == 0 {
		t.Fatalf("resume should have listed the current remote page")
	}
}

// TestGmailFingerprintStable verifies Gmail fingerprints are stable and content-sensitive.
func TestGmailFingerprintStable(t *testing.T) {
	thread := gmailThread{
		ID: "thread-1",
		Messages: []gmailMessage{{
			ID: "msg-1",
			Payload: gmailPart{
				Headers: []gmailHeader{
					{Name: "From", Value: "Alice Example <alice@example.com>"},
					{Name: "To", Value: "Bob <bob@example.com>"},
					{Name: "Cc", Value: "Carol <carol@example.com>"},
					{Name: "Subject", Value: "Hello"},
					{Name: "Date", Value: "Fri, 02 Jan 2026 03:04:05 +0000"},
				},
				Parts: []gmailPart{{
					MimeType: "text/plain",
					Body:     gmailBody{Data: base64.RawURLEncoding.EncodeToString([]byte("Body text"))},
				}},
			},
		}},
	}
	doc1, ok := thread.toSourceDocument("admin@example.com")
	if !ok {
		t.Fatalf("thread did not produce document")
	}
	doc2, ok := thread.toSourceDocument("admin@example.com")
	if !ok {
		t.Fatalf("thread did not produce second document")
	}
	if doc1.Fingerprint == "" || doc1.Fingerprint != doc2.Fingerprint {
		t.Fatalf("fingerprint unstable: %q %q", doc1.Fingerprint, doc2.Fingerprint)
	}
	if doc1.Fingerprint != contentFingerprint(doc1.Blob) {
		t.Fatalf("fingerprint = %q, want content fingerprint", doc1.Fingerprint)
	}

	changed := thread
	changed.Messages = append([]gmailMessage(nil), thread.Messages...)
	changed.Messages[0].Payload.Headers = append([]gmailHeader(nil), thread.Messages[0].Payload.Headers...)
	changed.Messages[0].Payload.Headers[3].Value = "Hello v2"
	doc3, ok := changed.toSourceDocument("admin@example.com")
	if !ok {
		t.Fatalf("changed thread did not produce document")
	}
	if doc3.Fingerprint == doc1.Fingerprint {
		t.Fatalf("fingerprint did not change after subject update")
	}
}

// TestGmailOwnersMetadataSorted verifies owner metadata is deterministic.
func TestGmailOwnersMetadataSorted(t *testing.T) {
	owners := gmailOwnersMetadata(map[string]string{
		"carol@example.com": "Carol Example",
		"alice@example.com": "Alice Example",
	})
	if len(owners) != 2 {
		t.Fatalf("owners len = %d, want 2", len(owners))
	}
	if owners[0]["email"] != "alice@example.com" || owners[1]["email"] != "carol@example.com" {
		t.Fatalf("owners not sorted: %+v", owners)
	}
}

// TestGmailConnectorOpenPrune verifies Gmail prune emits thread IDs only.
func TestGmailConnectorOpenPrune(t *testing.T) {
	connector := newFixtureGmailConnector()
	session, err := connector.OpenPrune(t.Context(), PruneRequest{})
	if err != nil {
		t.Fatalf("OpenPrune failed: %v", err)
	}
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	if len(batch.Documents) != 1 || batch.Documents[0].SourceID != "thread-1" {
		t.Fatalf("unexpected prune batch: %+v", batch.Documents)
	}
}

// TestGmailConnectorClientForUserCachesByMailbox verifies clients are reused per user.
func TestGmailConnectorClientForUserCachesByMailbox(t *testing.T) {
	connector := &GmailConnector{}
	calls := map[string]int{}
	connector.httpClientForUser = func(ctx context.Context, userEmail string) (*http.Client, error) {
		calls[userEmail]++
		return &http.Client{}, nil
	}

	first, err := connector.clientForUser(t.Context(), "a@example.com")
	if err != nil {
		t.Fatalf("first client: %v", err)
	}
	second, err := connector.clientForUser(t.Context(), "a@example.com")
	if err != nil {
		t.Fatalf("second client: %v", err)
	}
	other, err := connector.clientForUser(t.Context(), "b@example.com")
	if err != nil {
		t.Fatalf("other client: %v", err)
	}
	if first != second {
		t.Fatalf("same mailbox did not reuse client")
	}
	if first == other {
		t.Fatalf("different mailboxes shared client")
	}
	if calls["a@example.com"] != 1 || calls["b@example.com"] != 1 {
		t.Fatalf("client creation calls = %+v", calls)
	}
}

type fixtureGmailConnector struct {
	*GmailConnector
	lastQuery string
}

func newFixtureGmailConnector() *fixtureGmailConnector {
	base, _ := NewGmailConnector(map[string]any{
		"batch_size": 1,
		"credentials": map[string]any{
			"google_primary_admin": "admin@example.com",
			"google_tokens":        `{"client_id":"client","client_secret":"secret","refresh_token":"refresh"}`,
		},
	})
	connector := &fixtureGmailConnector{GmailConnector: base}
	base.listUsers = func(ctx context.Context) ([]string, error) {
		return []string{"admin@example.com"}, nil
	}
	base.listThreadPage = func(ctx context.Context, userEmail, query, pageToken string, pageSize int) (gmailThreadListPage, error) {
		connector.lastQuery = query
		return gmailThreadListPage{Threads: []struct {
			ID string `json:"id"`
		}{{ID: "thread-1"}}}, nil
	}
	base.getThread = func(ctx context.Context, userEmail, threadID string) (gmailThread, error) {
		return gmailTestThread(threadID, "Fri, 02 Jan 2026 03:04:05 +0000")
	}
	return connector
}

func gmailTestThread(threadID, date string) (gmailThread, error) {
	return gmailTestThreadWithSubject(threadID, "Hello/World", date)
}

func gmailTestThreadWithSubject(threadID, subject, date string) (gmailThread, error) {
	return gmailThread{
		ID: threadID,
		Messages: []gmailMessage{{
			ID: "msg-1",
			Payload: gmailPart{
				Headers: []gmailHeader{
					{Name: "From", Value: "Alice Example <alice@example.com>"},
					{Name: "To", Value: "Bob <bob@example.com>"},
					{Name: "Subject", Value: subject},
					{Name: "Date", Value: date},
				},
				Parts: []gmailPart{{
					MimeType: "text/plain",
					Body:     gmailBody{Data: base64.RawURLEncoding.EncodeToString([]byte("Body text"))},
				}},
			},
		}},
	}, nil
}

// TestGmailTimeRangeQuery verifies Python-compatible after and before seconds.
func TestGmailTimeRangeQuery(t *testing.T) {
	start := time.Unix(100, 0).UTC()
	end := time.Unix(200, 0).UTC()
	if got := gmailTimeRangeQuery(&start, end); got != "after:101 before:200" {
		t.Fatalf("query = %q", got)
	}
}

// Exercise the HTTP path: the regular fixtures bypass loadThread and therefore
// cannot catch fields projections that remove body data before decoding.
func TestGmailSyncRequestsCompleteMimePayload(t *testing.T) {
	for _, nested := range []bool{false, true} {
		t.Run(fmt.Sprintf("nested=%t", nested), func(t *testing.T) {
			c, err := NewGmailConnector(map[string]any{"batch_size": 1})
			if err != nil {
				t.Fatal(err)
			}
			c.listUsers = func(context.Context) ([]string, error) { return []string{"reader@example.com"}, nil }
			c.httpClientForUser = func(context.Context, string) (*http.Client, error) {
				return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					var result any
					if strings.HasSuffix(req.URL.Path, "/threads") {
						result = map[string]any{"threads": []map[string]string{{"id": "thread-1"}}}
					} else {
						payload := map[string]any{"mimeType": "text/plain", "headers": []map[string]string{{"name": "Subject", "value": "Body projection regression"}}, "body": map[string]string{"data": base64.RawURLEncoding.EncodeToString([]byte("invoice amount 125"))}}
						if nested {
							payload = map[string]any{"mimeType": "multipart/mixed", "headers": payload["headers"], "parts": []any{map[string]any{"mimeType": "multipart/alternative", "parts": []any{payload}}}}
						}
						fields := req.URL.Query().Get("fields")
						// Model Google's documented partial-response behavior for
						// the old narrow projection versus a complete payload.
						switch fields {
						case "id,messages(id,labelIds,payload(headers,parts(body(data),mimeType)))":
							delete(payload, "body")
							delete(payload, "mimeType")
							if nested {
								payload["parts"] = []any{map[string]string{"mimeType": "multipart/alternative"}}
							}
						case "", "id,messages(id,labelIds,payload)":
						default:
							t.Fatalf("fixture does not model fields %q", fields)
						}
						result = map[string]any{"id": "thread-1", "messages": []any{map[string]any{"id": "message-1", "payload": payload}}}
					}
					data, err := json.Marshal(result)
					if err != nil {
						return nil, err
					}
					return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(data))}, nil
				})}, nil
			}
			doc := syncSingleGmailDocument(t, c)
			if !strings.Contains(string(doc.Blob), "invoice amount 125") {
				t.Fatalf("mail body missing from synced document: %+v", doc)
			}
		})
	}
}

func TestGmailThreadHTMLFallback(t *testing.T) {
	part := func(mimeType, text string) map[string]any {
		return map[string]any{
			"mimeType": mimeType,
			"body":     map[string]string{"data": base64.RawURLEncoding.EncodeToString([]byte(text))},
		}
	}
	html := part("text/html", "<style>p{color:red}</style><p>Tea &amp; coffee</p><script>unused()</script>")
	plain := part("text/plain", "Plain version\n")
	attachment := part("text/plain", "Attached file")
	attachment["filename"] = "notes.txt"
	htmlAttachment := part("text/html", "<p>Attached page</p>")
	htmlAttachment["headers"] = []gmailHeader{{Name: "Content-Disposition", Value: "attachment"}}

	for _, tc := range []struct {
		name    string
		payload map[string]any
		want    string
	}{
		{"root HTML", html, "Tea & coffee\n"},
		{"nested HTML and attachment", map[string]any{"mimeType": "multipart/mixed", "parts": []any{
			map[string]any{"mimeType": "multipart/related", "parts": []any{html}}, attachment,
		}}, "Tea & coffee\n"},
		{"prefer plain", map[string]any{"mimeType": "multipart/alternative", "parts": []any{html, plain}}, "Plain version\n"},
		{"empty plain", map[string]any{"mimeType": "multipart/alternative", "parts": []any{part("text/plain", " \r\n"), html}}, "Tea & coffee\n"},
		{"HTML attachment only", map[string]any{"mimeType": "multipart/mixed", "parts": []any{htmlAttachment}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(tc.payload)
			if err != nil {
				t.Fatal(err)
			}
			var msg gmailMessage
			if err := json.Unmarshal(data, &msg.Payload); err != nil {
				t.Fatal(err)
			}
			msg.Payload.Headers = append(msg.Payload.Headers, gmailHeader{Name: "Subject", Value: "Menu"})
			thread := gmailThread{ID: "thread-1", Messages: []gmailMessage{msg}}
			doc, ok := thread.toSourceDocument("reader@example.com")
			if !ok || string(doc.Blob) != tc.want+"subject: Menu\n" {
				t.Fatalf("synced body and headers = %q, want %q", doc.Blob, tc.want+"subject: Menu\n")
			}
		})
	}
}

func TestGmailSyncMixedBodyParts(t *testing.T) {
	text := func(kind, value string) gmailPart {
		return gmailPart{MimeType: kind, Body: gmailBody{Data: base64.RawURLEncoding.EncodeToString([]byte(value))}}
	}
	group := func(kind string, parts ...gmailPart) gmailPart {
		return gmailPart{MimeType: kind, Parts: parts}
	}
	first := text("text/plain", "Order 42")
	detail := text("text/html", "<p>Gate A &amp; B</p>")
	alternative := group("multipart/alternative", first, text("text/html", "<b>Duplicate</b>"))
	related := group("multipart/related", detail, gmailPart{MimeType: "image/png"})
	fallback := group("multipart/alternative", text("text/plain", " \r\n"), detail)
	attachment := group("multipart/mixed", text("text/plain", "Attachment contents"))
	attachment.Headers = []gmailHeader{{Name: "Content-Disposition", Value: "attachment"}}

	for _, tc := range []struct {
		name    string
		payload gmailPart
		want    string
	}{
		{"plain then HTML", group("multipart/mixed", first, detail), "Order 42\nGate A & B\n"},
		{"HTML then plain", group("multipart/mixed", related, text("text/plain", "Footer")), "Gate A & B\nFooter\n"},
		{"separate alternatives", group("multipart/mixed", alternative, fallback), "Order 42\nGate A & B\n"},
		{"nested mixed", group("Multipart/Mixed", first, group("multipart/mixed", attachment, related)), "Order 42\nGate A & B\n"},
		{"plain siblings", group("multipart/mixed", first, text("text/plain", "Footer\n")), "Order 42\nFooter\n"},
		{"existing line boundary", group("multipart/mixed", text("text/plain", "Order 42\r\n"), detail), "Order 42\r\nGate A & B\n"},
		{"independent HTML parts", group("multipart/mixed", detail, text("text/html", "<p>Footer</p>")), "Gate A & B\nFooter\n"},
		{"plain alternative", group("multipart/alternative", related, text("text/plain", "Preferred\n")), "Preferred\n"},
		{"blank separator", group("multipart/mixed", first, text("text/plain", " \r\n"), attachment), "Order 42 \r\n"},
		{"blank in nested group", group("multipart/mixed", group("multipart/mixed", text("text/plain", "\n"), first)), "\nOrder 42"},
		{"blank and HTML", group("multipart/mixed", text("text/plain", " \r\n"), detail), "Gate A & B\n"},
		{"plain with attachment", group("multipart/mixed", first, attachment), "Order 42"},
		{"attachment subtree", group("multipart/mixed", attachment, detail), "Gate A & B\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			connector := newFixtureGmailConnector()
			connector.getThread = func(ctx context.Context, userEmail, threadID string) (gmailThread, error) {
				payload := tc.payload
				payload.Headers = []gmailHeader{{Name: "Subject", Value: "Dispatch"}}
				return gmailThread{ID: threadID, Messages: []gmailMessage{{Payload: payload}}}, nil
			}
			doc := syncSingleGmailDocument(t, connector)
			if got, want := string(doc.Blob), tc.want+"subject: Dispatch\n"; got != want {
				t.Fatalf("synced text = %q, want %q", got, want)
			}
			if doc.SourceID != "thread-1" || doc.SizeBytes != int64(len(doc.Blob)) || doc.Fingerprint != contentFingerprint(doc.Blob) {
				t.Fatalf("unexpected thread metadata: %+v", doc)
			}
		})
	}
}

func syncSingleGmailDocument(t *testing.T, connector Connector) SourceDocument {
	t.Helper()
	ctx := t.Context()
	session, err := connector.OpenSync(ctx, SyncRequest{FromBeginning: true})
	if err != nil {
		t.Fatalf("OpenSync failed: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	batch, err := session.NextBatch(ctx)
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	if len(batch.Documents) != 1 {
		t.Fatalf("NextBatch returned %d documents, want 1", len(batch.Documents))
	}
	return batch.Documents[0]
}

func TestIsGoogleRateLimitedRecognizesEveryRateLimitReason(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"too many requests", googleHTTPError{status: http.StatusTooManyRequests}, true},
		{"rate limit exceeded", googleHTTPError{status: http.StatusForbidden, body: `{"error":{"errors":[{"reason":"rateLimitExceeded"}]}}`}, true},
		{"daily limit exceeded", googleHTTPError{status: http.StatusForbidden, body: `{"error":{"errors":[{"reason":"dailyLimitExceeded"}],"code":403}}`}, true},
		{"sharing rate limit exceeded", googleHTTPError{status: http.StatusForbidden, body: `{"error":{"errors":[{"reason":"sharingRateLimitExceeded"}]}}`}, true},
		{"resource exhausted status", googleHTTPError{status: http.StatusForbidden, body: `{"error":{"status":"RESOURCE_EXHAUSTED"}}`}, true},
		{"permission denied", googleHTTPError{status: http.StatusForbidden, body: `{"error":{"errors":[{"reason":"forbidden"}]}}`}, false},
		{"not found", googleHTTPError{status: http.StatusNotFound, body: `{"error":{"errors":[{"reason":"notFound"}]}}`}, false},
		{"not a google error", errors.New("boom"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isGoogleRateLimited(tc.err); got != tc.want {
				t.Fatalf("isGoogleRateLimited = %v, want %v", got, tc.want)
			}
			if tc.want && isGooglePermissionDeniedOrNotFound(tc.err) {
				t.Fatalf("a rate-limited error must not be treated as permission denied")
			}
		})
	}
}
