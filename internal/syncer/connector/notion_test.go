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
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNotionConnectorOpenSyncReadsRootPageChildrenAndAttachment(t *testing.T) {
	connector := newTestNotionConnector(t)
	connector.rootPageID = "page-1"
	connector.fetchPage = func(ctx context.Context, pageID string) (notionPage, error) {
		if pageID == "page-1" {
			return notionTestPage("page-1", "Root", "2026-01-03T00:00:00Z"), nil
		}
		if pageID == "child-1" {
			return notionTestPage("child-1", "Child", "2026-01-04T00:00:00Z"), nil
		}
		return notionPage{}, errors.New("unexpected page")
	}
	connector.fetchChildBlocks = func(ctx context.Context, blockID, cursor string) (notionBlockPage, error) {
		t.Helper()
		switch blockID {
		case "page-1":
			return notionBlockPage{Results: []notionBlock{
				notionTestTextBlock("block-1", "paragraph", "Hello"),
				notionTestFileBlock("file-1", "report.pdf", "https://files.example/report.pdf"),
				notionTestChildPageBlock("child-1"),
			}}, nil
		case "child-1":
			return notionBlockPage{Results: []notionBlock{notionTestTextBlock("block-2", "to_do", "Done", map[string]any{"checked": true})}}, nil
		default:
			return notionBlockPage{}, nil
		}
	}
	connector.downloadFile = func(ctx context.Context, rawURL string) ([]byte, error) {
		return []byte("pdf-body"), nil
	}

	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
	if err != nil {
		t.Fatalf("OpenSync: %v", err)
	}
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch: %v", err)
	}
	if len(batch.Documents) != 3 {
		t.Fatalf("documents len = %d, want 3", len(batch.Documents))
	}
	if batch.Documents[0].SourceID != "page-1" || string(batch.Documents[0].Blob) != "\nHello\n\nFile: Root / report_file-1.pdf" {
		t.Fatalf("root doc = %+v body=%q", batch.Documents[0], batch.Documents[0].Blob)
	}
	if batch.Documents[1].SourceID != "file-1" || batch.Documents[1].Extension != ".pdf" || string(batch.Documents[1].Blob) != "pdf-body" {
		t.Fatalf("attachment doc = %+v body=%q", batch.Documents[1], batch.Documents[1].Blob)
	}
	if batch.Documents[2].SourceID != "child-1" || string(batch.Documents[2].Blob) != "\n[x] Done" {
		t.Fatalf("child doc = %+v body=%q", batch.Documents[2], batch.Documents[2].Blob)
	}
}

func TestNotionConnectorOpenSyncDefersTraversalUntilNextBatch(t *testing.T) {
	connector := newTestNotionConnector(t)
	connector.rootPageID = "page-1"
	var childBlockCalls int
	var downloadCalls int
	connector.fetchPage = func(ctx context.Context, pageID string) (notionPage, error) {
		return notionTestPage(pageID, "Root", "2026-01-03T00:00:00Z"), nil
	}
	connector.fetchChildBlocks = func(ctx context.Context, blockID, cursor string) (notionBlockPage, error) {
		childBlockCalls++
		return notionBlockPage{Results: []notionBlock{notionTestFileBlock("file-1", "report.pdf", "https://files.example/report.pdf")}}, nil
	}
	connector.downloadFile = func(ctx context.Context, rawURL string) ([]byte, error) {
		downloadCalls++
		return []byte("pdf-body"), nil
	}

	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
	if err != nil {
		t.Fatalf("OpenSync: %v", err)
	}
	if childBlockCalls != 0 || downloadCalls != 0 {
		t.Fatalf("OpenSync traversed content: childBlockCalls=%d downloadCalls=%d", childBlockCalls, downloadCalls)
	}
	if _, err := session.NextBatch(context.Background()); err != nil {
		t.Fatalf("NextBatch: %v", err)
	}
	if childBlockCalls == 0 || downloadCalls == 0 {
		t.Fatalf("NextBatch did not traverse content: childBlockCalls=%d downloadCalls=%d", childBlockCalls, downloadCalls)
	}
}

func TestNotionConnectorOpenSyncUsesIncrementalWindowAndResume(t *testing.T) {
	connector := newTestNotionConnector(t)
	connector.searchPages = func(ctx context.Context, request notionSearchRequest) (notionSearchResponse, error) {
		return notionSearchResponse{Results: []notionPage{
			notionTestPage("old", "Old", "2026-01-01T00:00:00Z"),
			notionTestPage("new", "New", "2026-01-03T00:00:00Z"),
		}}, nil
	}
	connector.fetchChildBlocks = func(ctx context.Context, blockID, cursor string) (notionBlockPage, error) {
		return notionBlockPage{Results: []notionBlock{notionTestTextBlock(blockID+"-block", "paragraph", blockID+" body")}}, nil
	}
	start := mustTime(t, "2026-01-02T00:00:00Z")
	session, err := connector.OpenSync(t.Context(), SyncRequest{
		WindowStart: &start,
		WindowEnd:   mustTime(t, "2026-01-04T00:00:00Z"),
	})
	if err != nil {
		t.Fatalf("OpenSync: %v", err)
	}
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch: %v", err)
	}
	if len(batch.Documents) != 1 || batch.Documents[0].SourceID != "new" {
		t.Fatalf("documents = %+v", batch.Documents)
	}

	resumed, err := connector.OpenSync(t.Context(), SyncRequest{
		WindowStart: &start,
		WindowEnd:   mustTime(t, "2026-01-04T00:00:00Z"),
		Resume:      batch.Checkpoint,
	})
	if err != nil {
		t.Fatalf("resume OpenSync: %v", err)
	}
	if _, err = resumed.NextBatch(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("resumed NextBatch = %v, want EOF", err)
	}
}

func TestNotionConnectorIncrementalRootSkipsOutOfWindowAttachments(t *testing.T) {
	const oldURL = "https://files.example/old.pdf"
	const nestedOldURL = "https://files.example/old-nested.pdf"
	const currentURL = "https://files.example/current.pdf"
	oldUnavailable := errors.New("old attachment unavailable")
	currentUnavailable := errors.New("current attachment unavailable")

	for _, tc := range []struct {
		name        string
		downloadErr error
	}{
		{name: "syncs the updated child"},
		{name: "reports an updated child attachment failure", downloadErr: currentUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			connector := newTestNotionConnector(t)
			connector.rootPageID = "root"
			connector.fetchPage = func(_ context.Context, pageID string) (notionPage, error) {
				switch pageID {
				case "root":
					return notionTestPage("root", "Root", "2026-01-01T00:00:00Z"), nil
				case "child":
					return notionTestPage("child", "Child", "2026-01-03T00:00:00Z"), nil
				default:
					t.Fatalf("unexpected page %q", pageID)
					return notionPage{}, nil
				}
			}
			connector.fetchChildBlocks = func(_ context.Context, blockID, _ string) (notionBlockPage, error) {
				switch blockID {
				case "root":
					nested := notionTestTextBlock("nested", "toggle", "More")
					nested.HasChildren = true
					return notionBlockPage{Results: []notionBlock{
						notionTestFileBlock("old-file", "old.pdf", oldURL), nested,
					}}, nil
				case "nested":
					return notionBlockPage{Results: []notionBlock{
						notionTestFileBlock("old-nested-file", "old-nested.pdf", nestedOldURL),
						notionTestChildPageBlock("child"),
					}}, nil
				case "child":
					return notionBlockPage{Results: []notionBlock{
						notionTestTextBlock("text", "paragraph", "Updated content"),
						notionTestFileBlock("current-file", "current.pdf", currentURL),
					}}, nil
				default:
					t.Fatalf("unexpected block %q", blockID)
					return notionBlockPage{}, nil
				}
			}
			var downloads []string
			connector.downloadFile = func(_ context.Context, rawURL string) ([]byte, error) {
				downloads = append(downloads, rawURL)
				if rawURL != currentURL {
					return nil, oldUnavailable
				}
				return []byte("updated attachment"), tc.downloadErr
			}

			start := mustTime(t, "2026-01-02T00:00:00Z")
			session, err := connector.OpenSync(t.Context(), SyncRequest{
				WindowStart: &start,
				WindowEnd:   mustTime(t, "2026-01-04T00:00:00Z"),
			})
			if err != nil {
				t.Fatalf("OpenSync: %v", err)
			}
			batch, err := session.NextBatch(t.Context())
			if !errors.Is(err, tc.downloadErr) {
				t.Fatalf("NextBatch: %v, want %v (downloads: %v)", err, tc.downloadErr, downloads)
			}
			if len(downloads) != 1 || downloads[0] != currentURL {
				t.Fatalf("downloads = %v, want only %s", downloads, currentURL)
			}
			if tc.downloadErr != nil {
				return
			}
			docs := batch.Documents
			if len(docs) != 2 || docs[0].SourceID != "child" || !strings.Contains(string(docs[0].Blob), "Updated content") ||
				docs[1].SourceID != "current-file" || string(docs[1].Blob) != "updated attachment" {
				t.Fatalf("documents = %+v, want the updated child and its attachment", docs)
			}
		})
	}
}

func TestNotionConnectorResumeMissingCheckpointFails(t *testing.T) {
	connector := newTestNotionConnector(t)
	connector.searchPages = func(ctx context.Context, request notionSearchRequest) (notionSearchResponse, error) {
		return notionSearchResponse{Results: []notionPage{notionTestPage("a", "A", "2026-01-03T00:00:00Z")}}, nil
	}
	connector.fetchChildBlocks = func(ctx context.Context, blockID, cursor string) (notionBlockPage, error) {
		return notionBlockPage{Results: []notionBlock{notionTestTextBlock(blockID+"-block", "paragraph", blockID+" body")}}, nil
	}
	start := mustTime(t, "2026-01-02T00:00:00Z")
	session, err := connector.OpenSync(t.Context(), SyncRequest{
		WindowStart: &start,
		WindowEnd:   mustTime(t, "2026-01-04T00:00:00Z"),
		Resume:      &SyncCheckpoint{SourceID: "missing"},
	})
	if err != nil {
		t.Fatalf("OpenSync: %v", err)
	}
	if _, err = session.NextBatch(context.Background()); err == nil || !errors.Is(err, ErrSyncResumeInvalid) {
		t.Fatalf("NextBatch = %v, want ErrSyncResumeInvalid", err)
	}
}

func TestNotionConnectorIncrementalSearchContinuesPastTooNewPages(t *testing.T) {
	connector := newTestNotionConnector(t)
	connector.searchPages = func(ctx context.Context, request notionSearchRequest) (notionSearchResponse, error) {
		if request.PageSize == 1 {
			return notionSearchResponse{}, nil
		}
		switch request.StartCursor {
		case "":
			return notionSearchResponse{
				Results:    []notionPage{notionTestPage("future", "Future", "2026-01-05T00:00:00Z")},
				NextCursor: "cursor-2",
				HasMore:    true,
			}, nil
		case "cursor-2":
			return notionSearchResponse{Results: []notionPage{notionTestPage("in-window", "Current", "2026-01-03T00:00:00Z")}}, nil
		default:
			return notionSearchResponse{}, nil
		}
	}
	connector.fetchChildBlocks = func(ctx context.Context, blockID, cursor string) (notionBlockPage, error) {
		return notionBlockPage{Results: []notionBlock{notionTestTextBlock(blockID+"-block", "paragraph", blockID+" body")}}, nil
	}
	start := mustTime(t, "2026-01-02T00:00:00Z")
	session, err := connector.OpenSync(t.Context(), SyncRequest{
		WindowStart: &start,
		WindowEnd:   mustTime(t, "2026-01-04T00:00:00Z"),
	})
	if err != nil {
		t.Fatalf("OpenSync: %v", err)
	}
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch: %v", err)
	}
	if len(batch.Documents) != 1 || batch.Documents[0].SourceID != "in-window" {
		t.Fatalf("documents = %+v", batch.Documents)
	}
}

func TestNotionConnectorIncrementalSyncKeepsPagesEditedInWindowStartMinute(t *testing.T) {
	// Notion rounds last_edited_time down to the minute, so pages edited after
	// the previous sync started at 10:05:30, within that minute, report 10:05:00.
	connector := newTestNotionConnector(t)
	connector.searchPages = func(ctx context.Context, request notionSearchRequest) (notionSearchResponse, error) {
		switch request.StartCursor {
		case "":
			return notionSearchResponse{
				Results:    []notionPage{notionTestPage("edited", "Edited", "2026-01-02T10:05:00.000Z")},
				NextCursor: "cursor-2",
				HasMore:    true,
			}, nil
		case "cursor-2":
			return notionSearchResponse{Results: []notionPage{
				notionTestPage("edited-too", "Edited too", "2026-01-02T10:05:00.000Z"),
				notionTestPage("old", "Old", "2026-01-02T10:04:00.000Z"),
			}}, nil
		default:
			return notionSearchResponse{}, nil
		}
	}
	connector.fetchChildBlocks = func(ctx context.Context, blockID, cursor string) (notionBlockPage, error) {
		return notionBlockPage{Results: []notionBlock{notionTestTextBlock(blockID+"-block", "paragraph", blockID+" body")}}, nil
	}
	start := mustTime(t, "2026-01-02T10:05:30Z")
	session, err := connector.OpenSync(t.Context(), SyncRequest{
		WindowStart: &start,
		WindowEnd:   mustTime(t, "2026-01-02T11:00:00Z"),
	})
	if err != nil {
		t.Fatalf("OpenSync: %v", err)
	}
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch: %v", err)
	}
	if len(batch.Documents) != 2 || batch.Documents[0].SourceID != "edited" || batch.Documents[1].SourceID != "edited-too" {
		t.Fatalf("documents = %+v", batch.Documents)
	}
}

func TestNotionConnectorPageFingerprintChangesWithSameMinuteEdit(t *testing.T) {
	title, body := "Page", "first draft"
	connector := newTestNotionConnector(t)
	connector.searchPages = func(ctx context.Context, request notionSearchRequest) (notionSearchResponse, error) {
		return notionSearchResponse{Results: []notionPage{notionTestPage("page-1", title, "2026-01-02T10:05:00.000Z")}}, nil
	}
	connector.fetchChildBlocks = func(ctx context.Context, blockID, cursor string) (notionBlockPage, error) {
		return notionBlockPage{Results: []notionBlock{notionTestTextBlock("block-1", "paragraph", body)}}, nil
	}
	fingerprint := func() string {
		t.Helper()
		session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
		if err != nil {
			t.Fatalf("OpenSync: %v", err)
		}
		batch, err := session.NextBatch(context.Background())
		if err != nil || len(batch.Documents) != 1 {
			t.Fatalf("NextBatch = %+v, %v", batch.Documents, err)
		}
		return batch.Documents[0].Fingerprint
	}

	first := fingerprint()
	if again := fingerprint(); again != first {
		t.Fatalf("fingerprint changed without an edit: %s, then %s", first, again)
	}
	body = "second draft"
	edited := fingerprint()
	if edited == first {
		t.Fatalf("fingerprint unchanged after an edit in the same minute: %s", edited)
	}
	// The page text holds only the blocks, so a rename shows up through the title.
	title = "Renamed page"
	if renamed := fingerprint(); renamed == edited {
		t.Fatalf("fingerprint unchanged after a rename in the same minute: %s", renamed)
	}
}

func TestNotionConnectorFileRejectsOversizedBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "12345")
	}))
	defer server.Close()

	withConnectorLoopbackTestHook(t)
	connector := newTestNotionConnector(t)
	connector.fileMaxBytes = 4
	_, err := connector.file(t.Context(), server.URL)
	if !errors.Is(err, errDownloadOverCap) {
		t.Fatalf("file err = %v, want errDownloadOverCap", err)
	}
}

func TestNotionConnectorSyncSkipsOversizedAttachment(t *testing.T) {
	withConnectorLoopbackTestHook(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/streamed.mp4":
			w.(http.Flusher).Flush() // no Content-Length
			_, _ = io.WriteString(w, "12345")
		case "/large.mp4":
			_, _ = io.WriteString(w, "12345")
		default:
			_, _ = io.WriteString(w, "1234")
		}
	}))
	defer server.Close()

	connector := newTestNotionConnector(t)
	connector.fileMaxBytes = 4
	connector.rootPageID = "page-1"
	connector.fetchPage = func(_ context.Context, pageID string) (notionPage, error) {
		return notionTestPage(pageID, pageID, "2026-01-03T00:00:00Z"), nil
	}
	connector.fetchChildBlocks = func(_ context.Context, blockID, _ string) (notionBlockPage, error) {
		if blockID != "page-1" {
			return notionBlockPage{Results: []notionBlock{notionTestTextBlock("block-2", "paragraph", "Later page")}}, nil
		}
		return notionBlockPage{Results: []notionBlock{
			notionTestFileBlock("large", "large.mp4", server.URL+"/large.mp4"),
			notionTestFileBlock("streamed", "streamed.mp4", server.URL+"/streamed.mp4"),
			notionTestFileBlock("at-limit", "small.pdf", server.URL+"/small.pdf"),
			notionTestTextBlock("block-1", "paragraph", "Kept text"),
			notionTestChildPageBlock("child-1"),
		}}, nil
	}
	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
	if err != nil {
		t.Fatalf("OpenSync: %v", err)
	}
	batch, err := session.NextBatch(t.Context())
	if err != nil {
		t.Fatalf("NextBatch: %v", err)
	}
	var got []string
	for _, document := range batch.Documents {
		got = append(got, document.SourceID)
	}
	if strings.Join(got, ",") != "page-1,at-limit,child-1" {
		t.Fatalf("documents = %v, want page-1, at-limit and child-1", got)
	}
	if !strings.Contains(string(batch.Documents[0].Blob), "Kept text") {
		t.Fatalf("page body = %q, want the text after the skipped files", batch.Documents[0].Blob)
	}
}

func TestNotionConnectorFileRejectsPrivateURL(t *testing.T) {
	previous := connectorAllowLoopbackForTest
	connectorAllowLoopbackForTest = false
	t.Cleanup(func() { connectorAllowLoopbackForTest = previous })

	requests := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- struct{}{}
		_, _ = io.WriteString(w, "internal response")
	}))
	defer server.Close()

	connector := newTestNotionConnector(t)
	_, err := connector.file(t.Context(), server.URL)
	if err == nil {
		t.Fatal("file accepted a private URL, want SSRF rejection")
	}
	select {
	case <-requests:
		t.Fatal("private URL received a request, want none")
	default:
	}
}

func TestNotionConnectorFileRejectsPrivateRedirect(t *testing.T) {
	withConnectorLoopbackTestHook(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer server.Close()

	connector := newTestNotionConnector(t)
	if _, err := connector.file(t.Context(), server.URL); err == nil {
		t.Fatal("file followed a redirect to a private metadata address, want SSRF rejection")
	}
}

func TestNotionConnectorOpenPruneReturnsPageAndAttachmentIDs(t *testing.T) {
	connector := newTestNotionConnector(t)
	connector.rootPageID = "page-1"
	connector.fetchPage = func(ctx context.Context, pageID string) (notionPage, error) {
		return notionTestPage(pageID, pageID, "2026-01-03T00:00:00Z"), nil
	}
	connector.fetchChildBlocks = func(ctx context.Context, blockID, cursor string) (notionBlockPage, error) {
		if blockID == "page-1" {
			return notionBlockPage{Results: []notionBlock{notionTestFileBlock("file-1", "a.txt", "https://files.example/a.txt"), notionTestChildPageBlock("child-1")}}, nil
		}
		return notionBlockPage{}, nil
	}
	session, err := connector.OpenPrune(t.Context(), PruneRequest{})
	if err != nil {
		t.Fatalf("OpenPrune: %v", err)
	}
	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch: %v", err)
	}
	if len(batch.Documents) != 3 {
		t.Fatalf("documents len = %d, want 3", len(batch.Documents))
	}
	got := []string{batch.Documents[0].SourceID, batch.Documents[1].SourceID, batch.Documents[2].SourceID}
	want := []string{"page-1", "file-1", "child-1"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ids = %v, want %v", got, want)
		}
	}
}

func newTestNotionConnector(t *testing.T) *NotionConnector {
	t.Helper()
	connector, err := NewNotionConnector(map[string]any{
		"batch_size": 10,
		"credentials": map[string]any{
			"notion_integration_token": "token",
		},
	})
	if err != nil {
		t.Fatalf("NewNotionConnector: %v", err)
	}
	return connector
}

func notionTestPage(id, title, updatedAt string) notionPage {
	return notionPage{
		ID:             id,
		Object:         "page",
		LastEditedTime: updatedAt,
		URL:            "https://notion.so/" + id,
		Properties: map[string]any{
			"Name": map[string]any{"type": "title", "title": []any{map[string]any{"plain_text": title}}},
		},
	}
}

func notionTestTextBlock(id, blockType, text string, extra ...map[string]any) notionBlock {
	object := map[string]any{"rich_text": []any{map[string]any{"plain_text": text}}}
	for _, fields := range extra {
		for key, value := range fields {
			object[key] = value
		}
	}
	return notionBlock{ID: id, Type: blockType, Raw: map[string]any{blockType: object}}
}

func notionTestFileBlock(id, name, rawURL string) notionBlock {
	return notionBlock{
		ID:   id,
		Type: "file",
		Raw: map[string]any{"file": map[string]any{
			"type": "file",
			"name": name,
			"file": map[string]any{"url": rawURL},
		}},
	}
}

func notionTestChildPageBlock(id string) notionBlock {
	return notionBlock{ID: id, Type: "child_page", HasChildren: true, Raw: map[string]any{"child_page": map[string]any{}}}
}
