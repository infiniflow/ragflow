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
	"unicode/utf8"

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
	MaxTokens     int  `json:"max_tokens"`
	RawAgentChars *int `json:"raw_agent_chars,omitempty"`
	// QueryDate anchors relative times ("last March") to a date instead of today.
	// The Temporal arm uses an explicit date to resolve supported relative periods.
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
- For questions about past facts, events, dates, counts, or prior statements and actions, rely
  strictly on the memory rows below. Match the meaning of evidence that directly answers the
  question rather than exact phrasing, without adding unrecorded facts, substituting adjacent
  facts, or guessing.
- If the rows do not record that fact or history, state in your very first sentence that the
  memory does not record it. Absence of evidence is an answer; inventing one is not. When rows
  give only adjacent context without the asked detail, state that gap up front rather than
  opening with adjacent facts; mention related context only afterward.
- When the question asks you to perform a task, implement something, explain how to do something,
  or recommend an approach rather than recalling a past fact, never refuse or defer with "the
  memory does not record..." or "if you'd like, I can...". Provide a complete answer using
  standard domain knowledge while strictly applying every relevant preference, constraint,
  tool, version, and presentation format recorded in the memory rows.
- Rows may carry dates and a Session identifier. Convert relative statements into absolute dates,
  compare dates numerically for order, and compute direct totals, differences, or spans (such as
  days/weeks or "how many more") from recorded facts instead of refusing.
- For counting questions, never refuse for lack of a stored total: list the distinct recorded items
  (using Session and context to merge duplicates while keeping distinct cross-session items) and
  count each once.
- Occurred is when it happened (a "(stated)" suffix: read from the row's wording); Said is when
  it was said. Order by Said; compute spans from Occurred or the text, not Said; relative dates via Said.
- When the question asks what is true now and rows state different values for the same facet, give
  the newest value and say the older one is history.
- When the question asks about a past moment, or about what was said, planned or asked for, report
  each value with its date instead of keeping only the newest one.
- When a denial and a claim about the same topic conflict without clear Said order, say the
  memory is inconsistent, quote both statements, and ask which one is correct without silently
  picking a side.
- Answer in the language of the question; keep direct answers concise, but for summaries, overviews,
  or chronological ordering lists be thorough and preserve specific names, advice, actions,
  comparisons, dates, numbers, and technical details while obeying any requested item count.`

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

	references, contextText, truncated := memoryAnswerContext(rows, maxTokens, req.RawAgentChars)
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
func memoryAnswerContext(rows []map[string]interface{}, maxTokens int, rawAgentChars *int) ([]MemoryAnswerReference, string, bool) {
	replyLimit := 500
	if rawAgentChars != nil {
		replyLimit = *rawAgentChars
	}
	budget := maxTokens * memoryAnswerCharsPerToken
	facts, observations, passages := partitionMemoryAnswerRows(rows)
	references := make([]MemoryAnswerReference, 0, len(rows))
	var rendered strings.Builder
	truncated := false
	index := 0
	for _, group := range [][]map[string]interface{}{facts, observations, passages} {
		for _, row := range group {
			content := memoryStringParam(row["content"])
			text := strings.TrimSpace(content)
			if text == "" {
				continue
			}
			typeName := strings.TrimSpace(memoryStringParam(row["message_type"]))
			if typeName == "raw" {
				text = compactMemoryTranscript(content, replyLimit)
			}
			line := fmt.Sprintf("[%d] %s\n", index+1, text)
			// Occurred answers "when did it happen"; Said answers "when was it
			// said". They stay separate lines because a row can carry both, and
			// conflating them made the model read the conversation clock as the
			// event clock. When the extractor stored no window, the row's own
			// "| When:" wording is read back as a stated date; valid_at still
			// never stands in for an event date.
			occurredStart := memoryAnswerOccurredStart(row)
			occurredEnd := memoryAnswerOccurredEnd(row)
			statedSuffix := ""
			if occurredStart == "" && occurredEnd == "" {
				// Rows compiled before the stated-date pass carry their day only in
				// the "| When:" facet. Reading it here gives the answer the event
				// time the extractor did not store, without rewriting the memory.
				// The suffix keeps the provenance visible: a date read back from the
				// row's wording is not the same evidence as one the extractor named.
				if statedStart, statedEnd := memoryAnswerStatedWindow(row); statedStart != "" {
					occurredStart, occurredEnd = statedStart, statedEnd
					statedSuffix = " (stated)"
				}
			}
			// An observation's mentioned_at is when the consolidator rewrote it,
			// not when the conversation said it, so it would order the row as the
			// newest statement. Only statements carry a usable mentioned_at.
			mentionedAt := strings.TrimSpace(memoryStringParam(row["mentioned_at"]))
			if occurredStart != "" || occurredEnd != "" {
				line += "Occurred: " + occurredSpan(occurredStart, occurredEnd) + statedSuffix + "\n"
			}
			if mentionedAt != "" && !strings.EqualFold(memoryStringParam(row["message_type"]), memoryObservationType) {
				line += "Said: " + mentionedAt + "\n"
			}
			sessionID := strings.TrimSpace(memoryStringParam(row["session_id"]))
			if sessionID != "" {
				line += "Session: " + sessionID + "\n"
			}
			if typeName != "" {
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
				MessageType: typeName,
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

func compactMemoryTranscript(raw string, limit int) string {
	if limit <= 0 || len(raw) <= limit {
		return raw
	}
	const (
		timestamp = "Conversation time: "
		user      = "User Input: "
		agent     = "Agent Response: "
	)
	var out strings.Builder
	var field string
	pos, replyStart := 0, 0
	for line := range strings.Lines(raw) {
		isTime, isUser := strings.HasPrefix(line, timestamp), strings.HasPrefix(line, user)
		if field == agent && (isTime || isUser) {
			out.WriteString(compactMemoryReply(raw[replyStart:pos-1], limit))
			out.WriteByte('\n')
			field = ""
		}
		switch {
		case isTime && field == "":
			field = timestamp
		case isUser && (field == "" || field == timestamp):
			field = user
		case strings.HasPrefix(line, agent):
			if field != user {
				return raw
			}
			field = agent
			replyStart = pos + len(agent)
			out.WriteString(agent)
		case isTime || isUser || field == "" || field == timestamp:
			return raw
		}
		if field != agent {
			out.WriteString(line)
		}
		pos += len(line)
	}
	if field != agent {
		return raw
	}
	out.WriteString(compactMemoryReply(raw[replyStart:], limit))
	return out.String()
}

func compactMemoryReply(reply string, limit int) string {
	count, boundary := 0, 0
	for i, r := range reply {
		if count == limit {
			if boundary > 0 {
				i = boundary
			}
			return fmt.Sprintf("%s... [omitted %d chars]", reply[:i], utf8.RuneCountInString(reply[i:]))
		}
		count++
		if count >= limit-min(100, limit/5) && strings.ContainsRune("\n.!?。！？", r) {
			boundary = i + utf8.RuneLen(r)
		}
	}
	return reply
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

// memoryAnswerOccurredStart reads the event's own start. A row without an
// occurrence window returns "", because valid_at is when the statement was said
// or became true, not when the event happened.
func memoryAnswerOccurredStart(row map[string]interface{}) string {
	return strings.TrimSpace(memoryStringParam(row["occurred_start"]))
}

// memoryAnswerOccurredEnd reads the event's own end, and stays empty when the
// row has none: an open-ended event must not borrow invalid_at.
func memoryAnswerOccurredEnd(row map[string]interface{}) string {
	return strings.TrimSpace(memoryStringParam(row["occurred_end"]))
}

// memoryAnswerStatedWindow reads the event day a fact's own wording states,
// for rows stored before the compile-time stated-date pass filled occurred_*.
// It reads only the "| When:" facet, never the statement: a plan that mentions
// a day ("let us meet on March 30") must not become the day it happened.
func memoryAnswerStatedWindow(row map[string]interface{}) (string, string) {
	content := memoryStringParam(row["content"])
	const marker = " | When: "
	idx := strings.Index(content, marker)
	if idx < 0 {
		return "", ""
	}
	value := content[idx+len(marker):]
	if end := strings.Index(value, " | "); end >= 0 {
		value = value[:end]
	}
	reference := memoryAnswerReferenceTime(row)
	if reference.IsZero() {
		return "", ""
	}
	start, end, ok := parseMemoryStatedWindow(value, reference)
	if !ok || start == "" {
		return "", ""
	}
	return start, end
}

// memoryAnswerReferenceTime is the row's own conversation clock: the year a
// year-less "When" date resolves against, and the bound for a date stated after
// the turn that mentions it.
func memoryAnswerReferenceTime(row map[string]interface{}) time.Time {
	for _, field := range []string{"mentioned_at", "valid_at"} {
		value := strings.TrimSpace(memoryStringParam(row[field]))
		if value == "" {
			continue
		}
		if parsed, err := time.ParseInLocation(memoryTimeLayout, value, time.Local); err == nil {
			return parsed
		}
	}
	return time.Time{}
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
