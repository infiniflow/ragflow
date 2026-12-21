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
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
)

// TestAnswerMemoryRejectsAMissingQuestion pins the validation order: the
// question is checked before the memory is loaded, so a bad request never
// reaches the database and never costs a model call.
func TestAnswerMemoryRejectsAMissingQuestion(t *testing.T) {
	svc := &MemoryService{}
	cases := []struct {
		name string
		req  *AnswerMemoryRequest
	}{
		{name: "nil request", req: nil},
		{name: "empty question", req: &AnswerMemoryRequest{Question: ""}},
		{name: "blank question", req: &AnswerMemoryRequest{Question: "   \n\t"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.AnswerMemory(context.Background(), "memory-1", tc.req)
			if err == nil {
				t.Fatal("expected an error")
			}
			var coded ErrorCoder
			if !errors.As(err, &coded) {
				t.Fatalf("error %v is not a service.ErrorCoder", err)
			}
			if coded.Code() != common.CodeArgumentError {
				t.Fatalf("code = %d, want %d", coded.Code(), common.CodeArgumentError)
			}
		})
	}
}

// TestAnswerMemoryReportsAMissingChatModel covers the model half of the answer:
// a memory that configured no chat model, and one whose tenant model reference
// is an empty string, both fail as configuration errors instead of calling a
// provider that does not exist.
func TestAnswerMemoryReportsAMissingChatModel(t *testing.T) {
	svc := &MemoryService{}
	empty := ""
	blank := "   "
	memories := []*entity.Memory{
		{ID: "memory-1"},
		{ID: "memory-2", TenantLLMID: &empty},
		{ID: "memory-3", LLMID: blank, TenantLLMID: &empty},
	}
	for _, memory := range memories {
		_, _, err := svc.answerWithChatModel(context.Background(), memory, "", "question?", "", "[1] row")
		if !errors.Is(err, errModelConfigUnavailable) {
			t.Fatalf("memory %s: err = %v, want errModelConfigUnavailable", memory.ID, err)
		}
	}
}

func TestAnswerMemoryUsesTheSameTemporalDateAsFactRecall(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)
	t.Setenv("ALLOW_ANY_HOST", "1")
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.Copy(io.Discard, req.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"fixture","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"Fixture answer"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(provider.Close)
	extra, err := json.Marshal(map[string]string{"base_url": provider.URL})
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []interface{}{
		&entity.TenantModelProvider{ID: "answer-provider", UserID: "user-1", TenantID: "user-1", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "answer-instance", ProviderID: "answer-provider", InstanceName: "answer-fixture", APIKey: "fixture-key", Status: "active", Extra: string(extra)},
		&entity.TenantModel{ID: "answer-model", ModelName: "answer-model", ProviderID: "answer-provider", InstanceID: "answer-instance", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
	} {
		if err := dao.DB.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	backend := &armsRecordingEngine{answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
		if types, _ := req.Filter["message_type"].([]string); slices.Contains(types, memoryTopicsMessageType) {
			return nil, nil
		}
		return []map[string]interface{}{
			memoryTestRow("2", "Newer March evidence", "2026-03-01 00:00:00", nil, nil),
			memoryTestRow("1", "February evidence", "2026-02-01 00:00:00", nil, nil),
		}, nil
	}}
	svc := &MemoryService{memoryDAO: dao.NewMemoryDAO(), db: dao.DB, docEngine: backend}
	ctx := serviceTestContext(t, "user-1", "user-1")
	for _, tc := range []struct {
		date string
		want []string
	}{
		{date: "2026-03-15", want: []string{"1"}},
		{date: "", want: []string{"2", "1"}},
		{date: "invalid", want: []string{"2", "1"}},
	} {
		const question = "What happened last month?"
		rows, code, err := svc.SearchFacts(ctx, "mem-owned", nil, map[string]interface{}{
			"query": question, "arms": "temporal", "query_date": tc.date,
		})
		if err != nil || code != 0 {
			t.Fatalf("SearchFacts (%q) returned code %v, error %v", tc.date, code, err)
		}
		answer, err := svc.AnswerMemory(ctx, "mem-owned", &AnswerMemoryRequest{
			Question: question, Arms: "temporal", QueryDate: tc.date, LLMID: "answer-model",
		})
		if err != nil {
			t.Fatalf("AnswerMemory (%q): %v", tc.date, err)
		}
		var recallIDs, answerIDs []string
		for _, row := range rows {
			recallIDs = append(recallIDs, memoryStringParam(row["message_id"]))
		}
		for _, ref := range answer.BasedOn {
			answerIDs = append(answerIDs, ref.MessageID)
		}
		if !slices.Equal(recallIDs, tc.want) || !slices.Equal(answerIDs, tc.want) {
			t.Fatalf("query_date %q: fact IDs %v, answer IDs %v, want %v", tc.date, recallIDs, answerIDs, tc.want)
		}
	}
}

// TestMemoryAnswerContextRendersRankedRows pins the rendering the model sees:
// recall order preserved, one numbered line per row, with the occurrence window,
// the said clock and the fact type appended where present, and the same fields
// available as citations.
func TestMemoryAnswerContextRendersRankedRows(t *testing.T) {
	rows := []map[string]interface{}{
		{
			"message_id":     "1001",
			"source_id":      "conversation-7",
			"message_type":   "memory_facts",
			"content":        "Alice joined Acme in March 2021.",
			"valid_at":       "2021-03-01T00:00:00Z",
			"occurred_start": "2021-03-01T00:00:00Z",
			"mentioned_at":   "2021-03-02T10:00:00Z",
			"score":          0.91,
			"rerank_score":   0.77,
			"retrieval":      "semantic,bm25",
		},
		{
			"message_id":   "1002",
			"message_type": "observation",
			"content":      "Alice left Acme in June 2023.",
			"mentioned_at": "2021-06-01T00:00:00Z",
			"score":        0.42,
		},
	}
	references, contextText, truncated := memoryAnswerContext(rows, memoryAnswerDefaultMaxTokens, nil)
	if truncated {
		t.Fatal("context should fit in the default budget")
	}
	if len(references) != 2 {
		t.Fatalf("references = %d, want 2", len(references))
	}
	first := references[0]
	if first.MessageID != "1001" || first.SourceID != "conversation-7" || first.MessageType != "memory_facts" {
		t.Fatalf("first reference identity = %+v", first)
	}
	if first.ValidAt != "2021-03-01T00:00:00Z" || first.Score != 0.91 || first.RerankScore != 0.77 {
		t.Fatalf("first reference score/date = %+v", first)
	}
	if first.Arms != "semantic,bm25" {
		t.Fatalf("first reference arms = %q", first.Arms)
	}
	// A row the reranker did not judge keeps a zero rerank score rather than
	// borrowing the fused score.
	if references[1].RerankScore != 0 {
		t.Fatalf("second rerank score = %v, want 0", references[1].RerankScore)
	}

	lines := strings.Split(contextText, "\n")
	// The row renders its statement, the window it occurred in, when it was said
	// and its type, one facet per line: folding them into one line made the model
	// read the date as part of the statement.
	if len(lines) != 7 {
		t.Fatalf("context lines = %d, want 7: %q", len(lines), contextText)
	}
	if lines[0] != "[1] Alice joined Acme in March 2021." {
		t.Fatalf("first line = %q", lines[0])
	}
	if lines[1] != "Occurred: 2021-03-01T00:00:00Z" {
		t.Fatalf("occurred line = %q", lines[1])
	}
	if lines[2] != "Said: 2021-03-02T10:00:00Z" {
		t.Fatalf("said line = %q", lines[2])
	}
	if lines[3] != "Type: memory_facts" {
		t.Fatalf("type line = %q", lines[3])
	}
	// An observation's mentioned_at is the consolidation clock, not the
	// conversation's, so it is not rendered at all.
	if strings.Contains(contextText, "Said: 2021-06-01T00:00:00Z") {
		t.Fatalf("an observation rendered a mentioned_at: %q", contextText)
	}
	if lines[5] != "[2] Alice left Acme in June 2023." || lines[6] != "Type: observation" {
		t.Fatalf("observation lines = %q", lines[5:])
	}
}

// TestMemoryAnswerContextDoesNotFakeOccurredFromValidAt pins the contract that a
// statement with no occurrence window renders no Occurred line: valid_at is when
// the conversation said the statement, so printing it as Occurred made the model
// read the mention clock as the event clock.
func TestMemoryAnswerContextDoesNotFakeOccurredFromValidAt(t *testing.T) {
	rows := []map[string]interface{}{
		{
			"message_id":   "2001",
			"message_type": "memory_facts",
			"content":      "Mason suggested adding a game night on May 11.",
			"valid_at":     "2024-05-03 03:00:28",
			"mentioned_at": "2024-05-03 03:00:28",
		},
	}
	_, contextText, _ := memoryAnswerContext(rows, memoryAnswerDefaultMaxTokens, nil)
	if strings.Contains(contextText, "Occurred:") {
		t.Fatalf("a row without an occurrence window rendered Occurred: %q", contextText)
	}
	if !strings.Contains(contextText, "Said: 2024-05-03 03:00:28") {
		t.Fatalf("the said clock was not rendered: %q", contextText)
	}
}

// TestMemoryAnswerContextPutsStatementsBeforeObservations pins the pool split:
// an observation restates several facts in one sentence, so it follows the
// statements instead of outranking the row that states the asked detail.
func TestMemoryAnswerContextPutsStatementsBeforeObservations(t *testing.T) {
	rows := []map[string]interface{}{
		{"message_id": "1", "message_type": "observation", "content": "The user shipped six features."},
		{"message_id": "2", "message_type": "memory_facts", "content": "The user shipped the billing export."},
		{"message_id": "3", "message_type": "observation", "content": "The user shipped the search rewrite."},
	}
	references, _, _ := memoryAnswerContext(rows, memoryAnswerDefaultMaxTokens, nil)
	if len(references) != 3 {
		t.Fatalf("references = %d, want 3", len(references))
	}
	if references[0].MessageID != "2" {
		t.Fatalf("first reference = %q, want the statement row", references[0].MessageID)
	}
	if references[1].MessageID != "1" || references[2].MessageID != "3" {
		t.Fatalf("observation order = %q, %q, want the recall order kept", references[1].MessageID, references[2].MessageID)
	}
}

func TestMemoryAnswerContextCompactsRawBeforeBudgeting(t *testing.T) {
	prefix := strings.Repeat("中", 499) + "🚀"
	sentence := "Try SQLite.\n" + strings.Repeat("好", 450) + "。"
	turns := []MemoryTurn{
		{CreatedAt: "2026-01-01 10:00:00", UserInput: "  开始\n" + strings.Repeat("问题", 400) + "  ", AgentResponse: prefix + strings.Repeat("尾", 6000)},
		{UserInput: "What next?\nKeep the Agent Response: label.", AgentResponse: sentence + strings.Repeat("x", 200)},
		{CreatedAt: "2026-01-03 12:00:00", UserInput: "最后一步？", AgentResponse: "运行测试。\n完成。  "},
	}
	raw := renderTranscript(turns)
	turns[0].AgentResponse = prefix + "... [omitted 6000 chars]"
	turns[1].AgentResponse = sentence + "... [omitted 200 chars]"
	want := renderTranscript(turns)
	row := map[string]interface{}{"message_type": "raw", "content": raw}
	refs, contextText, truncated := memoryAnswerContext([]map[string]interface{}{row}, memoryAnswerDefaultMaxTokens, nil)
	if truncated || len(refs) != 1 || refs[0].Text != want || !utf8.ValidString(contextText) || contextText != "[1] "+want+"\nType: raw" {
		t.Fatalf("unexpected compact transcript: refs=%d truncated=%v context=%q", len(refs), truncated, contextText)
	}
	if row["content"] != raw {
		t.Fatal("rendering modified the recalled row")
	}
}

func TestMemoryAnswerContextRawAgentChars(t *testing.T) {
	raw := "User Input: test\nAgent Response: a.中文🚀" + strings.Repeat("x", 500)
	rows := []map[string]interface{}{{"message_type": "raw", "content": raw}}
	for _, tc := range []struct {
		limit int
		want  string
	}{
		{0, raw},
		{5, "User Input: test\nAgent Response: a.中文🚀... [omitted 500 chars]"},
		{505, raw},
	} {
		refs, rendered, truncated := memoryAnswerContext(rows, 200, &tc.limit)
		if truncated || len(refs) != 1 || refs[0].Text != tc.want || rendered != "[1] "+tc.want+"\nType: raw" {
			t.Errorf("limit %d: refs=%v rendered=%q truncated=%v", tc.limit, refs, rendered, truncated)
		}
	}
}

func TestMemoryAnswerContextPreservesChunksAndUnrecognizedRaw(t *testing.T) {
	reply := strings.Repeat("文", 500)
	raw := renderTranscript([]MemoryTurn{{UserInput: "hello", AgentResponse: reply + "!"}})
	for _, tc := range []struct{ kind, content string }{
		{memoryTranscriptMessageType, raw},
		{"raw", strings.TrimSuffix(raw, "!")},
		{"raw", "  unstructured\nAgent Response: " + reply + "  "},
		{"raw", "Agent Response: " + reply + "!"},
		{"raw", raw + "\nUser Input: missing reply"},
		{"raw", raw + "\nAgent Response: duplicate"},
	} {
		rows := []map[string]interface{}{{"message_type": tc.kind, "content": tc.content}}
		refs, contextText, truncated := memoryAnswerContext(rows, memoryAnswerDefaultMaxTokens, nil)
		if truncated || len(refs) != 1 || refs[0].Text != tc.content || !strings.Contains(contextText, tc.content) {
			t.Fatalf("changed %s content: %q", tc.kind, contextText)
		}
	}
}

func TestMemoryAnswerContextPrioritizesEvidenceAndSkipsOversizedRows(t *testing.T) {
	rows := []map[string]interface{}{
		{"message_id": "raw", "message_type": "raw", "content": strings.Repeat("x", 300)},
		{"message_id": "large", "message_type": "memory_facts", "content": strings.Repeat("y", 300)},
		{"message_id": "fact", "message_type": "memory_facts", "content": "key fact"},
		{"message_id": "obs", "message_type": "observation", "content": "key observation"},
	}
	refs, context, truncated := memoryAnswerContext(rows, 30, nil)
	if !truncated || len(refs) != 2 || refs[0].MessageID != "fact" || refs[1].MessageID != "obs" {
		t.Fatalf("refs=%+v truncated=%v", refs, truncated)
	}
	if !strings.Contains(context, "[1] key fact") || !strings.Contains(context, "[2] key observation") {
		t.Fatalf("bad context numbering: %s", context)
	}
}

// TestMemoryAnswerContextSkipsEmptyRows pins that a row without text is neither
// cited nor counted against the budget.
func TestMemoryAnswerContextSkipsEmptyRows(t *testing.T) {
	rows := []map[string]interface{}{
		{"message_id": "1001", "content": ""},
		{"message_id": "1002", "content": "  "},
		{"message_id": "1003", "content": "The only fact."},
	}
	references, contextText, truncated := memoryAnswerContext(rows, memoryAnswerDefaultMaxTokens, nil)
	if truncated {
		t.Fatal("empty rows must not consume the budget")
	}
	if len(references) != 1 || references[0].MessageID != "1003" {
		t.Fatalf("references = %+v, want only the last row", references)
	}
	if contextText != "[1] The only fact." {
		t.Fatalf("context = %q, want the empty rows skipped, not numbered", contextText)
	}
}

// TestMemoryArmErrorCarriesAnArgumentCode pins that an unknown arm surfaces as
// a caller mistake, which is what lets the answer endpoint answer 400.
func TestMemoryArmErrorCarriesAnArgumentCode(t *testing.T) {
	err := ValidateMemoryArms("semantic,telepathy")
	if err == nil {
		t.Fatal("expected an error for an unknown arm")
	}
	var coded ErrorCoder
	if !errors.As(err, &coded) {
		t.Fatalf("error %v is not a service.ErrorCoder", err)
	}
	if coded.Code() != common.CodeArgumentError {
		t.Fatalf("code = %d, want %d", coded.Code(), common.CodeArgumentError)
	}
}

// TestMemoryAnswerPromptDistinguishesRecallFromTaskExecution pins that the
// system prompt keeps strict abstention on unrecorded factual history while
// allowing how-to/task requests to execute with stored user preferences.
func TestMemoryAnswerPromptDistinguishesRecallFromTaskExecution(t *testing.T) {
	for _, phrase := range []string{
		"memory does not record it",
		"very first sentence",
		"opening with adjacent facts",
		"guessing",
		"perform a task",
		"never refuse or defer",
		"strictly applying every",
		"Session identifier",
		"direct totals, differences, or spans",
		// The contract reads dates out of the row's own text and keeps Occurred
		// (when it happened) apart from Said (when it was said): the dating
		// clause is pinned by those two halves.
		"Occurred is when it happened",
		"compute spans from Occurred or the text",
		"relative dates via Said",
		"Order by Said",
		"lack of a stored total",
		"chronological ordering lists",
		"requested item count",
		"ask which one is",
	} {
		if !strings.Contains(memoryAnswerSystemPrompt, phrase) {
			t.Fatalf("memoryAnswerSystemPrompt missing expected contract clause %q", phrase)
		}
	}
	for _, banned := range []string{
		"proof method",
		"walkthrough relevant",
		"specific feedback",
		"never done before",
		"concrete record is correct",
		"tree diagrams",
	} {
		if strings.Contains(memoryAnswerSystemPrompt, banned) {
			t.Fatalf("memoryAnswerSystemPrompt contains overfitted clause %q", banned)
		}
	}
}

// TestMemoryAnswerContextPreservesPyFloatScoresAndSessionID pins that SearchFacts
// scores converted to common.PyFloat64 survive into MemoryAnswerReference and
// non-empty session_id values render as explicit Session boundaries.
func TestMemoryAnswerContextPreservesPyFloatScoresAndSessionID(t *testing.T) {
	rows := []map[string]interface{}{
		{
			"message_id":   "2001",
			"session_id":   "conv-s1",
			"message_type": "memory_facts",
			"content":      "Added category column.",
			"score":        common.PyFloat64(0.84),
			"rerank_score": common.PyFloat64(0.93),
		},
		{
			"message_id":   "2002",
			"session_id":   "conv-s2",
			"message_type": "memory_facts",
			"content":      "Added notes column.",
			"score":        common.PyFloat64(0.61),
		},
	}
	references, contextText, truncated := memoryAnswerContext(rows, memoryAnswerDefaultMaxTokens, nil)
	if truncated || len(references) != 2 {
		t.Fatalf("references=%+v truncated=%v", references, truncated)
	}
	if references[0].Score != 0.84 || references[0].RerankScore != 0.93 || references[0].SessionID != "conv-s1" {
		t.Fatalf("first reference = %+v", references[0])
	}
	if references[1].Score != 0.61 || references[1].RerankScore != 0 || references[1].SessionID != "conv-s2" {
		t.Fatalf("second reference = %+v", references[1])
	}
	if !strings.Contains(contextText, "Session: conv-s1\nType: memory_facts") || !strings.Contains(contextText, "Session: conv-s2\nType: memory_facts") {
		t.Fatalf("expected Session lines in context: %q", contextText)
	}
}
