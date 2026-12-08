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
	"fmt"
	"strings"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/permission"
)

// memoryAnswerRequestError marks a caller mistake in an answer request, so the
// handler can answer 400 instead of blaming the server.
type memoryAnswerRequestError struct{ message string }

func (e *memoryAnswerRequestError) Error() string { return e.message }

// Code makes the request error a service.ErrorCoder, which is how the handler
// picks the application code.
func (e *memoryAnswerRequestError) Code() common.ErrorCode { return common.CodeArgumentError }

// AnswerMemoryRequest asks one question of one memory.
//
// The shape follows how hindsight's recall is actually benchmarked: recall the
// rows the bank holds, cut them to a token budget, and let a chat model answer
// from those rows alone. There is no tool loop and no second retrieval inside the
// answer — what the caller gets is the same rows a recall would return, in the
// same order, plus the sentence they support.
type AnswerMemoryRequest struct {
	// Question is the only required field.
	Question string `json:"question" binding:"required"`
	// TopN bounds how many rows are considered. Defaults to 8.
	TopN int `json:"top_n"`
	// MaxTokens is the context budget handed to the answer model, in tokens.
	// Defaults to 4096, the budget hindsight's quality benchmark uses. Rows are
	// taken in ranked order until the budget is spent; whatever does not fit is
	// reported through ContextTruncated rather than silently dropped.
	MaxTokens int `json:"max_tokens"`
	// QueryDate anchors relative times ("last March") to a date instead of today.
	// It is also what the temporal arm and the validity filter read.
	QueryDate string `json:"query_date"`
	// LLMID overrides the memory's own chat model for this answer. Extraction and
	// answering are deliberately separable: a memory may be extracted by one model
	// and asked by another.
	LLMID string `json:"llm_id"`
	// Arms restricts recall to a subset ("semantic,bm25,graph,temporal").
	Arms string `json:"arms"`
	// FactTraceID correlates the retrieval trace with the HTTP request.
	FactTraceID string `json:"-"`
}

// MemoryAnswerReference is one row the answer was built from, so the caller can
// show or cite it.
type MemoryAnswerReference struct {
	// MessageID identifies the recalled row. It stays a string on purpose: the
	// ids are minted as 64-bit values, and a JSON number would lose digits past
	// 2^53 for any caller that parses it as a float.
	MessageID string `json:"message_id,omitempty"`
	// SourceID is the conversation message the row was extracted from, which is
	// what a citation opens.
	SourceID    string             `json:"source_id,omitempty"`
	SessionID   string             `json:"session_id,omitempty"`
	MessageType string             `json:"message_type,omitempty"`
	Text        string             `json:"text"`
	ValidAt     string             `json:"valid_at,omitempty"`
	Score       float64            `json:"score"`
	RerankScore float64            `json:"rerank_score,omitempty"`
	Arms        string             `json:"retrieval,omitempty"`
	Sources     []memoryFactSource `json:"sources,omitempty"`
}

// AnswerMemoryResponse is the answer plus what it was built from.
type AnswerMemoryResponse struct {
	Answer string `json:"answer"`
	// BasedOn is the truncated context, in the order the model saw it.
	BasedOn []MemoryAnswerReference `json:"based_on"`
	// ContextTruncated reports that rows were left out for the budget, which is
	// what turns "the memory did not say" into "the budget did not include it".
	ContextTruncated bool `json:"context_truncated"`
	// Usage is the answer model's token usage when the provider reports it.
	Usage *modelModule.TokenUsage `json:"usage,omitempty"`
}

const (
	// memoryAnswerDefaultTopN is how many rows a question considers.
	memoryAnswerDefaultTopN = 8
	// memoryAnswerDefaultMaxTokens is hindsight's recall budget in its quality
	// benchmark; a bigger question can ask for more.
	memoryAnswerDefaultMaxTokens = 4096
	// memoryAnswerCharsPerToken converts the token budget into the character cap
	// used to cut the context. Rough on purpose: memory rows are short and the
	// endpoint has no tokenizer on this path, and the number is only used to stop
	// a pathological context, not to be exact.
	memoryAnswerCharsPerToken = 4
	// memoryAnswerMaxRows caps how many rows TopN may request.
	memoryAnswerMaxRows = 100
)

// memoryAnswerSystemPrompt is the answering contract. It separates factual/history
// recall (strictly grounded in the recalled rows with no fabrication) from
// open-ended task/how-to/recommendation requests (completed directly while
// applying stored user preferences, constraints, and formatting rules).
const memoryAnswerSystemPrompt = `You answer a question using what a memory bank has stored about a user and their conversations.

Rules:
- For questions about past facts, personal background, prior projects, events, dates, counts,
  specific criteria, or what was previously said or done, rely strictly on the memory rows given
  below. Match the meaning of recorded evidence that directly answers the question rather than
  requiring identical phrasing (for example, report a recorded proof method or walkthrough relevant
  to the topic), without adding unrecorded facts, substituting adjacent facts, or guessing.
- If the rows do not record that fact or history, state in your very first sentence that the
  memory does not record it. Absence of evidence is an answer; inventing one is not. When rows only give
  adjacent context (usage, scores, outcomes, or current work) without the asked detail (e.g.,
  rationale, specific feedback, evaluation conclusions, or prior projects), state that gap up front
  rather than opening with adjacent facts; mention related context only afterward.
- When the question asks you to perform a task, implement something, explain how to do something
  ("how do I..."), walk through a solution, or recommend tools/designs rather than recalling a past
  fact, never refuse or defer with "the memory does not record..." or "if you'd like, I can...".
  Provide the full solution or step-by-step explanation directly using standard domain knowledge
  (even if the memory only mentions related numbers or partial examples), and strictly apply every
  relevant preference, constraint, tool, version, and presentation format recorded or demonstrated
  in the memory rows (such as syntax-highlighted code blocks, sequential step breakdowns, concrete
  examples, or visual aids like text/ASCII tree diagrams).
- Rows may carry dates and a Session identifier. Convert relative statements into absolute dates,
  compare dates numerically for order, and compute direct totals, differences, or spans (such as
  days/weeks or "how many more") from recorded facts instead of refusing.
- For counting questions, never refuse for lack of a stored total: list the distinct recorded items
  (using Session and context to merge duplicates while keeping distinct cross-session items) and
  count each once.
- A row's Occurred window is when it happened; its Mentioned date is when the conversation said
  it. Two rows about the same thing are ordered by Mentioned, and a span is computed from Occurred.
- When the question asks what is true now and rows state different values for the same facet, give
  the newest value and say the older one is history.
- When the question asks about a past moment, or about what was said, planned or asked for, report
  each value with its date instead of keeping only the newest one.
- When a denial and a claim conflict without clear Mentioned order, say the memory is inconsistent
  and quote both details; if concrete records (actions, progress, or outcomes) oppose a broad
  "never done before" denial, state the concrete record is correct (superseding the denial), and
  only ask which one is correct if both sides are equally specific.
- Answer in the language of the question; keep direct answers concise, but for summaries or
  overviews be thorough and preserve every specific method, comparison, name, date, number, and
  technical detail.`

// AnswerMemory answers one question from one memory: four-arm recall, the
// memory's reranker, a token budget, and one chat completion.
func (s *MemoryService) AnswerMemory(ctx context.Context, memoryID string, req *AnswerMemoryRequest) (*AnswerMemoryResponse, error) {
	if req == nil {
		return nil, &memoryAnswerRequestError{message: "memory: answer request is required"}
	}
	question := strings.TrimSpace(req.Question)
	if question == "" {
		return nil, &memoryAnswerRequestError{message: "memory: `question` is required"}
	}
	memory, err := s.memoryWithAccess(ctx, memoryID, permission.OperationRead)
	if err != nil {
		return nil, err
	}
	if err := ValidateMemoryArms(req.Arms); err != nil {
		return nil, err
	}

	topN := req.TopN
	if topN <= 0 {
		topN = memoryAnswerDefaultTopN
	}
	if topN > memoryAnswerMaxRows {
		topN = memoryAnswerMaxRows
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = memoryAnswerDefaultMaxTokens
	}

	params := map[string]interface{}{"query": question, "top_n": topN, "fact_trace_id": req.FactTraceID}
	if arms := strings.TrimSpace(req.Arms); arms != "" {
		params["arms"] = arms
	}
	if queryDate := strings.TrimSpace(req.QueryDate); queryDate != "" {
		params["query_date"] = queryDate
	}
	rows, code, err := s.SearchFacts(ctx, memoryID, map[string]interface{}{}, params)
	if err != nil {
		return nil, err
	}
	if code != 0 && len(rows) == 0 {
		return nil, fmt.Errorf("memory: recall failed with code %d", code)
	}

	references, contextText, truncated := memoryAnswerContext(rows, maxTokens)
	writeMemoryAnswerTrace(req.FactTraceID, rows, references, maxTokens, truncated)
	response := &AnswerMemoryResponse{
		BasedOn:          references,
		ContextTruncated: truncated,
	}
	if len(references) == 0 {
		// Nothing recalled: answering anyway would let the model fill the gap from
		// its own knowledge, which is exactly what this endpoint must not do.
		response.Answer = "The memory does not record anything relevant to this question."
		return response, nil
	}

	answer, usage, err := s.answerWithChatModel(ctx, memory, req.LLMID, question, strings.TrimSpace(req.QueryDate), contextText)
	if err != nil {
		return nil, err
	}
	response.Answer = answer
	response.Usage = usage
	return response, nil
}

// memoryAnswerContext renders the recalled rows into the model's context under a
// character budget, in the order recall produced (the reranker's order).
//
// Facts are rendered before consolidated observations and raw passages: an observation
// restates several facts in one sentence, so it reads as a summary of the page
// rather than as evidence for one detail the question asks about. Within each
// group the recall order is kept.
func memoryAnswerContext(rows []map[string]interface{}, maxTokens int) ([]MemoryAnswerReference, string, bool) {
	budget := maxTokens * memoryAnswerCharsPerToken
	facts, observations, passages := partitionMemoryAnswerRows(rows)
	references := make([]MemoryAnswerReference, 0, len(rows))
	var rendered strings.Builder
	truncated := false
	index := 0
	for _, group := range [][]map[string]interface{}{facts, observations, passages} {
		for _, row := range group {
			text := strings.TrimSpace(memoryStringParam(row["content"]))
			if text == "" {
				continue
			}
			line := fmt.Sprintf("[%d] %s\n", index+1, text)
			// Occurred answers "when did it happen"; Mentioned answers "when was
			// it said". They are separate lines because a row can carry both and
			// conflating them made every observation look like the newest
			// statement. Old rows only have valid_at/invalid_at, which are the
			// same window when occurred_* was not written yet.
			occurredStart := memoryAnswerOccurredStart(row)
			occurredEnd := memoryAnswerOccurredEnd(row)
			if occurredStart != "" || occurredEnd != "" {
				line += "Occurred: " + occurredSpan(occurredStart, occurredEnd) + "\n"
			}
			// An observation's mentioned_at is when the consolidator rewrote it,
			// not when the conversation said it, so it would order the row as the
			// newest statement. Only statements carry a usable mentioned_at.
			mentionedAt := strings.TrimSpace(memoryStringParam(row["mentioned_at"]))
			if mentionedAt != "" && !strings.EqualFold(memoryStringParam(row["message_type"]), memoryObservationType) {
				line += "Mentioned: " + mentionedAt + "\n"
			}
			sessionID := strings.TrimSpace(memoryStringParam(row["session_id"]))
			if sessionID != "" {
				line += "Session: " + sessionID + "\n"
			}
			if typeName := strings.TrimSpace(memoryStringParam(row["message_type"])); typeName != "" {
				line += "Type: " + typeName + "\n"
			}
			line += "\n"
			if rendered.Len()+len(line) > budget {
				truncated = true
				continue
			}
			index++
			rendered.WriteString(line)
			reference := MemoryAnswerReference{
				MessageID:   strings.TrimSpace(memoryStringParam(row["message_id"])),
				SourceID:    strings.TrimSpace(memoryStringParam(row["source_id"])),
				SessionID:   sessionID,
				MessageType: strings.TrimSpace(memoryStringParam(row["message_type"])),
				Text:        text,
				ValidAt:     strings.TrimSpace(memoryStringParam(row["valid_at"])),
				Score:       memoryNumberParam(row["score"]),
				Arms:        strings.TrimSpace(memoryStringParam(row["retrieval"])),
			}
			if sources, ok := row["sources"].([]memoryFactSource); ok {
				reference.Sources = sources
			}
			if reranked, ok := row["rerank_score"]; ok {
				reference.RerankScore = memoryNumberParam(reranked)
			}
			references = append(references, reference)
		}
	}
	return references, strings.TrimSpace(rendered.String()), truncated
}

// partitionMemoryAnswerRows places compact evidence ahead of long raw passages.
// Retrieval order is preserved within each type group.
func partitionMemoryAnswerRows(rows []map[string]interface{}) (facts, observations, passages []map[string]interface{}) {
	for _, row := range rows {
		switch strings.ToLower(memoryStringParam(row["message_type"])) {
		case "memory_facts":
			facts = append(facts, row)
		case memoryObservationType:
			observations = append(observations, row)
		default:
			passages = append(passages, row)
		}
	}
	return
}

// memoryAnswerOccurredStart reads the event's start, falling back to valid_at
// for rows written before the occurrence window had its own column.
func memoryAnswerOccurredStart(row map[string]interface{}) string {
	if start := strings.TrimSpace(memoryStringParam(row["occurred_start"])); start != "" {
		return start
	}
	return strings.TrimSpace(memoryStringParam(row["valid_at"]))
}

// memoryAnswerOccurredEnd reads the event's end, falling back to invalid_at for
// rows written before the occurrence window had its own column.
func memoryAnswerOccurredEnd(row map[string]interface{}) string {
	if end := strings.TrimSpace(memoryStringParam(row["occurred_end"])); end != "" {
		return end
	}
	return strings.TrimSpace(memoryStringParam(row["invalid_at"]))
}

// occurredSpan renders a window ("A to B") or a single instant.
func occurredSpan(start, end string) string {
	if start == "" {
		return end
	}
	if end == "" || end == start {
		return start
	}
	return start + " to " + end
}

// answerWithChatModel runs the one completion the answer needs, on the memory's
// chat model unless the request named another.
func (s *MemoryService) answerWithChatModel(ctx context.Context, memory *entity.Memory, overrideLLM, question, queryDate, contextText string) (string, *modelModule.TokenUsage, error) {
	llmRef := strings.TrimSpace(overrideLLM)
	if llmRef == "" {
		llmRef = strings.TrimSpace(memory.LLMID)
		if memory.TenantLLMID != nil && strings.TrimSpace(*memory.TenantLLMID) != "" {
			llmRef = strings.TrimSpace(*memory.TenantLLMID)
		}
	}
	if llmRef == "" {
		return "", nil, fmt.Errorf("%w: memory %s has no chat model", errModelConfigUnavailable, memory.ID)
	}

	systemPrompt := memoryAnswerSystemPrompt
	if memory.SystemPrompt != nil && strings.TrimSpace(*memory.SystemPrompt) != "" {
		// An operator's mission rides along, but it cannot outrank the grounding
		// rules above: a memory config must not turn this into a chat endpoint.
		systemPrompt += "\n\nWhat this memory is for:\n" + strings.TrimSpace(*memory.SystemPrompt)
	}
	dateLine := time.Now().Format("Monday, January 2, 2006")
	if queryDate != "" {
		dateLine = queryDate
	}
	userPrompt := fmt.Sprintf("Question date: %s\n\nMemory rows:\n%s\n\nQuestion: %s", dateLine, contextText, question)

	messages := []modelModule.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userPrompt},
	}
	temperature := 0.0
	config := &modelModule.ChatConfig{Temperature: &temperature}

	answer := ""
	var usage *modelModule.TokenUsage
	var callErr error
	for attempt := 0; attempt < memoryChatAttempts; attempt++ {
		answer, usage = "", nil
		callErr = dao.InvokeWithGroupFailover(ctx, s.db, memory.TenantID, entity.ModelTypeChat, llmRef,
			func(ctx context.Context) (*modelModule.ChatModel, error) {
				return NewModelFactory().NewChatModel(permission.WithTenantID(ctx, memory.TenantID), llmRef)
			}, nil,
			func(ctx context.Context, chatModel *modelModule.ChatModel) error {
				resp, err := chatModel.ChatWithMessages(ctx, messages, config, nil)
				if err != nil {
					return err
				}
				if resp == nil || resp.Answer == nil || strings.TrimSpace(*resp.Answer) == "" {
					return fmt.Errorf("%w: answer is empty", errMemoryChatCall)
				}
				answer = *resp.Answer
				usage = resp.Usage
				return nil
			}, func(m *modelModule.ChatModel) string { return m.ModelID },
			AuxChatFailoverCanRetry)
		if callErr == nil {
			return answer, usage, nil
		}
		if attempt+1 == memoryChatAttempts || !memoryChatTransient(callErr) {
			break
		}
		select {
		case <-ctx.Done():
			return "", nil, ctx.Err()
		case <-time.After(time.Duration(2<<attempt) * time.Second):
		}
	}
	return "", nil, callErr
}
