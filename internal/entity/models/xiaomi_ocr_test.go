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

package models

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestXiaomiOCRMarkdown(t *testing.T) {
	code := "```text\n<fcel>example<nl>\n```"
	table := "<fcel>A & B<lcel><fcel>C<nl>\n<ucel><xcel><fcel>D<nl>"
	got := xiaomiOCRMarkdown("Cost \\(x+y\\)\n\n\\[a=b\\]\n\n" + table + "\n\n" + code)
	for _, want := range []string{"$x+y$", "$$a=b$$", `<td rowspan="2" colspan="2">A &amp; B</td><td>C</td>`, "<tr><td>D</td></tr>", code} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q in %q", want, got)
		}
	}
}

func TestXiaomiOCRTableBoundaries(t *testing.T) {
	fence := "~~~text\n" + `<fcel>\(literal\)<nl>` + "\n~~~"
	for _, tc := range []struct{ name, input, want string }{
		{
			"multiline cells",
			"Before\n<fcel>A\nB<fcel>C<nl>\n<fcel>D\n\nE\n<nl>\nAfter",
			"Before\n\n<table><tr><td>A<br>B</td><td>C</td></tr><tr><td>D<br><br>E</td></tr></table>\n\nAfter",
		},
		{
			"blank line before the next cell in an open row",
			"<fcel>A\n\nB\n<fcel>C<nl>",
			"\n<table><tr><td>A<br><br>B</td><td>C</td></tr></table>\n",
		},
		{
			"cell math",
			`<fcel>\(x<y\)<fcel>\[a=b\]<nl>` + "\n" + fence,
			"\n" + `<table><tr><td>$x&lt;y$</td><td>$$a=b$$</td></tr></table>` + "\n\n" + fence,
		},
		{
			"unterminated row next to prose and a fence",
			"<fcel>A\nAfter\n" + fence,
			"\n<table><tr><td>A</td></tr></table>\n\nAfter\n" + fence,
		},
		{
			"adjacent tables without a final row tag on the first",
			"<fcel>A\n\n<fcel>B<nl>",
			"\n<table><tr><td>A</td></tr></table>\n\n\n\n<table><tr><td>B</td></tr></table>\n",
		},
		{
			"wrapped cell before a blank line in a two-column row",
			"<fcel>A<fcel>B<nl><fcel>first\nsecond\n\n<fcel>C<nl>",
			"\n<table><tr><td>A</td><td>B</td></tr><tr><td>first<br>second</td><td>C</td></tr></table>\n",
		},
		{
			"separate tables around a paragraph",
			"<fcel>A\n\nBetween tables.\n\n<fcel>B<nl>",
			"\n<table><tr><td>A</td></tr></table>\n\n\nBetween tables.\n\n\n<table><tr><td>B</td></tr></table>\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := xiaomiOCRMarkdown(tc.input); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestXiaomiOCRRejectsIncompletePage(t *testing.T) {
	for _, body := range []string{`{"choices":[]}`, `{"choices":[{"finish_reason":"length","message":{"content":"partial"}}]}`, `{"choices":[{"message":{}}]}`} {
		t.Run(body, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if key := r.Header.Get("Authorization"); key != "" {
					t.Errorf("unexpected credentials: %q", key)
				}
				_, _ = fmt.Fprint(w, body)
			}))
			defer srv.Close()
			config := &APIConfig{BaseURL: &srv.URL}
			driver := &xiaomiOCRModel{NewVllmModel(nil, URLSuffix{})}
			driver.baseModel.httpClient = srv.Client()
			if text, err := driver.recognizePage(t.Context(), srv.URL, "served-model", "data:image/png;base64,test", config, &TokenUsage{}); err == nil || text != "" {
				t.Fatalf("text=%q, err=%v", text, err)
			}
		})
	}
}
