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
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/server/config"
	"ragflow/internal/tokenizer"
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

func setupMemoryAnswerChatProvider(t *testing.T, tenantID string) <-chan []modelModule.Message {
	t.Helper()
	t.Setenv("ALLOW_ANY_HOST", "1")
	prompts := make(chan []modelModule.Message, 16)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Messages []modelModule.Message `json:"messages"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Errorf("decode chat request: %v", err)
		}
		prompts <- body.Messages
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"fixture","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"Fixture answer"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(provider.Close)
	extra, err := json.Marshal(map[string]string{"base_url": provider.URL})
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []interface{}{
		&entity.TenantModelProvider{ID: "answer-provider", UserID: tenantID, TenantID: tenantID, ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "answer-instance", ProviderID: "answer-provider", InstanceName: "answer-fixture", APIKey: "fixture-key", Status: "active", Extra: string(extra)},
		&entity.TenantModel{ID: "answer-model", ModelName: "answer-model", ProviderID: "answer-provider", InstanceID: "answer-instance", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
	} {
		if err := dao.DB.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	return prompts
}

func readMemoryAnswerPrompt(t *testing.T, prompts <-chan []modelModule.Message) (string, string) {
	t.Helper()
	select {
	case messages := <-prompts:
		if len(messages) != 2 || messages[0].Role != "system" || messages[1].Role != "user" {
			t.Fatalf("unexpected answer messages: %+v", messages)
		}
		system, systemOK := messages[0].Content.(string)
		user, userOK := messages[1].Content.(string)
		if !systemOK || !userOK {
			t.Fatalf("answer messages are not text: %+v", messages)
		}
		return system, user
	default:
		t.Fatal("the chat provider received no messages")
		return "", ""
	}
}

func TestAnswerMemoryUsesTheSameTemporalDateAsFactRecall(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)
	if err := dao.DB.Model(&entity.Memory{}).Where("id = ?", "mem-owned").
		Update("memory_type", int64(dao.MemoryTypeRaw|dao.MemoryTypeFacts)).Error; err != nil {
		t.Fatalf("enable facts on mem-owned: %v", err)
	}
	prompts := setupMemoryAnswerChatProvider(t, "user-1")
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
		rows, code, err := retrieveMemorySearch(svc, ctx, "mem-owned", MemorySearchRequest{Query: question, Overrides: MemorySearchOverrides{Arms: new("temporal")}, QueryDate: tc.date})
		if err != nil || code != 0 {
			t.Fatalf("Retrieve (%q) returned code %v, error %v", tc.date, code, err)
		}
		answer, err := svc.AnswerMemory(ctx, "mem-owned", &AnswerMemoryRequest{
			Question: question, Arms: "temporal", QueryDate: tc.date, LLMID: "answer-model",
		})
		if err != nil {
			t.Fatalf("AnswerMemory (%q): %v", tc.date, err)
		}
		system, user := readMemoryAnswerPrompt(t, prompts)
		if system != memoryAnswerSystemPrompt || !strings.HasSuffix(user, "\n\nQuestion: "+question) {
			t.Fatalf("unexpected chat messages: system=%q user=%q", system, user)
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
	references, contextText, truncated := memoryAnswerContext(rows, memoryAnswerDefaultMaxTokens, nil, nil)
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
	_, contextText, _ := memoryAnswerContext(rows, memoryAnswerDefaultMaxTokens, nil, nil)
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
	references, _, _ := memoryAnswerContext(rows, memoryAnswerDefaultMaxTokens, nil, nil)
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
	sentence := "Try SQLite.\n" + strings.Repeat("好", 30) + "。"
	turns := []MemoryTurn{
		{CreatedAt: "2026-01-01 10:00:00", UserInput: "  开始\n" + strings.Repeat("问题", 20) + "  ", AgentResponse: prefix + strings.Repeat("尾", 6000)},
		{UserInput: "What next?\nKeep the Agent Response: label.", AgentResponse: sentence},
		{CreatedAt: "2026-01-03 12:00:00", UserInput: "最后一步？", AgentResponse: "运行测试。\n完成。  "},
	}
	raw := renderTranscript(turns)
	turns[0].AgentResponse = prefix + "... [omitted 6000 chars]"
	want := renderTranscript(turns)
	row := map[string]interface{}{"message_type": "raw", "content": raw}
	refs, contextText, truncated := memoryAnswerContext([]map[string]interface{}{row}, memoryAnswerDefaultMaxTokens, nil, nil)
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
		{80, "User Input: test\nAgent Response: a.中文🚀" + strings.Repeat("x", 75) + "... [omitted 425 chars]"},
		{505, raw},
	} {
		refs, rendered, truncated := memoryAnswerContext(rows, 200, &tc.limit, nil)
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
		refs, contextText, truncated := memoryAnswerContext(rows, memoryAnswerDefaultMaxTokens, nil, nil)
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
	refs, context, truncated := memoryAnswerContext(rows, 30, nil, nil)
	if !truncated || len(refs) != 2 || refs[0].MessageID != "fact" || refs[1].MessageID != "obs" {
		t.Fatalf("refs=%+v truncated=%v", refs, truncated)
	}
	if !strings.Contains(context, "[1] key fact") || !strings.Contains(context, "[2] key observation") {
		t.Fatalf("bad context numbering: %s", context)
	}
}

func TestMemoryAnswerContextUsesTokenBudgetAndTruncatesFirstFact(t *testing.T) {
	for _, content := range []string{
		strings.Repeat("Longword English context. ", 20) + "Final English word.",
		strings.Repeat("上海和北京的天气。", 20) + "最后一句。",
	} {
		rows := []map[string]interface{}{
			{"message_id": "raw", "message_type": "raw", "content": content},
			{"message_id": "fact", "message_type": "memory_facts", "content": content},
		}
		want := "[1] " + content + "\nType: memory_facts"
		budget := tokenizer.NumTokensFromString(want)
		refs, rendered, _ := memoryAnswerContext(rows, budget, nil, nil)
		if len(refs) != 1 || refs[0].MessageID != "fact" || refs[0].Text != content || rendered != want {
			t.Fatalf("full context at %d tokens = %q, refs=%+v", budget, rendered, refs)
		}

		const smallBudget = 18
		refs, rendered, truncated := memoryAnswerContext(rows, smallBudget, nil, nil)
		if !truncated || len(refs) != 1 || refs[0].MessageID != "fact" || refs[0].Text == "" ||
			refs[0].Text == content || !strings.HasPrefix(content, refs[0].Text) || !strings.HasPrefix(rendered, "[1] "+refs[0].Text) ||
			!utf8.ValidString(rendered) || tokenizer.NumTokensFromString(rendered) > smallBudget {
			t.Fatalf("truncated context at %d tokens = %q, refs=%+v, truncated=%v", smallBudget, rendered, refs, truncated)
		}
	}
}

func TestMemoryAnswerTokenBudgetHonorsDeploymentLimit(t *testing.T) {
	for _, tc := range []struct{ cap, requested, want int }{
		{0, 0, 4096},
		{0, 20000, 16384},
		{128, -1, 128},
		{128, 20000, 128},
		{128, 64, 64},
	} {
		svc := NewMemoryService(nil, nil, WithMemoryConfig(config.MemoryConfig{Answer: config.MemoryAnswerConfig{MaxContextTokens: tc.cap}}))
		if got := svc.memoryAnswerTokenBudget(tc.requested); got != tc.want {
			t.Errorf("cap=%d request=%d: got %d, want %d", tc.cap, tc.requested, got, tc.want)
		}
	}
}

func TestMemoryAnswerContextRetokenizesShortestFragment(t *testing.T) {
	for _, tc := range []struct {
		text, want string
		budget     int
	}{
		{"ublic long over-budget content and facts", "u", 4},
		{strings.Repeat("𰻞", 20), "𰻞", config.MinMemoryAnswerContextTokens},
	} {
		rows := []map[string]interface{}{{"message_type": "memory_facts", "content": tc.text}}
		refs, rendered, truncated := memoryAnswerContext(rows, tc.budget, nil, nil)
		if !truncated || len(refs) != 1 || !strings.HasPrefix(refs[0].Text, tc.want) ||
			!strings.HasPrefix(rendered, "[1] "+refs[0].Text) || tokenizer.NumTokensFromString(rendered) > tc.budget {
			t.Fatalf("budget=%d refs=%+v context=%q truncated=%v", tc.budget, refs, rendered, truncated)
		}
	}
}

func TestAnswerMemoryCompactsRawOnlyAtRendering(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)
	prompts := setupMemoryAnswerChatProvider(t, "user-1")
	raw := strings.Repeat("原", 1800)
	backend := &armsRecordingEngine{answer: func(*enginetypes.SearchRequest) ([]map[string]interface{}, error) {
		return []map[string]interface{}{
			memoryTestRow("42", raw, "2026-03-01 00:00:00", nil, map[string]interface{}{"message_type": "raw"}),
		}, nil
	}}
	svc := NewMemoryService(dao.DB, backend)
	ctx := serviceTestContext(t, "user-1", "user-1")
	for _, tc := range []struct {
		rawAgentChars *int
		want          string
	}{
		{nil, strings.Repeat("原", 500) + "... [omitted 1300 chars]"},
		{new(600), strings.Repeat("原", 600) + "... [omitted 1200 chars]"},
		{new(0), raw},
	} {
		response, err := svc.AnswerMemory(ctx, "mem-owned", &AnswerMemoryRequest{
			Question: "What was said?", Types: []string{"raw"}, Arms: "bm25", LLMID: "answer-model",
			RawAgentChars: tc.rawAgentChars,
		})
		if err != nil || len(response.BasedOn) != 1 || response.BasedOn[0].Text != tc.want || response.ContextTruncated {
			t.Fatalf("unexpected raw context for limit %v: response=%+v err=%v", tc.rawAgentChars, response, err)
		}
		_, prompt := readMemoryAnswerPrompt(t, prompts)
		if !strings.Contains(prompt, "[1] "+tc.want+"\nType: raw") {
			t.Fatal("the raw reference differs from the rendered row")
		}
	}
}

func TestAnswerMemoryWithoutEvidenceAndInvalidFilters(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)
	backend := &armsRecordingEngine{answer: func(*enginetypes.SearchRequest) ([]map[string]interface{}, error) { return nil, nil }}
	svc := NewMemoryService(dao.DB, backend)
	ctx := serviceTestContext(t, "user-1", "user-1")
	for _, request := range []*AnswerMemoryRequest{
		{Question: "When?", MaxTokens: 1},
		{Question: "When?", MaxTokens: 7},
		{Question: "When?", Types: []string{"RAW"}},
		{Question: "When?", Types: []string{"raw,observation"}},
		{Question: "When?", AsOf: "invalid"},
		{Question: "When?", ValidAtFrom: "invalid"},
		{Question: "When?", ValidAtTo: "invalid"},
	} {
		_, err := svc.AnswerMemory(ctx, "mem-owned", request)
		var coded ErrorCoder
		if !errors.As(err, &coded) || coded.Code() != common.CodeArgumentError {
			t.Fatalf("request %+v: err=%v, want argument error", request, err)
		}
	}
	for _, tc := range []struct{ question, want string }{
		{"是什么时候？", "记忆中没有与此问题相关的记录。"},
		{"When did it happen?", "The memory does not record anything relevant to this question."},
	} {
		got, err := svc.AnswerMemory(ctx, "mem-owned", &AnswerMemoryRequest{Question: tc.question, Arms: "bm25"})
		if err != nil || got.Answer != tc.want || got.ContextTruncated || len(got.BasedOn) != 0 {
			t.Fatalf("unexpected empty answer: %+v (%v)", got, err)
		}
	}
}

type memoryAnswerChunkEngine struct {
	engine.DocEngine
	getChunk func(context.Context, string, string, []string) (interface{}, error)
}

func (e memoryAnswerChunkEngine) GetChunk(ctx context.Context, index, id string, datasets []string) (interface{}, error) {
	return e.getChunk(ctx, index, id, datasets)
}

func TestMemoryAnswerSourceSnippetsLoadEligibleRawOnce(t *testing.T) {
	memory := &entity.Memory{ID: "mem", TenantID: "tenant"}
	calls := make(map[string]int)
	engine := memoryAnswerChunkEngine{getChunk: func(_ context.Context, index, id string, datasets []string) (interface{}, error) {
		if index != MemoryIndexName(memory.TenantID) || !slices.Equal(datasets, []string{memory.ID}) {
			t.Errorf("wrong source location: index=%s datasets=%v", index, datasets)
		}
		calls[id]++
		row := map[string]interface{}{
			"message_type": "raw", "content": "甲上海🚀乙", "valid_at": "2026-01-01 00:00:00", "user_id": "user", "status": true,
		}
		switch id {
		case "mem_2":
			row["status"] = false
		case "mem_3":
			row["forget_at"] = "2026-01-02 00:00:00"
		case "mem_4":
			row["valid_at"] = "2026-02-01 00:00:00"
		case "mem_5":
			return nil, errors.New("source unavailable")
		case "mem_6":
			row["user_id"] = "other"
		case "mem_7":
			row["content"] = strings.Repeat("字", 650)
		case "mem_8":
			row["status"] = 0
		}
		return row, nil
	}}
	validity, err := parseMemoryValidityFilter(map[string]interface{}{"as_of": "2026-01-05 00:00:00"})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewMemoryService(nil, engine)
	lookup := svc.memoryAnswerSnippetLookup(t.Context(), memory, map[string]interface{}{"user_id": "user"}, validity)
	wantSource := func(id string) memoryFactSource {
		return memoryFactSource{RawMessageID: id, StartByte: 1, EndByte: 11}
	}
	evidence := MemoryAnswerReference{Sources: []memoryFactSource{wantSource("100"), {Evidence: "已有原句"}}}
	if got := lookup(evidence); got != "已有原句" || len(calls) != 0 {
		t.Fatalf("stored evidence=%q queried=%v", got, calls)
	}
	for _, tc := range []struct{ id, want string }{
		{"1", "上海"}, {"01", "上海"}, {"2", ""}, {"3", ""}, {"4", ""}, {"5", ""}, {"5", ""}, {"6", ""}, {"8", ""},
	} {
		if got := lookup(MemoryAnswerReference{Sources: []memoryFactSource{wantSource(tc.id)}}); got != tc.want {
			t.Errorf("raw id=%s snippet=%q want=%q", tc.id, got, tc.want)
		}
	}
	if got := lookup(MemoryAnswerReference{SourceID: "7"}); got != strings.Repeat("字", 600) {
		t.Error("source_id fallback did not respect the excerpt limit")
	}
	if got := lookup(MemoryAnswerReference{Sources: []memoryFactSource{wantSource("9")}}); got != "" || len(calls) != 8 || calls["mem_1"] != 1 || calls["mem_5"] != 1 {
		t.Fatalf("lookup cap or deduplication failed: snippet=%q calls=%v", got, calls)
	}
}

func TestMemoryAnswerContextSourceSnippetSharesBudget(t *testing.T) {
	rows := []map[string]interface{}{{"message_type": "memory_facts", "content": "A relevant fact."}}
	lookup := func(MemoryAnswerReference) string { return "相关原文。" }
	base := "[1] A relevant fact.\nType: memory_facts"
	full := base + "\nSource excerpt: 相关原文。"
	for _, tc := range []struct {
		want      string
		snippet   string
		truncated bool
	}{
		{base, "", true},
		{full, "相关原文。", false},
	} {
		budget := tokenizer.NumTokensFromString(tc.want)
		refs, rendered, truncated := memoryAnswerContext(rows, budget, nil, lookup)
		if rendered != tc.want || len(refs) != 1 || refs[0].SourceSnippet != tc.snippet || truncated != tc.truncated {
			t.Fatalf("budget=%d refs=%+v context=%q truncated=%v", budget, refs, rendered, truncated)
		}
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
	references, contextText, truncated := memoryAnswerContext(rows, memoryAnswerDefaultMaxTokens, nil, nil)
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

// TestMemoryAnswerContextPreservesPyFloatScoresAndSessionID pins that Retrieve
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
	references, contextText, truncated := memoryAnswerContext(rows, memoryAnswerDefaultMaxTokens, nil, nil)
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
