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

package component

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/schema"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/agent/runtime"
	agenttool "ragflow/internal/agent/tool"
	"ragflow/internal/entity/models"
)

// Exercise the saved DSL, Retrieval renderer, ReAct stream and deferred Message.
// The model splits a marker between deltas. Neither delta may reach the reader
// before the full answer has been checked.
func TestAgentFirstPassCitations(t *testing.T) {
	setupAllowAnyHost(t, true)
	if err := models.InitProviderManager("../../../conf/models"); err != nil {
		t.Fatal(err)
	}
	const source = "Returns are accepted within 30 days."
	const answer = "Returns are accepted within 30 days[ID:0123456789abcdef]."
	previous := agenttool.GetRetrievalService()
	agenttool.SetRetrievalService(&fakeAgentRetrievalService{chunks: []agenttool.RetrievalChunk{
		{ID: "0123456789abcdef", Content: source, DocumentName: "Return policy"},
	}})
	t.Cleanup(func() { agenttool.SetRetrievalService(previous) })
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var req struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if len(req.Messages) != 2 || !strings.Contains(req.Messages[0].Content, "[ID:") ||
			strings.Count(req.Messages[1].Content, "[ID:0123456789abcdef] Title: Return policy\n"+source) != 1 {
			t.Errorf("unexpected first request: %+v", req.Messages)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Returns are accepted within 30 days[ID:\"}}]}\n\n"+
			"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"0123456789abcdef].\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()

	grounding := &groundingStreamingInvoker{}
	withStubInvoker(t, grounding)
	params := map[string]any{
		"model_id": "test", "driver": "OpenAI-API-Compatible", "api_key": "synthetic", "base_url": server.URL,
		"sys_prompt": "Use the policy.",
		"prompts":    []any{map[string]any{"role": "user", "content": "{sys.query}\n{retrieval_0@formalized_content}"}},
		"cite":       true, "cite_first_pass": true, "mcp": []any{}, "tools": []any{},
	}

	c := &canvas.Canvas{Components: map[string]canvas.CanvasComponent{
		"begin": {Obj: canvas.CanvasComponentObj{ComponentName: "Begin"}, Downstream: []string{"retrieval_0"}},
		"retrieval_0": {
			Obj: canvas.CanvasComponentObj{ComponentName: "Retrieval", Params: map[string]any{
				"dataset_ids": []any{"store"}, "query": "{sys.query}",
			}},
			Upstream: []string{"begin"}, Downstream: []string{"agent_0"},
		},
		"agent_0": {
			Obj:      canvas.CanvasComponentObj{ComponentName: "Agent", Params: params},
			Upstream: []string{"retrieval_0"}, Downstream: []string{"message_0"},
		},
		"message_0": {
			Obj:      canvas.CanvasComponentObj{ComponentName: "Message", Params: map[string]any{"text": "{agent_0@content}"}},
			Upstream: []string{"agent_0"},
		},
	}, Path: []string{"begin", "retrieval_0", "agent_0", "message_0"}}
	state := runtime.NewCanvasState("returns", "run")
	ctx := runtime.WithDeferredNodeRegistry(runtime.WithState(t.Context(), state))
	compiled, err := canvas.Compile(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	var visible []string
	ctx = runtime.WithCanvasMessageEventEmitter(ctx, func(text string, _, _ bool) {
		if text != "" {
			visible = append(visible, text)
		}
	})
	if _, err := compiled.Workflow.Invoke(ctx, map[string]any{"query": "When can I return an order?"}); err != nil {
		t.Fatal(err)
	}
	content, _ := state.GetVar("message_0@content")
	status, _ := state.GetVar("agent_0@grounding_status")
	if requests.Load() != 1 || grounding.calls != 0 || content != answer || status != "applied" || len(visible) != 1 || visible[0] != answer {
		t.Fatalf("first=%d grounding=%d status=%v content=%v visible=%q", requests.Load(), grounding.calls, status, content, visible)
	}
}

func firstPassState(chunks ...map[string]any) *runtime.CanvasState {
	state := runtime.NewCanvasState("returns", "run")
	state.SetRetrievalChunks(chunks)
	return state
}

func firstPassRepairContext(t *testing.T) (context.Context, *strings.Builder) {
	state := firstPassState(map[string]any{"id": "r1", "content": "No refunds."})
	var visible strings.Builder
	ctx := runtime.WithAgentMessageEmitter(runtime.WithState(t.Context(), state), func(text, _ string) { visible.WriteString(text) })
	return ctx, &visible
}

func invokeFirstPassRepair(ctx context.Context) (map[string]any, error) {
	c := NewAgentComponent(AgentParam{ModelID: "stub", Cite: true, SystemPrompt: "[ID:r1] No refunds.", UserPrompt: "Policy?"})
	return c.Invoke(ctx, nil, map[string]any{"cite_first_pass": true})
}

func TestAgentCitationOverrides(t *testing.T) {
	base := AgentParam{Cite: true, CiteFirstPass: true}
	disabled := mergeAgentParam(base, map[string]any{"cite_first_pass": false})
	if !disabled.Cite || disabled.CiteFirstPass {
		t.Fatal("disabling first-pass verification must preserve grounding")
	}
	invalid := mergeAgentParam(base, map[string]any{"cite": false, "cite_first_pass": "false"})
	if invalid.Cite || !invalid.CiteFirstPass {
		t.Fatal("only boolean overrides should change the corresponding flag")
	}
}

func TestAgentFirstPassCitationFallback(t *testing.T) {
	const source = "Returns are accepted within 30 days."
	const other = "[ID:r3] No refunds after 1.5 days. 请保留收据。"
	const prompt = "[ID:r1] " + source
	const cited = "Returns are accepted within 30 days[ID:r1]."
	for _, tc := range []struct {
		name, prompt, reply string
		enabled, accept     bool
	}{
		{"exact", prompt, cited, true, true},
		{"default", prompt, cited, false, false},
		{"state only", "What is the return period?", cited, true, false},
		{"wrong passage", "[ID:r1] Other text.\n[ID:r2] " + source, cited, true, false},
		{"altered number", prompt, "Returns are accepted within 90 days[ID:r1].", true, false},
		{"unknown id", prompt, "Returns are accepted within 30 days[ID:ghost].", true, false},
		{"wrong source id", prompt + "\n[ID:r2] Free shipping.", "Returns are accepted within 30 days[ID:r2].", true, false},
		{"no citation", prompt, source, true, false},
		{"unmarked claim", prompt, cited + " All sales are final.", true, false},
		{"missing first citation", prompt, source + " " + cited, true, false},
		{"truncated marker", prompt, cited + " [ID:r", true, false},
		{"overlong marker", prompt, "Returns are accepted within 30 days[ID:" + strings.Repeat("x", citationMarkerMaxLength) + "].", true, false},
		{"duplicated ID in prompt", prompt + "\n[ID:r1] Something else.", cited, true, false},
		{"unseen second source", prompt, cited + " Free shipping[ID:r2].", true, false},
		{"indented initialism", "[ID:r4] No U.S. residents qualify for refunds.", "    No U.S. residents qualify for refunds[ID:r4].", true, false},
		{"indented after break", "[ID:r7] 支持退货。请保留收据。", "支持退货[ID:r7]。\n\n    请保留收据[ID:r7]。", true, false},
		{"exact initialism", "[ID:r4] No U.S. residents qualify for refunds.", "No U.S. residents qualify for refunds[ID:r4].", true, true},
		{"exclamation drops negation", "[ID:r11] No Yahoo! customers qualify for refunds.", "customers qualify for refunds[ID:r11].", true, false},
		{"question drops condition", "[ID:r12] Late return? No fee.", "No fee[ID:r12].", true, false},
		{"fullwidth drops negation", "[ID:r15] No Yahoo！ customers qualify.", "customers qualify[ID:r15].", true, false},
		{"fullwidth drops condition", "[ID:r16] Late return？ No fee.", "No fee[ID:r16].", true, false},
		{"terminal exclamation", "[ID:r13] Save the receipt!", "Save the receipt[ID:r13]!", true, true},
		{"terminal question", "[ID:r14] Need help?", "Need help[ID:r14]?", true, true},
		{"unmarked first sentence", "[ID:r8] First claim. Second claim.", "First claim. Second claim[ID:r8].", true, false},
		{"brand after sentence", "[ID:r9] Returns are limited to the U.S. eBay purchases are excluded.", "Returns are limited to the U.S. eBay purchases are excluded[ID:r9].", true, false},
		{"lowercase after sentence", "[ID:r10] Orders ship to the U.S. returns cost extra.", "Orders ship to the U.S. returns cost extra[ID:r10].", true, false},
		{"ambiguous initialism boundary", "[ID:r5] Only in the U.S. Returns are accepted.", "Only in the U.S. Returns are accepted[ID:r5].", true, false},
		{"abbreviation after negation", "[ID:r4] No U.S. residents qualify for refunds.", "residents qualify for refunds[ID:r4].", true, false},
		{"split abbreviation", "[ID:r4] No U.S. residents qualify for refunds.", "No U[ID:r4].S[ID:r4]. residents qualify for refunds[ID:r4].", true, false},
		{"abbreviated qualifier", "[ID:r5] Only in the U.S. Returns are accepted.", "Returns are accepted[ID:r5].", true, false},
		{"abbreviated exception", "[ID:r6] All refunds are valid except Mon. and Tue.", "All refunds are valid except Mon[ID:r6].", true, false},
		{"clear boundaries", "[ID:r7] 支持退货。请保留收据。", "支持退货[ID:r7]。请保留收据[ID:r7]。", true, true},
		{"omit negation", other, "refunds after 1.5 days[ID:r3].", true, false},
		{"decimal suffix", other, "5 days[ID:r3].", true, false},
		{"split decimal", other, "No refunds after 1[ID:r3].5 days[ID:r3]. 请保留收据[ID:r3]。", true, false},
		{"verbatim bilingual", other, "No refunds after 1.5 days [ID:r3]. 请保留收据[ID:r3]。", true, true},
		{"both sources", prompt + "\n[ID:r2] Free shipping.", cited + " Free shipping[ID:r2].", true, true},
		{"joined sources", prompt + "\n[ID:r2] Free shipping.", cited + "Free shipping[ID:r2].", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := firstPassState(
				map[string]any{"id": "r1", "content": source},
				map[string]any{"id": "r2", "content": "Free shipping."},
				map[string]any{"id": "r3", "content": "No refunds after 1.5 days. 请保留收据。"},
				map[string]any{"id": "r4", "content": "No U.S. residents qualify for refunds."},
				map[string]any{"id": "r5", "content": "Only in the U.S. Returns are accepted."},
				map[string]any{"id": "r6", "content": "All refunds are valid except Mon. and Tue."},
				map[string]any{"id": "r9", "content": "Returns are limited to the U.S. eBay purchases are excluded."},
				map[string]any{"id": "r11", "content": "No Yahoo! customers qualify for refunds."},
				map[string]any{"id": "r12", "content": "Late return? No fee."},
				map[string]any{"id": "r13", "content": "Save the receipt!"},
				map[string]any{"id": "r15", "content": "No Yahoo！ customers qualify."},
				map[string]any{"id": "r16", "content": "Late return？ No fee."},
				map[string]any{"id": "r14", "content": "Need help?"},
				map[string]any{"id": "r10", "content": "Orders ship to the U.S. returns cost extra."},
				map[string]any{"id": "r8", "content": "First claim. Second claim."},
				map[string]any{"id": "r7", "content": "支持退货。请保留收据。"},
			)
			ctx := runtime.WithState(t.Context(), state)
			withAgentRunner(t, func(_ context.Context, p AgentParam) (*schema.Message, error) {
				if !tc.enabled && p.SystemPrompt != "" {
					t.Fatalf("unexpected instruction: %q", p.SystemPrompt)
				}
				return &schema.Message{Role: schema.Assistant, Content: tc.reply, ReasoningContent: "checked"}, nil
			})
			inv := &stubInvoker{resp: &ChatInvokeResponse{Content: "second pass"}}
			withStubInvoker(t, inv)
			c, err := New("Agent", map[string]any{"model_id": "stub", "cite": true, "cite_first_pass": tc.enabled, "user_prompt": tc.prompt})
			if err != nil {
				t.Fatal(err)
			}
			out, err := c.Invoke(ctx, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			calls, want := 1, "second pass"
			if tc.accept {
				calls, want = 0, tc.reply
			}
			if inv.calls != calls || out["content"] != want || out["grounding_status"] != "applied" || out["thinking"] != "checked" {
				t.Fatalf("grounding calls=%d, want %d; output=%v", inv.calls, calls, out)
			}
		})
	}
}

func TestAgentFirstPassCitationCanceled(t *testing.T) {
	state := firstPassState(map[string]any{"id": "r1", "content": "No refunds."})
	ctx, cancel := context.WithCancel(runtime.WithState(t.Context(), state))
	defer cancel()
	withAgentRunner(t, func(context.Context, AgentParam) (*schema.Message, error) {
		cancel()
		return &schema.Message{Role: schema.Assistant, Content: "No refunds[ID:r1]."}, nil
	})
	inv := &groundingTestInvoker{}
	withStubInvoker(t, inv)
	c := NewAgentComponent(AgentParam{ModelID: "stub", Cite: true, UserPrompt: "[ID:r1] No refunds."})
	out, err := c.Invoke(ctx, nil, map[string]any{"cite_first_pass": true})
	if !errors.Is(err, context.Canceled) || out != nil || inv.calls != 0 {
		t.Fatalf("out=%v, err=%v, grounding=%d", out, err, inv.calls)
	}
}

func TestAgentFirstPassCitationScope(t *testing.T) {
	const prompt = "[ID:r1] No refunds."
	const draft = "No refunds[ID:r1]."
	for _, tc := range []struct {
		name      string
		p         AgentParam
		wantCalls int
	}{
		{"cite disabled", AgentParam{}, 0},
		{"no chunks", AgentParam{Cite: true}, 0},
		{"tool", AgentParam{Cite: true, Tools: []string{"Retrieval"}}, 1},
		{"sub-agent tool", AgentParam{Cite: true, SubAgents: []SubAgentTool{{Name: "child"}}}, 1},
		{"MCP", AgentParam{Cite: true, MCP: []any{map[string]any{"mcp_id": "test"}}}, 1},
		{"structured", AgentParam{Cite: true, OutputStructure: map[string]any{"answer": "string"}}, 1},
		{"image", AgentParam{Cite: true, VisualFilesVar: "upload@image"}, 1},
		{"nested", AgentParam{Cite: true}, 1},
		{"source changed", AgentParam{Cite: true}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := runtime.NewCanvasState("returns", "run")
			state.SetVar("upload", "image", "data:image/png;base64,YQ==")
			if tc.name != "no chunks" {
				state.SetRetrievalChunks([]map[string]any{{"id": "r1", "content": "No refunds."}})
			}
			ctx := runtime.WithState(t.Context(), state)
			if tc.name == "nested" {
				ctx = context.WithValue(ctx, subAgentDepthKey{}, 1)
			}
			withAgentRunner(t, func(_ context.Context, p AgentParam) (*schema.Message, error) {
				if tc.name == "source changed" {
					state.SetRetrievalChunks([]map[string]any{{"id": "r1", "content": "Refunds allowed."}})
				} else if strings.Contains(p.SystemPrompt, "[ID:") {
					t.Fatalf("unexpected citation instructions: %q", p.SystemPrompt)
				}
				return &schema.Message{Role: schema.Assistant, Content: draft}, nil
			})
			inv := &groundingTestInvoker{}
			withStubInvoker(t, inv)
			out, err := NewAgentComponent(tc.p).Invoke(ctx, nil, map[string]any{"model_id": "stub", "user_prompt": prompt, "cite_first_pass": true})
			if err != nil || inv.calls != tc.wantCalls {
				t.Fatalf("err=%v, calls=%d, output=%v", err, inv.calls, out)
			}
			if tc.wantCalls == 0 && out["content"] != draft {
				t.Fatalf("unprompted answer changed: %v", out)
			}
		})
	}
}

func TestAgentFirstPassCitationGroundedCode(t *testing.T) {
	const draft = "See ``[ID:example]`` and `line one\n[ID:code]`. Returns[ID:ghost]."
	const grounded = "See ``[ID:example]`` and `line one\n[ID:code]`. Returns[ID:r1]."
	for _, mode := range []string{"stream", "batch", "stream-added-code", "batch-added-code"} {
		t.Run(mode, func(t *testing.T) {
			ctx, visible := firstPassRepairContext(t)
			withAgentRunner(t, func(context.Context, AgentParam) (*schema.Message, error) {
				if strings.HasSuffix(mode, "-added-code") {
					return &schema.Message{Role: schema.Assistant, Content: "Returns[ID:ghost]."}, nil
				}
				return &schema.Message{Role: schema.Assistant, Content: draft}, nil
			})
			const link = ` [**policy**](https://example.org/a(b)/[ID:path] "see [ID:title]")`
			reply := grounded + link + "[ID:unknown](see policy)\n\n> Note[ID:ghost\n> source].\n\n<br>\nEnd[ID:no].\n\nA[ID:ghost\\\nsource]. B[ID:ghost<br>source]. C[ID:ghost\n\nsource]."
			want := grounded + link + "(see policy)\n\n> Note.\n\n<br>\nEnd.\n\nA. B. C."
			if strings.HasPrefix(mode, "stream") {
				withStubInvoker(t, &groundingStreamingInvoker{groundingTestInvoker: groundingTestInvoker{responses: []string{reply}}})
			} else {
				withStubInvoker(t, &stubInvoker{resp: &ChatInvokeResponse{Content: reply}})
			}
			out, err := invokeFirstPassRepair(ctx)
			if err != nil || visible.String() != want || out["content"] != want || out["grounding_status"] != "applied" {
				t.Fatalf("visible=%q, output=%v, err=%v", visible.String(), out, err)
			}
		})
	}
}

func TestAgentFirstPassCitationRepairFailure(t *testing.T) {
	const literal = "See [ID:ref](https://example.org) or `[ID:code]`."
	for _, tc := range []struct{ name, reply, want string }{
		{"mid sentence", "Returns[ID:ghost] in 90 days[ID: r1], with receipt[ID:r1][ID:x].", "Returns in 90 days, with receipt."},
		{"literal", literal + " Returns[ID:ghost].", literal + " Returns."},
		{"double ticks", "Use ``[ID:r1]`` literally[ID:ghost].", "Use ``[ID:r1]`` literally."},
		{"multiline code", "Use `line one\n[ID:r1]` here[ID:ghost].", "Use `line one\n[ID:r1]` here."},
		{"shorter run inside", "Use ``a`[ID:r1]`b`` here[ID:x].", "Use ``a`[ID:r1]`b`` here."},
		{"unmatched opener", "Use `` then `[ID:r1]` here[ID:x].", "Use `` then `[ID:r1]` here."},
		{"long fence", "````\n```\n[ID:r1]\n````\nAnswer[ID:x].", "````\n```\n[ID:r1]\n````\nAnswer."},
		{"tilde fence", "~~~go\n[ID:r1]\n~~~\nAnswer[ID:x].", "~~~go\n[ID:r1]\n~~~\nAnswer."},
		{"escaped tick", "A \\`literal[ID:x] then `[ID:r1]`.", "A \\`literal then `[ID:r1]`."},
		{"indented code", "Example:\n\n    show [ID:r1]\n\nAnswer[ID:x].", "Example:\n\n    show [ID:r1]\n\nAnswer."},
		{"link destination", "See [policy](https://example.org/[ID:ref]) now[ID:ghost].", "See [policy](https://example.org/[ID:ref]) now."},
		{"image title", `View ![](photo[ID:img] "See [ID:ref]") here[ID:ghost].`, `View ![](photo[ID:img] "See [ID:ref]") here.`},
		{"emphasis in marker", "No refunds[ID:_draft_][ID:**ghost**].", "No refunds."},
		{"html block", "<br>\nRefunds[ID:ghost](see policy).", "<br>\nRefunds(see policy)."},
		{"html paragraph", "<p>Refunds[ID:ghost](see policy).</p>", "<p>Refunds(see policy).</p>"},
		{"hard break", "Refunds[ID:ghost\\\nsource].", "Refunds."},
		{"inline html", "Refunds[ID:ghost<br>source].", "Refunds."},
		{"quoted break", "> Refunds[ID:ghost\n> source](see policy).", "> Refunds(see policy)."},
		{"soft break in marker", "No refunds[ID:unknown\nsource].", "No refunds."},
		{"quoted paragraphs", "> Refunds[ID:ghost\n>\n> source].", "> Refunds."},
		{"marker across paragraphs", "[ID:ghost\n\nsource]", ""},
		{"definition between paragraphs", "A[ID:x].\n\n[p]: /[ID:path]\n\nB[ID:y].", "A.\n\n[p]: /[ID:path]\n\nB."},
		{"reference destination", "See [policy][p] now[ID:ghost].\n\n[p]: /[ID:ref]", "See [policy][p] now.\n\n[p]: /[ID:ref]"},
		{"parenthetical prose", "No refunds[ID:ghost](see policy).", "No refunds(see policy)."},
		{"markers only", "[ID:r1] [ID:ghost]", ""},
		{"punctuated marker", "[ID:r1].", ""},
		{"punctuated markers", "[ID:r1]。 [ID:ghost]！", ""},
		{"escaped marker", `Refunds allowed\[ID:0123456789abcdef].`, "Refunds allowed."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, visible := firstPassRepairContext(t)
			withAgentRunner(t, func(context.Context, AgentParam) (*schema.Message, error) {
				return &schema.Message{Role: schema.Assistant, Content: tc.reply}, nil
			})
			inv := &stubInvoker{err: errors.New("repair failed")}
			withStubInvoker(t, inv)
			out, err := invokeFirstPassRepair(ctx)
			if inv.calls != 1 || visible.String() != tc.want {
				t.Fatalf("calls=%d, visible=%q, want %q", inv.calls, visible.String(), tc.want)
			}
			if tc.want == "" {
				if err == nil || out != nil {
					t.Fatalf("marker-only answer returned: %v, %v", out, err)
				}
			} else if err != nil || out["content"] != tc.want || out["grounding_status"] != "error: repair failed" {
				t.Fatalf("output=%v, err=%v", out, err)
			}
		})
	}
}
