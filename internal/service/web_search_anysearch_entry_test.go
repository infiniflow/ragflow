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

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"go.uber.org/zap/zapcore"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
)

// These fixtures drive the real model adapter and Chat dispatcher. The KB is
// authorized but unindexed; this checks web retrieval, not corpus retrieval or
// model inference.
func TestAnySearchChatEntryPointModes(t *testing.T) {
	runAnySearchChatEntryPointModes(t, false)
}

func runAnySearchChatEntryPointModes(t *testing.T, live bool) {
	if common.Logger == nil {
		previousSugar := common.Sugar
		common.InitLogger("info", common.FileOutput{}, "anysearch-test")
		t.Cleanup(func() { common.Logger, common.Sugar = nil, previousSugar })
	}
	queryText, key := "entry query", "entry-test-key"
	if live {
		queryText = "RAGFlow official documentation"
		key = strings.TrimSpace(os.Getenv("ANYSEARCH_TEST_API_KEY"))
	}
	for _, tc := range []struct {
		name                         string
		kb, internet, agentic, saved bool
		reasoning                    int
	}{
		{name: "naive_kb", kb: true, internet: true},
		{name: "naive_web_only", internet: true},
		{name: "removed_level_standard", kb: true, internet: true, reasoning: 1},
		{name: "agentic_without_kb_falls_through", internet: true, reasoning: 5},
		{name: "internet_off", kb: true},
		{name: "request_overrides_saved", kb: true, internet: true, saved: true},
		{name: "saved_agentic", kb: true, internet: true, saved: true, agentic: true},
		{name: "agentic_kb", kb: true, internet: true, reasoning: 5, agentic: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if live && tc.name != "naive_kb" && tc.name != "agentic_kb" {
				t.Skip("live gate covers the two owning retrieval modes")
			}
			var searches, toolResults, modelCalls, liveHTTPStatus atomic.Int32
			var liveSource atomic.Value
			var liveAgenticSnippet atomic.Value
			var liveRequestIDs atomic.Value
			logs := captureAnySearchLogs(t, zapcore.InfoLevel)
			llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				modelCalls.Add(1)
				var req struct {
					Stream   bool                             `json:"stream"`
					Messages []struct{ Role, Content string } `json:"messages"`
					Tools    []struct {
						Function struct {
							Name string `json:"name"`
						} `json:"function"`
					} `json:"tools"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					w.WriteHeader(400)
					return
				}
				hasWeb, hasResult := false, false
				for _, tool := range req.Tools {
					if tool.Function.Name == "web_search" {
						hasWeb = true
					}
				}
				source, hasSource := liveSource.Load().(anySearchChatTestSource)
				var sourceMarker string
				ref := source.index
				if hasSource {
					marker := []rune(strings.Join(strings.Fields(source.Content), " "))
					if len(marker) > 80 {
						marker = marker[:80]
					}
					sourceMarker = string(marker)
				}
				var modelText []string
				for _, msg := range req.Messages {
					modelText = append(modelText, msg.Content)
					if msg.Role != "tool" {
						continue
					}
					if !live && strings.Contains(msg.Content, "Entry evidence") {
						hasResult = true
						toolResults.Add(1)
					}
					if live && hasSource {
						if index, snippet, ok := anySearchChatToolReference(msg.Content, source.URL, sourceMarker); ok {
							ref, hasResult = index, true
							liveAgenticSnippet.Store(snippet)
							toolResults.Add(1)
						}
					}
				}
				if tc.agentic && !hasWeb {
					t.Error("agentic model request did not advertise web_search")
				}
				if live && !tc.agentic && (sourceMarker == "" || !strings.Contains(strings.Join(strings.Fields(strings.Join(modelText, " ")), " "), sourceMarker)) {
					t.Error("model request did not receive the actual upstream text marker")
				}
				message := map[string]any{"role": "assistant", "content": "Entry evidence [ID:0]"}
				if hasSource && (!tc.agentic || hasResult) {
					message["content"] = fmt.Sprintf("Observed source: %s %s [ID:%d]", source.Title, source.URL, ref)
				}
				finish := "stop"
				if tc.agentic && searches.Load() == 0 {
					arguments, _ := json.Marshal(map[string]any{"queries": []string{queryText}})
					message = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"id": "entry-search", "type": "function", "function": map[string]any{"name": "web_search", "arguments": string(arguments)}}}}
					finish = "tool_calls"
				}
				if req.Stream {
					w.Header().Set("Content-Type", "text/event-stream")
					if calls, ok := message["tool_calls"].([]any); ok {
						calls[0].(map[string]any)["index"] = 0
					}
					body, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": message, "finish_reason": finish}}})
					fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", body)
				} else {
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": finish}}})
				}
			}))
			defer llm.Close()
			db := setupChatRESTUpdateServiceTestDB(t)
			if live {
				// A failed INSERT must not print the saved vendor credential.
				db = db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
			}
			if err := models.InitProviderManager("../../conf/models"); err != nil {
				t.Fatal(err)
			}
			t.Setenv(common.EnvAllowAnyHost, "true")
			t.Setenv("AGENTIC_RAG_CONFIG", filepath.Join("..", "..", "conf", "agentic_rag.yaml"))
			extra, _ := json.Marshal(map[string]any{"base_url": llm.URL})
			if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-a").Update("extra", string(extra)).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Model(&entity.TenantModel{}).Where("id = ?", "model-a").Update("extra", `{"is_tools":true}`).Error; err != nil {
				t.Fatal(err)
			}
			chat := dialForTest("model-a")
			chat.TenantID = "user-1"
			chat.LLMSetting = entity.JSONMap{}
			chat.PromptConfig["system"] = "Answer using {knowledge}"
			chat.PromptConfig["parameters"] = []any{map[string]any{"key": "knowledge", "optional": false}}
			chat.PromptConfig["web_search_provider"] = "anysearch"
			chat.PromptConfig["anysearch_api_key"] = key
			chat.PromptConfig["tavily_api_key"] = "unused-test-key"
			if tc.saved {
				chat.PromptConfig["reasoning"] = 5
			}
			if tc.kb {
				status := string(entity.StatusValid)
				if err := db.Create(&entity.Knowledgebase{ID: "entry-kb", TenantID: "user-1", CreatedBy: "user-1", Name: "entry KB", Permission: "me", Status: &status}).Error; err != nil {
					t.Fatal(err)
				}
				chat.KBIDs = entity.JSONSlice{"entry-kb"}
			}
			if err := db.Create(chat).Error; err != nil {
				t.Fatal(err)
			}
			var saved entity.Chat
			if err := db.Where("id = ?", chat.ID).Take(&saved).Error; err != nil {
				t.Fatal(err)
			}
			original := anySearchWebSearchHTTPClient
			t.Cleanup(func() { anySearchWebSearchHTTPClient = original })
			anySearchWebSearchHTTPClient = &http.Client{Transport: anySearchTestTransport(func(r *http.Request) (*http.Response, error) {
				searches.Add(1)
				wantAuth := ""
				if key != "" {
					wantAuth = "Bearer " + key
				}
				if r.URL.String() != "https://api.anysearch.com/v1/search" || r.Method != http.MethodPost || r.Header.Get("Authorization") != wantAuth {
					t.Error("unexpected search destination or authorization")
				}
				if live {
					response, err := http.DefaultTransport.RoundTrip(r)
					if err != nil {
						return nil, err
					}
					liveHTTPStatus.Store(int32(response.StatusCode))
					body, readErr := io.ReadAll(io.LimitReader(response.Body, webSearchMaxResponseBytes+1))
					response.Body.Close()
					if readErr != nil {
						return nil, readErr
					}
					response.Body = io.NopCloser(bytes.NewReader(body))
					if len(body) <= webSearchMaxResponseBytes {
						var envelope struct {
							RequestID string `json:"request_id"`
						}
						_ = json.Unmarshal(body, &envelope)
						liveRequestIDs.Store([2]string{envelope.RequestID, response.Header.Get("X-Request-ID")})
						if hit, ok := selectAnySearchChatTestSource(body); ok {
							liveSource.Store(hit)
						}
					}
					return response, nil
				}
				var query map[string]any
				if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
					t.Error(err)
				}
				if query["query"] != "entry query" {
					t.Errorf("search query = %v", query["query"])
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"code":0,"data":{"results":[{"title":"Entry title","url":"https://example.com/entry","content":"Entry evidence"}]}}`))}, nil
			})}
			ctx, cancel := context.WithTimeout(serviceTestContext(t, "user-1", "user-1"), 20*time.Second)
			defer cancel()
			options := map[string]any{"internet": tc.internet}
			if !tc.agentic || !tc.saved {
				options["reasoning"] = tc.reasoning
			}
			out, err := NewChatPipelineService().AsyncChat(ctx, &saved, []map[string]any{{"role": "user", "content": queryText}}, false, options)
			if err != nil {
				t.Fatal(err)
			}
			var final AsyncChatResult
			for result := range out {
				if result.Final {
					final = result
				}
			}
			if ctx.Err() != nil {
				t.Fatal(ctx.Err())
			}
			wantAnswer := "Entry evidence"
			if live {
				source, ok := liveSource.Load().(anySearchChatTestSource)
				if !ok || source.URL == "" {
					status := liveHTTPStatus.Load()
					if status == 0 {
						t.Fatal("live search did not receive an HTTP response")
					}
					t.Fatalf("live search delivered no usable source (HTTP status %d)", status)
				}
				wantAnswer = "Observed source: " + source.Title + " " + source.URL
			}
			if strings.Contains(final.Answer, "**ERROR**") || !strings.Contains(final.Answer, wantAnswer) {
				t.Fatalf("final answer = %q", final.Answer)
			}
			wantSearches := int32(0)
			if tc.internet {
				wantSearches = 1
			}
			if searches.Load() != wantSearches {
				t.Fatalf("search calls = %d, want %d", searches.Load(), wantSearches)
			}
			if tc.agentic && toolResults.Load() == 0 {
				t.Error("model never received real web_search result")
			}
			if modelCalls.Load() == 0 {
				t.Error("model adapter was not called")
			}
			if tc.internet {
				ref, err := json.Marshal(final.Reference)
				if err != nil {
					t.Fatal(err)
				}
				wantFields := []string{"Entry title", "https://example.com/entry", "Entry evidence"}
				if live {
					source := liveSource.Load().(anySearchChatTestSource)
					title, content := source.Title, source.Content
					if tc.agentic {
						title = anySearchAgenticTitle(title, source.URL)
						var ok bool
						content, ok = liveAgenticSnippet.Load().(string)
						if !ok {
							t.Fatal("no usable source reached the model's tool result")
						}
					}
					wantFields = []string{title, source.URL, content}
				}
				for _, want := range wantFields {
					encoded, _ := json.Marshal(want)
					if !strings.Contains(string(ref), string(encoded)) {
						t.Errorf("reference missing %q: %s", want, ref)
					}
				}
			}
			if live {
				ids, _ := liveRequestIDs.Load().([2]string)
				assertAnySearchLiveDiagnostics(t, logs, http.StatusOK, ids[:]...)
				if key != "" && strings.Contains(fmt.Sprint(logs.All()), key) {
					t.Fatal("ordinary runtime logs exposed the configured key")
				}
				t.Logf("real AnySearch through saved Chat AsyncChat: agentic=%v requests=%d model_calls=%d; local HTTP model is scripted, KB is authorized but unindexed", tc.agentic, searches.Load(), modelCalls.Load())
			}
		})
	}
}

type anySearchChatTestSource struct {
	webSearchHit
	index int
}

func selectAnySearchChatTestSource(body []byte) (anySearchChatTestSource, bool) {
	results, err := decodeAnySearchWebSearchResults(body)
	if err != nil {
		return anySearchChatTestSource{}, false
	}
	index := 0
	for _, result := range results {
		hit, ok := anySearchChatHit(result)
		if !ok {
			continue
		}
		if index == webSearchResultCount {
			break
		}
		if utf8.RuneCountInString(hit.Content) >= 10 {
			return anySearchChatTestSource{webSearchHit: hit, index: index}, true
		}
		index++
	}
	return anySearchChatTestSource{}, false
}

func anySearchAgenticTitle(title, url string) string {
	// Match agentic_rag.collapseSpaces, which preserves internal tabs.
	title = strings.ReplaceAll(title, "\n", " ")
	for strings.Contains(title, "  ") {
		title = strings.ReplaceAll(title, "  ", " ")
	}
	if title = strings.TrimSpace(title); title != "" {
		return title
	}
	return url
}

func anySearchChatToolReference(content, url, marker string) (int, string, bool) {
	var result struct {
		XMLName xml.Name `xml:"search_results"`
		Chunks  []struct {
			URL     string `xml:"url,attr"`
			Ref     *int   `xml:"ref,attr"`
			Snippet string `xml:"match_snippet"`
		} `xml:"chunk"`
	}
	if marker != "" && xml.Unmarshal([]byte(content), &result) == nil {
		for _, chunk := range result.Chunks {
			if chunk.URL == url && chunk.Ref != nil && strings.Contains(strings.Join(strings.Fields(chunk.Snippet), " "), marker) {
				return *chunk.Ref, chunk.Snippet, true
			}
		}
	}
	return 0, "", false
}

func TestSelectAnySearchChatTestSource(t *testing.T) {
	body := []byte(`{"code":0,"data":{"results":[
		{"title":"Unusable","url":"not-a-url","content":"Not a source Chat can deliver"},
		{"title":"Too short","url":"https://example.com/short","content":"Short","snippet":"Long enough but not the delivered text"},
		{"title":"Usable","url":" https://example.com/valid ","content":" ","snippet":"  Evidence from the provider  "}
	]}}`)
	hit, ok := selectAnySearchChatTestSource(body)
	want := anySearchChatTestSource{webSearchHit: webSearchHit{Title: "Usable", URL: "https://example.com/valid", Content: "Evidence from the provider"}, index: 1}
	if !ok || hit != want {
		t.Fatalf("selected %#v, want %#v", hit, want)
	}
	short := `{"url":"https://example.com/short","content":"Short"},`
	oversized := []byte(`{"code":0,"data":{"results":[` + strings.Repeat(short, webSearchResultCount) + `{"url":"https://example.com/late","content":"Outside the delivered result limit"}]}}`)
	if hit, ok := selectAnySearchChatTestSource(oversized); ok {
		t.Fatalf("selected a source outside the delivered result limit: %#v", hit)
	}
}

func TestAnySearchChatToolReference(t *testing.T) {
	const tool = `<search_results><chunk url="https://example.com/other" ref="0"><match_snippet>Other result</match_snippet></chunk><chunk url="https://example.com/valid?q=go&amp;v=1" ref="2"><match_snippet>Read &lt;Go&gt; &amp; docs.</match_snippet></chunk></search_results>`
	if ref, snippet, ok := anySearchChatToolReference(tool, "https://example.com/valid?q=go&v=1", "Read <Go> & docs."); !ok || ref != 2 || snippet != "Read <Go> & docs." {
		t.Fatalf("tool reference = (%d, %q, %t), want decoded evidence at handle 2", ref, snippet, ok)
	}
}

func TestAnySearchAgenticTitle(t *testing.T) {
	const url = "https://example.com/source"
	for _, tc := range []struct{ title, want string }{
		{" Go\tdocs\n  index ", "Go\tdocs index"},
		{"\t\n ", url},
	} {
		if got := anySearchAgenticTitle(tc.title, url); got != tc.want {
			t.Errorf("title = %q, want %q", got, tc.want)
		}
	}
}
