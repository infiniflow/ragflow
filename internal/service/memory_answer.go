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
	"unicode"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/permission"
	"ragflow/internal/server/config"
	"ragflow/internal/tokenizer"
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
// The answer uses one ranked recall, a context token budget, and a chat
// completion grounded in the selected rows.
type AnswerMemoryRequest struct {
	// Question is the only required field.
	Question string `json:"question" binding:"required"`
	// TopN bounds how many rows are considered. Defaults to 8.
	TopN int `json:"top_n"`
	// MaxTokens is the context budget handed to the answer model, in tokens.
	// Defaults to 4096 and is capped by the deployment limit. Positive
	// values must be at least config.MinMemoryAnswerContextTokens.
	MaxTokens             int      `json:"max_tokens"`
	RawAgentChars         *int     `json:"raw_agent_chars,omitempty"`
	IncludeSourceSnippets bool     `json:"include_source_snippets,omitempty"`
	AgentID               string   `json:"agent_id,omitempty"`
	SessionID             string   `json:"session_id,omitempty"`
	UserID                string   `json:"user_id,omitempty"`
	AsOf                  string   `json:"as_of,omitempty"`
	ValidAtFrom           string   `json:"valid_at_from,omitempty"`
	ValidAtTo             string   `json:"valid_at_to,omitempty"`
	Types                 []string `json:"types,omitempty"`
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
	SourceID      string             `json:"source_id,omitempty"`
	SessionID     string             `json:"session_id,omitempty"`
	MessageType   string             `json:"message_type,omitempty"`
	Text          string             `json:"text"`
	ValidAt       string             `json:"valid_at,omitempty"`
	Score         float64            `json:"score"`
	RerankScore   float64            `json:"rerank_score,omitempty"`
	Arms          string             `json:"retrieval,omitempty"`
	Sources       []memoryFactSource `json:"sources,omitempty"`
	SourceSnippet string             `json:"source_snippet,omitempty"`
}

// AnswerMemoryResponse is the answer plus what it was built from.
type AnswerMemoryResponse struct {
	Answer string `json:"answer"`
	// BasedOn is the truncated context, in the order the model saw it.
	BasedOn []MemoryAnswerReference `json:"based_on"`
	// ContextTruncated reports that the budget omitted or shortened context.
	ContextTruncated bool `json:"context_truncated"`
	// Usage is the answer model's token usage when the provider reports it.
	Usage *modelModule.TokenUsage `json:"usage,omitempty"`
}

const (
	// memoryAnswerDefaultTopN is how many rows a question considers.
	memoryAnswerDefaultTopN = 8
	// memoryAnswerDefaultMaxTokens is the default context budget for a request.
	memoryAnswerDefaultMaxTokens     = 4096
	memoryAnswerDefaultRawAgentChars = 500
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
	if req.MaxTokens > 0 && req.MaxTokens < config.MinMemoryAnswerContextTokens {
		return nil, &memoryAnswerRequestError{message: fmt.Sprintf("max_tokens must be at least %d when positive", config.MinMemoryAnswerContextTokens)}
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
	maxTokens := s.memoryAnswerTokenBudget(req.MaxTokens)
	filter := map[string]interface{}{
		"agent_id":     strings.TrimSpace(req.AgentID),
		"session_id":   strings.TrimSpace(req.SessionID),
		"user_id":      strings.TrimSpace(req.UserID),
		"message_type": req.Types,
	}
	params := map[string]interface{}{
		"query":                   question,
		"top_n":                   topN,
		"fact_trace_id":           req.FactTraceID,
		"arms":                    req.Arms,
		"query_date":              req.QueryDate,
		"as_of":                   req.AsOf,
		"valid_at_from":           req.ValidAtFrom,
		"valid_at_to":             req.ValidAtTo,
		"raw_agent_chars":         0, // Apply the answer's compression during rendering.
		"include_source_snippets": req.IncludeSourceSnippets,
	}
	validity, err := parseMemoryValidityFilter(params)
	if err != nil {
		return nil, &memoryAnswerRequestError{message: err.Error()}
	}
	rows, code, err := s.SearchFacts(ctx, memoryID, filter, params)
	if err != nil {
		if code == common.CodeArgumentError {
			return nil, &memoryAnswerRequestError{message: err.Error()}
		}
		return nil, err
	}
	if code != 0 && len(rows) == 0 {
		return nil, fmt.Errorf("memory: recall failed with code %d", code)
	}

	var sourceSnippet func(MemoryAnswerReference) string
	if req.IncludeSourceSnippets {
		sourceSnippet = s.memoryAnswerSnippetLookup(ctx, memory, filter, validity)
	}
	references, contextText, truncated := memoryAnswerContext(rows, maxTokens, req.RawAgentChars, sourceSnippet)
	writeMemoryAnswerTrace(req.FactTraceID, rows, references, maxTokens, truncated)
	response := &AnswerMemoryResponse{
		BasedOn:          references,
		ContextTruncated: truncated,
	}
	if len(references) == 0 {
		response.Answer = memoryAnswerEmptyContextMessage(question, truncated)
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

func (s *MemoryService) memoryAnswerTokenBudget(requested int) int {
	limit := s.answerConfig.MaxContextTokens
	if limit <= 0 {
		limit = config.DefaultMemoryAnswerMaxContextTokens
	}
	if requested <= 0 {
		requested = memoryAnswerDefaultMaxTokens
	}
	return min(requested, limit)
}

func memoryAnswerEmptyContextMessage(question string, truncated bool) string {
	chinese := strings.ContainsFunc(question, func(r rune) bool { return unicode.Is(unicode.Han, r) })
	if truncated {
		if chinese {
			return "记忆上下文的 token 预算过小，无法放入检索到的记录。"
		}
		return "The memory context budget is too small to include a retrieved row."
	}
	if chinese {
		return "记忆中没有与此问题相关的记录。"
	}
	return "The memory does not record anything relevant to this question."
}

// memoryAnswerContext keeps facts ahead of observations and other passages.
// Whole rows are selected in recall order within each group.
func memoryAnswerContext(rows []map[string]interface{}, maxTokens int, rawAgentChars *int, sourceSnippet func(MemoryAnswerReference) string) ([]MemoryAnswerReference, string, bool) {
	replyLimit := memoryAnswerDefaultRawAgentChars
	if rawAgentChars != nil {
		replyLimit = *rawAgentChars
	}
	facts, observations, passages := partitionMemoryAnswerRows(rows)
	references := make([]MemoryAnswerReference, 0, len(rows))
	var rendered string
	var first MemoryAnswerReference
	var firstMetadata string
	truncated := false
	for _, group := range [][]map[string]interface{}{facts, observations, passages} {
		for _, row := range group {
			content := memoryStringParam(row["content"])
			text := strings.TrimSpace(content)
			if text == "" {
				continue
			}
			reference := memoryAnswerReference(row, text)
			if reference.MessageType == "raw" {
				reference.Text = compactMemoryRaw(content, replyLimit)
			}
			metadata := memoryAnswerRowMetadata(row, reference)
			if first.Text == "" {
				first, firstMetadata = reference, metadata
			}
			line := fmt.Sprintf("[%d] %s%s", len(references)+1, reference.Text, metadata)
			if rendered != "" {
				line = rendered + "\n\n" + line
			}
			// Count the entire rendered context, including separators. BPE
			// tokens can span across the boundary between two strings.
			if tokenizer.NumTokensFromString(line) > maxTokens {
				truncated = true
				continue
			}
			var snippetOmitted bool
			rendered, snippetOmitted = appendMemoryAnswerSnippet(line, &reference, maxTokens, sourceSnippet)
			truncated = truncated || snippetOmitted
			references = append(references, reference)
		}
	}
	if len(references) == 0 && first.Text != "" {
		first.Text, rendered = trimMemoryAnswerRow(first.Text, firstMetadata, maxTokens)
		if first.Text != "" {
			rendered, _ = appendMemoryAnswerSnippet(rendered, &first, maxTokens, sourceSnippet)
			references = append(references, first)
		}
	}
	return references, rendered, truncated
}

func memoryAnswerReference(row map[string]interface{}, text string) MemoryAnswerReference {
	sources, _ := row["sources"].([]memoryFactSource)
	return MemoryAnswerReference{
		MessageID:   strings.TrimSpace(memoryStringParam(row["message_id"])),
		SourceID:    strings.TrimSpace(memoryStringParam(row["source_id"])),
		SessionID:   strings.TrimSpace(memoryStringParam(row["session_id"])),
		MessageType: strings.TrimSpace(memoryStringParam(row["message_type"])),
		Text:        text,
		ValidAt:     strings.TrimSpace(memoryStringParam(row["valid_at"])),
		Score:       memoryNumberParam(row["score"]),
		RerankScore: memoryNumberParam(row["rerank_score"]),
		Arms:        strings.TrimSpace(memoryStringParam(row["retrieval"])),
		Sources:     sources,
	}
}

func memoryAnswerRowMetadata(row map[string]interface{}, reference MemoryAnswerReference) string {
	var metadata strings.Builder
	occurredStart, occurredEnd := memoryAnswerOccurredStart(row), memoryAnswerOccurredEnd(row)
	statedSuffix := ""
	if occurredStart == "" && occurredEnd == "" {
		// Older facts can carry the event date in their "When" facet.
		if statedStart, statedEnd := memoryAnswerStatedWindow(row); statedStart != "" {
			occurredStart, occurredEnd = statedStart, statedEnd
			statedSuffix = " (stated)"
		}
	}
	if occurredStart != "" || occurredEnd != "" {
		metadata.WriteString("\nOccurred: " + occurredSpan(occurredStart, occurredEnd) + statedSuffix)
	}
	// An observation's mentioned_at records when it was consolidated.
	mentionedAt := strings.TrimSpace(memoryStringParam(row["mentioned_at"]))
	if mentionedAt != "" && !strings.EqualFold(reference.MessageType, memoryObservationType) {
		metadata.WriteString("\nSaid: " + mentionedAt)
	}
	if reference.SessionID != "" {
		metadata.WriteString("\nSession: " + reference.SessionID)
	}
	if reference.MessageType != "" {
		metadata.WriteString("\nType: " + reference.MessageType)
	}
	return metadata.String()
}

func trimMemoryAnswerRow(text, metadata string, maxTokens int) (string, string) {
	const prefix = "[1] "
	text = strings.TrimLeftFunc(text, unicode.IsSpace)
	_, firstWidth := utf8.DecodeRuneInString(text)
	firstRune := text[:firstWidth]
	// Keep the metadata when the budget can still hold part of the numbered
	// text. At smaller budgets the text takes precedence.
	for suffix := metadata; ; suffix = "" {
		limit := maxTokens - tokenizer.NumTokensFromString(suffix)
		for ; limit > 0; limit-- {
			shortened := tokenizer.TrimContentToTokenLimit(prefix+text, limit)
			body, numbered := strings.CutPrefix(shortened, prefix)
			if !numbered || strings.TrimSpace(body) == "" {
				break
			}
			body = strings.TrimRightFunc(body, unicode.IsSpace)
			line := prefix + body + suffix
			if tokenizer.NumTokensFromString(line) <= maxTokens {
				return body, line
			}
		}
		// Encoding fewer characters can merge differently with the prefix.
		// Try the smallest fragment if cutting the original tokens gave no text.
		line := prefix + firstRune + suffix
		if firstRune != "" && utf8.ValidString(firstRune) && tokenizer.NumTokensFromString(line) <= maxTokens {
			return firstRune, line
		}
		if suffix == "" {
			return "", ""
		}
	}
}

func appendMemoryAnswerSnippet(rendered string, reference *MemoryAnswerReference, maxTokens int, lookup func(MemoryAnswerReference) string) (string, bool) {
	if lookup == nil || reference.MessageType != "memory_facts" {
		return rendered, false
	}
	snippet := lookup(*reference)
	if snippet == "" {
		return rendered, false
	}
	withSnippet := rendered + "\nSource excerpt: " + snippet
	if tokenizer.NumTokensFromString(withSnippet) > maxTokens {
		return rendered, true
	}
	reference.SourceSnippet = snippet
	return withSnippet, false
}

func compactMemoryRaw(content string, limit int) string {
	if limit <= 0 {
		return content
	}
	content = compactMemoryTranscript(content, limit)
	// Also bound unstructured transcripts and sessions with many turns.
	if length := utf8.RuneCountInString(content); length-limit > limit {
		content = compactMemoryReply(content, limit)
	}
	return content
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
	if memory.Description != nil && strings.TrimSpace(*memory.Description) != "" {
		systemPrompt += "\n\nMemory description:\n" + strings.TrimSpace(*memory.Description)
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
