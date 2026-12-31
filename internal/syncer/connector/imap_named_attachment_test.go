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
	"reflect"
	"strings"
	"testing"
)

func imapContentTypeTestPart(headers, content string) string {
	return "--boundary\r\n" + headers + "\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
		base64.StdEncoding.EncodeToString([]byte(content)) + "\r\n"
}

func imapContentTypeTestEmail(parts ...string) []byte {
	return []byte("Subject: Attachments\r\nMessage-ID: <named@example.com>\r\nDate: Mon, 2 Jan 2026 09:00:00 +0000\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=boundary\r\n\r\n" +
		imapContentTypeTestPart("Content-Type: text/plain", "Email body") +
		strings.Join(parts, "") + "--boundary--\r\n")
}

func TestIMAPParseNamedAttachmentsWithoutDisposition(t *testing.T) {
	raw := imapContentTypeTestEmail(
		imapContentTypeTestPart("Content-Type: application/pdf; name=\"first.pdf\"", "%PDF first"),
		imapContentTypeTestPart("Content-Type: application/pdf\r\nContent-Disposition: attachment; filename=\"existing.pdf\"", "%PDF existing"),
		imapContentTypeTestPart("Content-Type: application/pdf; name=\"first.pdf\"", "%PDF second"),
		imapContentTypeTestPart("Content-Type: text/csv; name=\"table.csv\"", "a,b"),
		imapContentTypeTestPart("Content-Type: application/zip; name=\"archive.zip\"", "zip"),
		imapContentTypeTestPart("Content-Type: image/png; name=\"logo.png\"\r\nContent-ID: <logo>", "image"),
		imapContentTypeTestPart("Content-Type: application/pdf", "%PDF unnamed"),
		imapContentTypeTestPart("Content-Type: application/pdf; name=\"empty.pdf\"", ""),
		imapContentTypeTestPart("Content-Type: application/pdf; name=\"large.pdf\"", strings.Repeat("x", 65)),
	)
	email, attachments, err := parseIMAPMessage(raw, 64)
	if err != nil {
		t.Fatal(err)
	}
	if string(email.Blob) != "Email body" {
		t.Errorf("email body = %q, want Email body", email.Blob)
	}
	got := make(map[string]string)
	var ids []string
	for _, attachment := range attachments {
		ids = append(ids, attachment.SourceID)
		got[attachment.SourceID] = string(attachment.Blob)
	}
	want := map[string]string{
		"<named@example.com>#att:0:existing.pdf": "%PDF existing",
		"<named@example.com>#att:1:first.pdf":    "%PDF first",
		"<named@example.com>#att:2:first.pdf":    "%PDF second",
		"<named@example.com>#att:3:table.csv":    "a,b",
	}
	if len(ids) != len(want) || !reflect.DeepEqual(got, want) {
		t.Fatalf("attachments = %q, contents = %q; want %q", ids, got, want)
	}
}

func TestIMAPSyncAndPruneNamedAttachmentsWithoutDisposition(t *testing.T) {
	client := &fakeIMAPClient{
		mailboxes:       []string{"INBOX"},
		searchByMailbox: map[string][]uint32{"INBOX": {1}},
		rawBySeq: map[uint32][]byte{
			1: imapContentTypeTestEmail(imapContentTypeTestPart("Content-Type: application/pdf; name=\"report.pdf\"", "%PDF report")),
		},
	}
	connector := newTestIMAPConnector(client, 10)
	ctx := context.Background()
	end := mustTime(t, "2026-01-03T00:00:00Z")
	sync, err := connector.OpenSync(ctx, SyncRequest{FromBeginning: true, WindowEnd: end})
	if err != nil {
		t.Fatal(err)
	}
	defer sync.Close()
	batch, err := sync.NextBatch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var syncIDs []string
	for _, doc := range batch.Documents {
		syncIDs = append(syncIDs, doc.SourceID)
	}
	prune, err := connector.OpenPrune(ctx, PruneRequest{})
	if err != nil {
		t.Fatal(err)
	}
	defer prune.Close()
	snapshot, err := prune.NextBatch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var pruneIDs []string
	for _, doc := range snapshot.Documents {
		pruneIDs = append(pruneIDs, doc.SourceID)
	}
	want := []string{"<named@example.com>", "<named@example.com>#att:0:report.pdf"}
	if !reflect.DeepEqual(syncIDs, want) || !reflect.DeepEqual(pruneIDs, want) {
		t.Fatalf("sync IDs = %q, prune IDs = %q; want %q", syncIDs, pruneIDs, want)
	}
}
