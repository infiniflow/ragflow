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

package tool

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"ragflow/internal/agent/runtime"
)

// scrapeDoTestKey needs query encoding, so a leak shows in either form.
const scrapeDoTestKey = "test+key/with=reserved&chars"

const scrapeDoTestPage = "- Meta: name: viewport, content: width=device-width\n- Title: Example Domain\n\n# Example Domain\n\nFirst line\nSecond line"

type scrapeDoRecorder struct {
	mu       sync.Mutex
	requests []*http.Request
}

func (r *scrapeDoRecorder) all() []*http.Request {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*http.Request(nil), r.requests...)
}

func scrapeDoTestServer(t *testing.T, handler http.HandlerFunc) (*HTTPHelper, *scrapeDoRecorder) {
	t.Helper()
	recorder := &scrapeDoRecorder{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder.mu.Lock()
		recorder.requests = append(recorder.requests, r.Clone(context.Background()))
		recorder.mu.Unlock()
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	return NewHTTPHelper().WithClient(&http.Client{Transport: rewriteHostTransport(server.URL)}), recorder
}

func scrapeDoReply(status int, contentType, body string, headers ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		for i := 0; i+1 < len(headers); i += 2 {
			w.Header().Set(headers[i], headers[i+1])
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func scrapeDoCall(pageURL string) string {
	args, _ := json.Marshal(map[string]string{"url": pageURL})
	return string(args)
}

// runScrapeDo runs the tool and checks what every result must satisfy: a nil Go
// error, valid JSON and no trace of the API key.
func runScrapeDo(t *testing.T, ctx context.Context, extract *ScrapeDoExtractTool, args string) webExtractEnvelope {
	t.Helper()
	out, err := extract.InvokableRun(ctx, args)
	if err != nil {
		t.Fatalf("InvokableRun returned a Go error")
	}
	var envelope webExtractEnvelope
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatalf("result is not JSON: %v", err)
	}
	for _, text := range []string{out, envelope.Error, envelope.Content, envelope.URL, envelope.Title, envelope.RequestID} {
		if strings.Contains(text, scrapeDoTestKey) || strings.Contains(text, neturl.QueryEscape(scrapeDoTestKey)) {
			t.Fatal("the API key leaked into the result")
		}
	}
	if envelope.Error != "" && (envelope.Content != "" || envelope.URL != "" || envelope.Title != "") {
		t.Fatalf("a failure carries page data: %+v", envelope)
	}
	return envelope
}

func newScrapeDoTestTool(h *HTTPHelper) *ScrapeDoExtractTool {
	return newScrapeDoExtractTool(h, scrapeDoExtractConfig{APIKey: scrapeDoTestKey})
}

func TestScrapeDoExtract_Info(t *testing.T) {
	info, err := newScrapeDoTestTool(nil).Info(t.Context())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if info.Name != "scrapedo_extract" || info.Desc == "" {
		t.Fatalf("info = %+v", info)
	}
	params, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil {
		t.Fatalf("ToJSONSchema: %v", err)
	}
	if params.Properties.Len() != 1 || len(params.Required) != 1 || params.Required[0] != "url" {
		t.Fatalf("the model must see only a required url, got %+v", params)
	}
}

func TestScrapeDoExtract_Request(t *testing.T) {
	const pageURL = "https://example.com/a b?q=1&x=%2F#part"
	for _, tc := range []struct {
		name          string
		render, super bool
	}{
		{name: "defaults"},
		{name: "render", render: true},
		{name: "super", super: true},
		{name: "both", render: true, super: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			helper, recorder := scrapeDoTestServer(t, scrapeDoReply(200, "text/markdown", scrapeDoTestPage))
			extract := newScrapeDoExtractTool(helper, scrapeDoExtractConfig{APIKey: " " + scrapeDoTestKey + "\n", Render: tc.render, Super: tc.super})
			if envelope := runScrapeDo(t, t.Context(), extract, scrapeDoCall("  "+pageURL+" ")); envelope.Error != "" {
				t.Fatalf("error = %q", envelope.Error)
			}
			requests := recorder.all()
			if len(requests) != 1 {
				t.Fatalf("%d requests, want 1", len(requests))
			}
			request := requests[0]
			if request.Method != http.MethodGet || request.URL.Path != "/" || request.Header.Get("User-Agent") != "RAGFlow scrapedo-integration/infiniflow-ragflow" {
				t.Errorf("method=%s path=%s user agent=%q", request.Method, request.URL.Path, request.Header.Get("User-Agent"))
			}
			want := neturl.Values{"token": {scrapeDoTestKey}, "url": {pageURL}, "output": {"markdown"}, "timeout": {"60000"}}
			if tc.render {
				want.Set("render", "true")
			}
			if tc.super {
				want.Set("super", "true")
			}
			if got := request.URL.Query(); got.Encode() != want.Encode() {
				t.Error("the query differs from the expected parameters")
			}
		})
	}
}

func TestScrapeDoExtract_DefaultClientOutlastsTheAPITimeout(t *testing.T) {
	extract := newScrapeDoTestTool(nil)
	if extract.client.Timeout <= scrapeDoAPITimeoutMS*time.Millisecond {
		t.Fatalf("client timeout = %v, want more than the API timeout", extract.client.Timeout)
	}
}

// net/http repeats a GET when a kept-alive connection closes without a reply.
// The page may already be billed then, so every call needs its own connection.
func TestScrapeDoExtract_BrokenConnectionIsNotRetried(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			scrapeDoReply(200, "text/markdown", "text")(w, r)
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("Hijack: %v", err)
			return
		}
		_ = conn.Close()
	}))
	t.Cleanup(server.Close)
	extract := newScrapeDoTestTool(nil)
	// A bare transport also keeps the key out of request tracing.
	transport, ok := extract.client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport = %T, want an uninstrumented *http.Transport", extract.client.Transport)
	}
	extract.client.Transport = &hostSwapRT{inner: transport, scheme: "http", host: strings.TrimPrefix(server.URL, "http://")}

	if envelope := runScrapeDo(t, t.Context(), extract, scrapeDoCall("https://example.com/")); envelope.Content != "text" {
		t.Fatalf("first call: %+v", envelope)
	}
	if envelope := runScrapeDo(t, t.Context(), extract, scrapeDoCall("https://example.com/")); !strings.Contains(envelope.Error, "request failed") {
		t.Fatalf("second call: %+v", envelope)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("the server saw %d requests for 2 calls", got)
	}
}

func TestScrapeDoExtract_SuccessEnvelope(t *testing.T) {
	helper, _ := scrapeDoTestServer(t, scrapeDoReply(200, "text/markdown; charset=utf-8", scrapeDoTestPage,
		"Scrape.do-Resolved-Url", "https://example.com/final", "Scrape.do-Request-Id", "req-1"))
	got := runScrapeDo(t, t.Context(), newScrapeDoTestTool(helper), scrapeDoCall("https://example.com/"))
	content := "# Example Domain\n\nFirst line\nSecond line"
	want := webExtractEnvelope{URL: "https://example.com/final", Title: "Example Domain", Content: content, ContentChars: utf8.RuneCountInString(content), RequestID: "req-1"}
	if got != want {
		t.Fatalf("envelope = %+v, want %+v", got, want)
	}
}

func TestScrapeDoExtract_ArgumentsAndNodeDefault(t *testing.T) {
	for _, tc := range []struct{ name, args, node, wantURL, wantErr string }{
		{name: "argument wins", args: scrapeDoCall("https://example.com/arg"), node: "https://example.com/node", wantURL: "https://example.com/arg"},
		{name: "blank argument uses the node", args: `{"url":"  "}`, node: " https://example.com/node ", wantURL: "https://example.com/node"},
		{name: "no arguments use the node", args: "", node: "https://example.com/node", wantURL: "https://example.com/node"},
		{name: "nothing set", args: "{}", wantErr: "url is required"},
		{name: "not JSON", args: "{", wantErr: "parse arguments"},
		{name: "wrong type", args: `{"url":5}`, wantErr: "parse arguments"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			helper, recorder := scrapeDoTestServer(t, scrapeDoReply(200, "text/markdown", "text"))
			envelope := runScrapeDo(t, t.Context(), newScrapeDoExtractTool(helper, scrapeDoExtractConfig{APIKey: scrapeDoTestKey, DefaultURL: tc.node}), tc.args)
			requests := recorder.all()
			if tc.wantErr != "" {
				if !strings.Contains(envelope.Error, tc.wantErr) || len(requests) != 0 {
					t.Fatalf("error = %q with %d requests, want %q and none", envelope.Error, len(requests), tc.wantErr)
				}
				return
			}
			if envelope.Error != "" || len(requests) != 1 || requests[0].URL.Query().Get("url") != tc.wantURL {
				t.Fatalf("envelope = %+v with %d requests, want url %q", envelope, len(requests), tc.wantURL)
			}
		})
	}
}

func TestScrapeDoExtract_ResolveComponentInputs(t *testing.T) {
	state := runtime.NewCanvasState("run-scrapedo", "task-scrapedo")
	state.SetSys("query", "https://example.com/asked")
	state.SetVar("begin", "path", "docs")
	ctx := runtime.WithState(t.Context(), state)
	for _, tc := range []struct {
		name, url string
		ctx       context.Context
		want      any
	}{
		{"variable", "{sys.query}", ctx, "https://example.com/asked"},
		{"variable inside a url", "https://example.com/{begin@path}", ctx, "https://example.com/docs"},
		{"literal url", "https://example.com/fixed", ctx, "https://example.com/fixed"},
		{"no url on the node", "", ctx, "https://example.com/upstream"},
		{"no canvas state", "{sys.query}", t.Context(), "https://example.com/upstream"},
		{"debug input", "{sys.query}", runtime.WithComponentDebug(ctx), "https://example.com/upstream"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			extract := newScrapeDoExtractTool(nil, scrapeDoExtractConfig{APIKey: scrapeDoTestKey, DefaultURL: tc.url})
			inputs := map[string]any{"url": "https://example.com/upstream", "other": "kept"}
			got, err := extract.ResolveComponentInputs(tc.ctx, inputs)
			if err != nil || got["url"] != tc.want || got["other"] != "kept" {
				t.Fatalf("inputs = %#v, %v, want url %q and other kept", got, err, tc.want)
			}
			if inputs["url"] != "https://example.com/upstream" {
				t.Fatalf("caller inputs were mutated: %#v", inputs)
			}
		})
	}
}

// Leaving an unset variable out would turn the url into another page.
func TestScrapeDoExtract_UnsetVariableIsAnError(t *testing.T) {
	ctx := runtime.WithState(t.Context(), runtime.NewCanvasState("run-scrapedo", "task-scrapedo"))
	for _, url := range []string{"{begin@missing}", "https://example.com/users/{begin@missing}"} {
		extract := newScrapeDoExtractTool(nil, scrapeDoExtractConfig{APIKey: scrapeDoTestKey, DefaultURL: url})
		if got, err := extract.ResolveComponentInputs(ctx, nil); err == nil || !strings.Contains(err.Error(), "begin@missing") {
			t.Errorf("%s: inputs = %v, err = %v, want an error that names the variable", url, got, err)
		}
	}
}

// An unresolved variable must not turn into a request.
func TestScrapeDoExtract_UnsetVariableMakesNoRequest(t *testing.T) {
	for _, url := range []string{"{begin@missing}", "https://example.com/{begin@missing}"} {
		helper, recorder := scrapeDoTestServer(t, scrapeDoReply(200, "text/markdown", "text"))
		extract := newScrapeDoExtractTool(helper, scrapeDoExtractConfig{APIKey: scrapeDoTestKey, DefaultURL: url})
		envelope := runScrapeDo(t, t.Context(), extract, `{"url":""}`)
		if !strings.Contains(envelope.Error, "url is required") || len(recorder.all()) != 0 {
			t.Fatalf("%s: envelope = %+v with %d requests", url, envelope, len(recorder.all()))
		}
	}
}

func TestScrapeDoExtract_MissingKeyMakesNoRequest(t *testing.T) {
	for _, key := range []string{"", " \n"} {
		helper, recorder := scrapeDoTestServer(t, scrapeDoReply(200, "text/markdown", "text"))
		out, err := newScrapeDoExtractTool(helper, scrapeDoExtractConfig{APIKey: key}).InvokableRun(t.Context(), scrapeDoCall("https://example.com/"))
		if err != nil || !strings.Contains(out, "api_key is required") || len(recorder.all()) != 0 {
			t.Fatalf("out = %s, err = %v, requests = %d", out, err, len(recorder.all()))
		}
	}
}

func TestScrapeDoExtract_RejectedURLsMakeNoRequest(t *testing.T) {
	// The shared opt-in for private hosts must not apply: Scrape.do is a third party.
	t.Setenv("ALLOW_ANY_HOST", "1")
	for _, pageURL := range []string{
		"example.com", "/relative", "//example.com/", "ftp://example.com/", "file:///etc/passwd", "https://", "https://exa mple.com/",
		"https://user:private-pass@example.com/", "https://user@example.com/",
		"http://localhost/", "http://localhost:9380/", "http://intranet/", "http://db.internal/", "http://printer.local/", "http://a.localhost/",
		"http://127.0.0.1/", "http://127.1/", "http://0x7f.0.0.1/", "http://10.0.0.1/", "http://192.168.1.1/", "http://169.254.169.254/latest/meta-data",
		"http://[::1]/", "http://[fc00::1]/", "http://[fe80::1%25eth0]/",
		"https://example.com/" + strings.Repeat("a", webExtractMaxURLBytes),
	} {
		t.Run(pageURL[:min(len(pageURL), 40)], func(t *testing.T) {
			helper, recorder := scrapeDoTestServer(t, scrapeDoReply(200, "text/markdown", "text"))
			envelope := runScrapeDo(t, t.Context(), newScrapeDoTestTool(helper), scrapeDoCall(pageURL))
			if envelope.Error == "" || len(recorder.all()) != 0 {
				t.Fatalf("envelope = %+v with %d requests, want a refusal and none", envelope, len(recorder.all()))
			}
			if strings.Contains(envelope.Error, pageURL) || strings.Contains(envelope.Error, "private-pass") {
				t.Fatalf("the error repeats the url: %q", envelope.Error)
			}
		})
	}
}

func TestScrapeDoExtract_StatusCodes(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   string
	}{
		{400, "check the URL"},
		{401, "check the API key and the credits"},
		{403, "unexpected response"},
		{404, "the page was not found"},
		{410, "the page was not found"},
		{429, "concurrent request limit"},
		{500, "unexpected response"},
		{502, "could not be read, try again later"},
		{510, "canceled before the page was read"},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			// The body repeats the key, as a careless upstream might.
			helper, recorder := scrapeDoTestServer(t, scrapeDoReply(tc.status, "application/json", `{"Message":["upstream-detail `+scrapeDoTestKey+`"]}`, "Scrape.do-Request-Id", "req-9"))
			envelope := runScrapeDo(t, t.Context(), newScrapeDoTestTool(helper), scrapeDoCall("https://example.com/"))
			if !strings.Contains(envelope.Error, tc.want) || strings.Contains(envelope.Error, "upstream-detail") || envelope.RequestID != "req-9" {
				t.Fatalf("envelope = %+v, want an error with %q", envelope, tc.want)
			}
			if len(recorder.all()) != 1 {
				t.Fatalf("%d requests, want exactly 1 (no retry)", len(recorder.all()))
			}
		})
	}
}

func TestScrapeDoExtract_RedirectsAreNotFollowed(t *testing.T) {
	helper, recorder := scrapeDoTestServer(t, scrapeDoReply(302, "text/html", "", "Location", "https://other.example.com/"))
	envelope := runScrapeDo(t, t.Context(), newScrapeDoTestTool(helper), scrapeDoCall("https://example.com/"))
	if !strings.Contains(envelope.Error, "HTTP 302") || len(recorder.all()) != 1 {
		t.Fatalf("envelope = %+v with %d requests, want HTTP 302 and 1", envelope, len(recorder.all()))
	}
}

// The real API answers a rendered page that was redirected with the site's 308,
// a Location header and the text of the final page.
func TestScrapeDoExtract_RenderedRedirectCarriesThePage(t *testing.T) {
	const final = "https://example.com/final"
	page := []string{"Location", final, "Scrape.do-Resolved-Url", final}
	for _, tc := range []struct {
		name    string
		render  bool
		body    string
		headers []string
		wantErr string
	}{
		{name: "final page", render: true, body: "- Title: Final\n\nThe text", headers: page},
		{name: "no resolved url", render: true, body: "Moved", headers: page[:2], wantErr: "(HTTP 308)"},
		{name: "invalid resolved url", render: true, body: "Moved", headers: []string{"Scrape.do-Resolved-Url", "invalid"}, wantErr: "(HTTP 308)"},
		{name: "resolved url with the key", render: true, body: "Moved", headers: []string{"Scrape.do-Resolved-Url", final + "?token=test-key"}, wantErr: "(HTTP 308)"},
		{name: "empty page", render: true, headers: page, wantErr: "returned no text"},
		{name: "render off", body: "Moved", headers: page, wantErr: "(HTTP 308)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, recorder := scrapeDoTestServer(t, scrapeDoReply(http.StatusPermanentRedirect, "text/markdown", tc.body, tc.headers...))
			extract := newScrapeDoExtractTool(h, scrapeDoExtractConfig{APIKey: "test-key", Render: tc.render})
			env := runScrapeDo(t, t.Context(), extract, scrapeDoCall("https://example.com/start"))
			if len(recorder.all()) != 1 {
				t.Errorf("requests = %d, want 1", len(recorder.all()))
			}
			if tc.wantErr != "" {
				if !strings.Contains(env.Error, tc.wantErr) || env.Content != "" {
					t.Errorf("envelope = %+v, want error %q", env, tc.wantErr)
				}
				return
			}
			if env.Error != "" || env.URL != final || env.Title != "Final" || env.Content != "The text" {
				t.Errorf("envelope = %+v", env)
			}
		})
	}
}

func TestScrapeDoExtract_ContentTypes(t *testing.T) {
	for _, tc := range []struct {
		contentType string
		allowed     bool
	}{
		{"text/markdown", true}, {"text/plain; charset=utf-8", true}, {"text/html", true}, {"text/plain; charset=", true}, {"application/json", true},
		{"application/ld+json", true}, {"application/xml", true}, {"application/atom+xml", true},
		{"application/pdf", false}, {"image/png", false}, {"image/svg+xml", false}, {"application/octet-stream", false}, {"application/zip", false}, {"not a type", false},
	} {
		t.Run(tc.contentType, func(t *testing.T) {
			helper, _ := scrapeDoTestServer(t, scrapeDoReply(200, tc.contentType, "page text"))
			envelope := runScrapeDo(t, t.Context(), newScrapeDoTestTool(helper), scrapeDoCall("https://example.com/"))
			if tc.allowed && envelope.Content != "page text" || !tc.allowed && !strings.Contains(envelope.Error, "not a text page") {
				t.Fatalf("envelope = %+v, want allowed = %v", envelope, tc.allowed)
			}
		})
	}
}

func TestScrapeDoExtract_UndeclaredCharsetYieldsValidUTF8(t *testing.T) {
	helper, _ := scrapeDoTestServer(t, scrapeDoReply(200, "text/plain", "ok\xff\xfeend"))
	envelope := runScrapeDo(t, t.Context(), newScrapeDoTestTool(helper), scrapeDoCall("https://example.com/"))
	if !utf8.ValidString(envelope.Content) || !strings.HasPrefix(envelope.Content, "ok") || !strings.HasSuffix(envelope.Content, "end") {
		t.Fatalf("content = %q", envelope.Content)
	}
}

func TestScrapeDoExtract_DeclaredCharset(t *testing.T) {
	for _, tc := range []struct{ name, contentType, body, want string }{
		{"decoded", "text/plain; charset=gbk", "\xc4\xe3\xba\xc3", "你好"},
		{"7-bit encoding", "text/plain; charset=hz-gb-2312", "~{Dc:C~}", "你好"},
		{"ASCII in another charset", "text/plain; charset=gbk", "plain text", "plain text"},
		{"UTF-8 with a broken byte", "text/markdown; charset=utf-8", "café 你好 \xff end", "café 你好 \uFFFD end"},
		{"broken byte without a charset", "text/markdown", "café 你好 \xff end", "café 你好 \uFFFD end"},
		{"as many broken bytes as characters", "text/plain; charset=utf-8", "café \xff", "café \uFFFD"},
		{"UTF-16", "text/plain; charset=utf-16le", "h\x00i\x00", "hi"},
		{"UTF-16 label on ASCII text", "text/markdown; charset=utf-16", "# Hello world, plain text!", "# Hello world, plain text!"},
		{"wrong label on UTF-8 text", "text/plain; charset=iso-8859-1", "café", "café"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			helper, _ := scrapeDoTestServer(t, scrapeDoReply(200, tc.contentType, tc.body))
			envelope := runScrapeDo(t, t.Context(), newScrapeDoTestTool(helper), scrapeDoCall("https://example.com/"))
			if envelope.Content != tc.want {
				t.Fatalf("content = %q, want %q", envelope.Content, tc.want)
			}
		})
	}
}

func TestScrapeDoExtract_LongTitleIsCut(t *testing.T) {
	helper, _ := scrapeDoTestServer(t, scrapeDoReply(200, "text/markdown", "- Title: "+strings.Repeat("é", 100000)+"\n\ntext"))
	envelope := runScrapeDo(t, t.Context(), newScrapeDoTestTool(helper), scrapeDoCall("https://example.com/"))
	if utf8.RuneCountInString(envelope.Title) != 500 || envelope.Content != "text" {
		t.Fatalf("title has %d characters, content = %q", utf8.RuneCountInString(envelope.Title), envelope.Content)
	}
}

func TestSplitScrapeDoMarkdown(t *testing.T) {
	for _, tc := range []struct{ name, body, title, content string }{
		{"meta and title", scrapeDoTestPage, "Example Domain", "# Example Domain\n\nFirst line\nSecond line"},
		{"CRLF and BOM", "\uFEFF- Meta: name: a, content: b\r\n- Title: T\r\n\r\ntext\r\nmore", "T", "text\nmore"},
		{"title only", "- Title: T\n\ntext", "T", "text"},
		{"escaped title", `- Title: \[A\] \| B\_c C:\dir` + "\n\ntext", `[A] | B_c C:\dir`, "text"},
		{"meta only", "- Meta: property: og:title, content: b\n\ntext", "", "text"},
		{"first title wins", "- Title: A\n- Title: B\n\ntext", "A", "text"},
		{"no text", "- Meta: name: a, content: b\n- Title: T", "T", ""},
		{"no block", "# Heading\n\ntext", "", "# Heading\n\ntext"},
		{"block later in the page", "text\n\n- Title: T\n\nmore", "", "text\n\n- Title: T\n\nmore"},
		{"block not closed", "- Title: T\ntext", "T", "- Title: T\ntext"},
		{"list that starts with a title", "- Title: Engineer\n- Salary: 100k\n\nApply now", "Engineer", "- Title: Engineer\n- Salary: 100k\n\nApply now"},
		{"value with a newline", "- Meta: name: description, content: one\ntwo\n- Title: T\n\ntext", "T", "text"},
		{"value with a blank line", "- Title: T\n- Meta: name: twitter:description, content: one\n\ntwo\n- Meta: itemprop: name, content: b\n\ntext", "T", "text"},
		{"title after a value with a blank line", "- Meta: name: description, content: one\n\ntwo\n- Title: T\n\ntext", "T", "text"},
		{"last value with a newline", "- Title: T\n- Meta: name: a, content: one\ntwo\n\ntext", "T", "text"},
		{"list item after the block", "- Title: T\n\n- Title: Engineer\n- Meta: free text\n\nmore", "T", "- Title: Engineer\n- Meta: free text\n\nmore"},
		{"meta line far below", "- Title: T\n" + strings.Repeat("\ntext", 12) + "\n- Meta: name: a, content: b", "T", strings.TrimSpace(strings.Repeat("\ntext", 12)) + "\n- Meta: name: a, content: b"},
		{"list item under a heading, no title line", "- Meta: name: viewport, content: x\n\n# Jobs\n\n- Title: Engineer\n- Salary: 100k\n\nApply now", "", "# Jobs\n\n- Title: Engineer\n- Salary: 100k\n\nApply now"},
		{"title list item after the block", "- Meta: name: viewport, content: x\n\n- Title: Engineer\n- Salary: 100k\n\nApply now", "", "- Title: Engineer\n- Salary: 100k\n\nApply now"},
		{"title list item at the end", "- Meta: name: viewport, content: x\n\nIntro\n\n- Title: Engineer", "", "Intro\n\n- Title: Engineer"},
		{"meta-like list item after a title", "- Title: T\n\n- Meta: name: example, content: value", "T", "- Meta: name: example, content: value"},
		{"ordinary list", "- one\n- two\n\ntext", "", "- one\n- two\n\ntext"},
		{"empty", " \n", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if title, content := splitScrapeDoMarkdown(tc.body); title != tc.title || content != tc.content {
				t.Fatalf("got (%q, %q), want (%q, %q)", title, content, tc.title, tc.content)
			}
		})
	}
}

func TestScrapeDoExtract_EmptyPageIsAnError(t *testing.T) {
	for _, body := range []string{"", " \n", "- Title: App\n\n"} {
		helper, _ := scrapeDoTestServer(t, scrapeDoReply(200, "text/markdown", body))
		if envelope := runScrapeDo(t, t.Context(), newScrapeDoTestTool(helper), scrapeDoCall("https://example.com/")); !strings.Contains(envelope.Error, "no text") {
			t.Fatalf("body %q: envelope = %+v", body, envelope)
		}
	}
}

func TestScrapeDoExtract_Truncation(t *testing.T) {
	for _, tc := range []struct {
		runes     int
		truncated bool
	}{{50000, false}, {50001, true}} {
		helper, _ := scrapeDoTestServer(t, scrapeDoReply(200, "text/markdown", strings.Repeat("é", tc.runes)))
		envelope := runScrapeDo(t, t.Context(), newScrapeDoTestTool(helper), scrapeDoCall("https://example.com/"))
		if envelope.Truncated != tc.truncated || envelope.ContentChars != 50000 || utf8.RuneCountInString(envelope.Content) != 50000 {
			t.Fatalf("%d runes: truncated=%v chars=%d", tc.runes, envelope.Truncated, envelope.ContentChars)
		}
	}
}

func TestScrapeDoExtract_OversizedResponseIsRejected(t *testing.T) {
	for _, extra := range []int{0, 1} {
		helper, _ := scrapeDoTestServer(t, scrapeDoReply(200, "text/markdown", strings.Repeat("a", scrapeDoMaxResponseBytes+extra)))
		envelope := runScrapeDo(t, t.Context(), newScrapeDoTestTool(helper), scrapeDoCall("https://example.com/"))
		if rejected := strings.Contains(envelope.Error, "exceeds 4 MiB"); rejected != (extra == 1) {
			t.Fatalf("limit%+d: error = %q", extra, envelope.Error)
		}
	}
}

func TestScrapeDoExtract_VendorHeadersAreValidated(t *testing.T) {
	const pageURL = "https://example.com/page"
	for _, tc := range []struct{ name, resolved, id, wantURL, wantID string }{
		{"absent", "", "", pageURL, ""},
		{"valid", "https://www.example.com/", "abc-1", "https://www.example.com/", "abc-1"},
		{"script url", "javascript:alert(1)", "a b", pageURL, ""},
		{"internal url", "http://127.0.0.1/", strings.Repeat("a", 129), pageURL, ""},
		{"credentials", "https://u:p@example.com/", "é", pageURL, ""},
		{"key echoed", "https://example.com/?token=" + neturl.QueryEscape(scrapeDoTestKey), scrapeDoTestKey, pageURL, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			helper, _ := scrapeDoTestServer(t, scrapeDoReply(200, "text/markdown", "text", "Scrape.do-Resolved-Url", tc.resolved, "Scrape.do-Request-Id", tc.id))
			envelope := runScrapeDo(t, t.Context(), newScrapeDoTestTool(helper), scrapeDoCall(pageURL))
			if envelope.URL != tc.wantURL || envelope.RequestID != tc.wantID {
				t.Fatalf("url = %q, request_id = %q", envelope.URL, envelope.RequestID)
			}
		})
	}
}

func TestScrapeDoExtract_KeyEchoedInThePageIsWithheld(t *testing.T) {
	escaped := strings.NewReplacer("+", `\+`, "=", `\=`, "&", `\&`).Replace(scrapeDoTestKey)
	for _, body := range []string{
		"before " + scrapeDoTestKey + " after",
		"before " + neturl.QueryEscape(scrapeDoTestKey) + " after",
		"before " + escaped + " after",
		"- Title: " + escaped + "\n\ntext",
	} {
		helper, _ := scrapeDoTestServer(t, scrapeDoReply(200, "text/markdown", body))
		if envelope := runScrapeDo(t, t.Context(), newScrapeDoTestTool(helper), scrapeDoCall("https://example.com/")); !strings.Contains(envelope.Error, "withheld") {
			t.Fatalf("error = %q", envelope.Error)
		}
	}
}

type scrapeDoRoundTripper func(*http.Request) (*http.Response, error)

func (f scrapeDoRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// scrapeDoFailingBody fails after the headers, with the request URL in the error.
type scrapeDoFailingBody struct{ err error }

func (b scrapeDoFailingBody) Read([]byte) (int, error) { return 0, b.err }
func (b scrapeDoFailingBody) Close() error             { return nil }

func TestScrapeDoExtract_TransportErrorsNeverLeakTheKey(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"network", errors.New("dial failed"), "request failed"},
		{"deadline", context.DeadlineExceeded, "timed out"},
		{"canceled", context.Canceled, "canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sawKey := false
			helper := NewHTTPHelper().WithClient(&http.Client{Transport: scrapeDoRoundTripper(func(r *http.Request) (*http.Response, error) {
				raw := &neturl.Error{Op: "Get", URL: r.URL.String(), Err: tc.err}
				sawKey = strings.Contains(raw.Error(), neturl.QueryEscape(scrapeDoTestKey))
				return nil, raw
			})})
			envelope := runScrapeDo(t, t.Context(), newScrapeDoTestTool(helper), scrapeDoCall("https://example.com/"))
			if !sawKey {
				t.Fatal("the raw error does not hold the key, so this test proves nothing")
			}
			if !strings.Contains(envelope.Error, tc.want) || strings.Contains(envelope.Error, "api.scrape.do") {
				t.Fatalf("error = %q, want %q without the request URL", envelope.Error, tc.want)
			}
		})
		t.Run(tc.name+" while reading", func(t *testing.T) {
			helper := NewHTTPHelper().WithClient(&http.Client{Transport: scrapeDoRoundTripper(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Request: r, Header: http.Header{"Content-Type": {"text/markdown"}},
					Body: scrapeDoFailingBody{&neturl.Error{Op: "Get", URL: r.URL.String(), Err: tc.err}}}, nil
			})})
			want := tc.want
			if tc.name == "network" {
				want = "response unreadable"
			}
			if envelope := runScrapeDo(t, t.Context(), newScrapeDoTestTool(helper), scrapeDoCall("https://example.com/")); !strings.Contains(envelope.Error, want) {
				t.Fatalf("error = %q, want %q", envelope.Error, want)
			}
		})
	}
}

func TestScrapeDoExtract_RealTimeoutAndCancel(t *testing.T) {
	block := func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}
	t.Run("client timeout", func(t *testing.T) {
		helper, _ := scrapeDoTestServer(t, block)
		helper.client.Timeout = 50 * time.Millisecond
		if envelope := runScrapeDo(t, t.Context(), newScrapeDoTestTool(helper), scrapeDoCall("https://example.com/")); !strings.Contains(envelope.Error, "timed out") {
			t.Fatalf("error = %q", envelope.Error)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		helper, _ := scrapeDoTestServer(t, block)
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(50*time.Millisecond, cancel)
		if envelope := runScrapeDo(t, ctx, newScrapeDoTestTool(helper), scrapeDoCall("https://example.com/")); !strings.Contains(envelope.Error, "canceled") {
			t.Fatalf("error = %q", envelope.Error)
		}
	})
}

func TestScrapeDoExtract_ReferencesAndOutputs(t *testing.T) {
	extract := newScrapeDoTestTool(nil)
	page := map[string]any{"url": "https://example.com/", "title": "Example", "content": "# H\n\n- a\n- b", "truncated": true}
	chunks, docAggs := extract.BuildReferences(t.Context(), page)
	if len(chunks) != 1 || len(docAggs) != 1 {
		t.Fatalf("chunks = %v, docAggs = %v", chunks, docAggs)
	}
	if chunks[0]["content"] != "# H\n\n- a\n- b" || chunks[0]["url"] != "https://example.com/" || chunks[0]["document_name"] != "Example" || docAggs[0]["doc_id"] != chunks[0]["doc_id"] {
		t.Fatalf("chunk = %v, docAgg = %v", chunks[0], docAggs[0])
	}
	outputs := extract.BuildComponentOutputs(page)
	text, _ := outputs["formalized_content"].(string)
	for _, want := range []string{"Title: Example", "URL: https://example.com/", "may be truncated", "- a\n- b"} {
		if !strings.Contains(text, want) {
			t.Errorf("formalized_content = %q, want it to hold %q", text, want)
		}
	}
	for name := range extract.ComponentSpec().Outputs {
		if _, ok := outputs[name]; !ok {
			t.Errorf("declared output %q is missing", name)
		}
	}

	failure := map[string]any{"url": "", "content": "", "_ERROR": "scrapedo: request failed"}
	if chunks, docAggs := extract.BuildReferences(t.Context(), failure); chunks != nil || docAggs != nil {
		t.Fatalf("a failure produced references: %v %v", chunks, docAggs)
	}
	outputs = extract.BuildComponentOutputs(failure)
	if _, ok := outputs["json"].(map[string]any)["_ERROR"]; ok || outputs["formalized_content"] != "" {
		t.Fatalf("failure outputs = %v", outputs)
	}
}

func TestScrapeDoExtract_BuildByName(t *testing.T) {
	for _, name := range []string{"scrapedo_extract", "ScrapeDoExtract"} {
		built, err := BuildByName(name, map[string]any{"api_key": "k", "url": "https://example.com/", "render": true, "super": true})
		if err != nil {
			t.Fatalf("BuildByName(%q): %v", name, err)
		}
		want := scrapeDoExtractConfig{APIKey: "k", DefaultURL: "https://example.com/", Render: true, Super: true}
		if got := built.(*ScrapeDoExtractTool).config; got != want {
			t.Fatalf("config = %+v, want %+v", got, want)
		}
		built, err = BuildByName(name, map[string]any{"api_key": nil, "url": nil, "render": nil, "super": nil})
		if err != nil || built.(*ScrapeDoExtractTool).config != (scrapeDoExtractConfig{}) {
			t.Fatalf("null settings: %v", err)
		}
	}
	for param, bad := range map[string]any{"api_key": 5, "url": true, "render": "true", "super": 1} {
		if _, err := BuildByName("scrapedo_extract", map[string]any{param: bad}); err == nil || !strings.Contains(err.Error(), param) {
			t.Errorf("wrong %s: err = %v, want an error naming it", param, err)
		}
	}
}
