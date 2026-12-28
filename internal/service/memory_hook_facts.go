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
	"fmt"
	"strings"
	"unicode/utf8"

	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	memorypkg "ragflow/internal/memory"
)

// Agent Facts budgets are intentionally local to OriginHook messages. The
// ordinary memory pipeline keeps its configured WindowChars default (3000) and
// its existing windowing/provenance path unchanged.
const (
	hookFactsWindowRunes      = 3000
	hookFactsOutputRunes      = 320
	hookFactsErrorRunes       = 320
	hookFactsDiffRunes        = 360
	hookFactsSummaryRunes     = 240
	hookFactsInputRunes       = 240
	hookFactsCommandRunes     = 300
	hookFactsTaskRunes        = 220
	hookFactsProgressRunes    = 220
	hookFactsMaxProgressLines = 6
	hookFactsMaxSymbols       = 12
	hookFactsMaxFailedTests   = 10
	hookFactsUserTaskRunes    = 400
	hookFactsTurnBudgetRunes  = 12000
	hookFactsTaskContextLabel = "Original user task (read-only context):\n"
)

type hookFactsPart struct {
	text   string
	start  int
	end    int
	turnNo int
}

type hookFactsWindowSpan struct {
	start        int
	end          int
	turnNo       int
	turnNumbers  []int
	continuation bool
}

// hookFactsChunks builds the Facts body, windows and provenance for one
// hook-captured MemoryMessage. Raw storage is not touched.
func hookFactsChunks(taskID string, turns []MemoryTurn, earlier, scope string) ([]kccommon.Chunk, map[string]memoryFactSource) {
	processed := prepareHookFactsTurns(turns)
	parts, conversation, turnSpans := hookFactsParts(processed)
	if len(parts) == 0 || conversation == "" {
		return nil, nil
	}
	spans := hookFactsWindows(conversation, parts, hookFactsWindowRunes)
	if len(spans) == 0 {
		return nil, nil
	}
	sources := make(map[string]memoryFactSource, len(spans))
	windows := make([]string, 0, len(spans))
	for i, span := range spans {
		id := fmt.Sprintf("%s#%d", taskID, i)
		windowText := conversation[span.start:span.end]
		source := memoryFactSource{
			WindowID: id, StartByte: span.start, EndByte: span.end,
			windowText: windowText, TurnNumbers: append([]int(nil), span.turnNumbers...),
		}
		for _, turnSpan := range turnSpans {
			if turnSpan.start < span.end && span.start < turnSpan.end {
				source.turnSpans = append(source.turnSpans, turnSpan)
			}
		}
		sources[id] = source
		body := memoryWindowPromptText(source, processed)
		if span.continuation && span.turnNo > 0 && span.turnNo <= len(processed) {
			if task := hookFactsUserTask(processed[span.turnNo-1].UserInput); task != "" {
				body = hookFactsTaskContextLabel + task + "\n\n" + body
			}
		}
		windows = append(windows, body)
	}
	return memoryConversationChunks(taskID, windows, earlier, scope), sources
}

func prepareHookFactsTurns(turns []MemoryTurn) []MemoryTurn {
	processed := make([]MemoryTurn, len(turns))
	for i, turn := range turns {
		next := turn
		next.Progress = limitHookFactsProgress(turn.Progress)
		items := hookFactsExecution(turn.Execution)
		items, omitted := budgetHookFactsExecution(items, hookFactsTurnBudgetRunes)
		next.Execution = items
		next.ExecutionOmitted = turn.ExecutionOmitted + omitted
		processed[i] = next
	}
	return processed
}

func hookFactsExecution(items []memorypkg.ExecutionItem) []memorypkg.ExecutionItem {
	out := make([]memorypkg.ExecutionItem, 0, len(items))
	for _, item := range items {
		if !memorypkg.IncludeExecutionInFacts(item) {
			continue
		}
		out = append(out, item)
	}
	// Match before clipping: different targets can share a command prefix and suffix.
	out = compressHookFactsRetries(out)
	for i := range out {
		out[i] = clipHookFactsExecution(out[i])
	}
	return out
}

func clipHookFactsExecution(item memorypkg.ExecutionItem) memorypkg.ExecutionItem {
	item = memorypkg.RedactExecutionItem(item)
	item.Output = memorypkg.TruncateHeadTail(item.Output, hookFactsOutputRunes)
	item.Error = memorypkg.TruncateHeadTail(item.Error, hookFactsErrorRunes)
	item.Diff = memorypkg.TruncateHeadTail(item.Diff, hookFactsDiffRunes)
	item.Summary = memorypkg.TruncateHeadTail(item.Summary, hookFactsSummaryRunes)
	item.Input = memorypkg.TruncateHeadTail(item.Input, hookFactsInputRunes)
	item.Command = memorypkg.TruncateHeadTail(item.Command, hookFactsCommandRunes)
	item.Task = memorypkg.TruncateHeadTail(item.Task, hookFactsTaskRunes)
	item.Query = memorypkg.TruncateHeadTail(item.Query, hookFactsSummaryRunes)
	item.AgentType = memorypkg.TruncateRunes(item.AgentType, 80)
	if len(item.Symbols) > hookFactsMaxSymbols {
		item.Symbols = item.Symbols[:hookFactsMaxSymbols]
	}
	if len(item.FailedTests) > hookFactsMaxFailedTests {
		item.FailedTests = item.FailedTests[:hookFactsMaxFailedTests]
	}
	return item
}

func limitHookFactsProgress(progress []string) []string {
	if len(progress) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(progress), hookFactsMaxProgressLines))
	for _, line := range progress {
		line = strings.TrimSpace(memorypkg.RedactText(line))
		if line == "" {
			continue
		}
		out = append(out, memorypkg.TruncateHeadTail(line, hookFactsProgressRunes))
		if len(out) == hookFactsMaxProgressLines {
			break
		}
	}
	return out
}

func hookExecutionFailed(item memorypkg.ExecutionItem) bool {
	switch strings.ToLower(strings.TrimSpace(item.Status)) {
	case "failed", "failure", "error", "errored", "denied", "blocked", "timeout", "timed_out", "unknown":
		return true
	}
	if item.ExitCode != nil && *item.ExitCode != 0 {
		return true
	}
	return strings.TrimSpace(item.Error) != ""
}

func hookFactsRetryKey(item memorypkg.ExecutionItem) string {
	switch item.Type {
	case "build", "test", "dependency", "env_issue", "git":
		if strings.TrimSpace(item.Command) != "" {
			return item.Type + "|cmd|" + strings.TrimSpace(item.Command)
		}
		return item.Type + "|action|" + item.Action + "|" + item.Branch + "|" + item.Commit
	case "edit", "create", "delete", "move":
		// A path identifies a file, not an operation. Preserve each change.
		return ""
	case "read":
		return "read|path|" + item.Path + "|" + strings.Join(item.Paths, ",")
	case "search":
		query := item.Query
		if query == "" {
			query = strings.Join(item.Queries, "\x00")
		}
		return "search|" + item.Scope + "|" + query + "|" + strings.Join(item.Paths, ",")
	case "web_search":
		query := item.Query
		if query == "" {
			query = strings.Join(item.Queries, "\x00") + "|" + strings.Join(item.URLs, "\x00")
		}
		return "web|" + query
	case "mcp":
		return "mcp|" + item.Tool + "|" + item.Input
	case "subagent":
		return "subagent|" + item.AgentType + "|" + item.Task
	case "tool":
		if item.Command != "" {
			return "tool|cmd|" + strings.TrimSpace(item.Command)
		}
		return "tool|" + item.Tool + "|" + item.Input
	default:
		return ""
	}
}

func compressHookFactsRetries(items []memorypkg.ExecutionItem) []memorypkg.ExecutionItem {
	if len(items) < 2 {
		return items
	}
	// Only failures start a retry sequence. A successful attempt closes it.
	// Later successes (e.g. rechecking a changed document) stand on their own.
	type attempts struct{ first, last, count int }
	pending := make(map[string]attempts)
	selected := make(map[int]int, len(items))
	for i, item := range items {
		key := hookFactsRetryKey(item)
		group, open := pending[key]
		if key == "" || !open && !hookExecutionFailed(item) {
			selected[i] = 0
			continue
		}
		if !open || (hookExecutionFailed(item) && items[group.first].Error == "" && item.Error != "") {
			group.first = i
		}
		group.last = i
		group.count++
		if hookExecutionFailed(item) {
			pending[key] = group
			continue
		}
		selected[group.first] = 0
		selected[i] = group.count
		delete(pending, key)
	}
	for _, group := range pending {
		selected[group.first] = 0
		selected[group.last] = group.count
	}
	out := make([]memorypkg.ExecutionItem, 0, len(selected))
	for i, item := range items {
		count, ok := selected[i]
		if !ok {
			continue
		}
		item.RepeatCount = 0
		if count > 1 {
			item.RepeatCount = count
		}
		out = append(out, item)
	}
	return out
}

func hookFactsPriority(item memorypkg.ExecutionItem) int {
	priority := 3
	switch item.Type {
	case "tool":
		priority = 1
	case "read", "search", "web_search", "mcp", "subagent":
		priority = 2
	}
	if hookExecutionFailed(item) {
		priority++
	}
	return priority
}

func hookFactsItemRunes(item memorypkg.ExecutionItem) int {
	return utf8.RuneCountInString(memorypkg.RenderExecutionLine(item)) + 4
}

// budgetHookFactsExecution enforces the per-turn Agent Facts budget. It keeps
// the final item (usually the closing verification) and drops the lowest
// priority earlier entries first: unknown tools before reports/anomalies, and
// those before durable build/test/edit/git evidence. Raw is not changed; the
// omitted count is carried in the Facts view only.
func budgetHookFactsExecution(items []memorypkg.ExecutionItem, budget int) ([]memorypkg.ExecutionItem, int) {
	if budget <= 0 || len(items) == 0 {
		return items, 0
	}
	total := 0
	for _, item := range items {
		total += hookFactsItemRunes(item)
	}
	if total <= budget {
		return items, 0
	}
	removed := make([]bool, len(items))
	omitted := 0
	for total > budget && len(items)-omitted > 1 {
		victim := -1
		victimPriority := int(^uint(0) >> 1)
		for i := 0; i < len(items)-1; i++ {
			if removed[i] {
				continue
			}
			priority := hookFactsPriority(items[i])
			if priority < victimPriority {
				victim = i
				victimPriority = priority
			}
		}
		if victim < 0 {
			break
		}
		removed[victim] = true
		omitted++
		total -= hookFactsItemRunes(items[victim])
	}
	if omitted == 0 {
		return items, 0
	}
	out := make([]memorypkg.ExecutionItem, 0, len(items)-omitted)
	for i, item := range items {
		if removed[i] {
			continue
		}
		out = append(out, item)
	}
	return out, omitted
}

func hookFactsTurnParts(turn MemoryTurn) []string {
	var parts []string
	if strings.TrimSpace(turn.UserInput) != "" {
		parts = append(parts, "User Input: "+turn.UserInput)
	}
	if len(turn.Execution) > 0 {
		var lines []string
		for _, item := range turn.Execution {
			lines = append(lines, "- "+memorypkg.RenderExecutionLine(item))
		}
		if len(lines) > 0 {
			first := "Tool Evidence:\n" + lines[0]
			parts = append(parts, first)
			parts = append(parts, lines[1:]...)
		}
	}
	if turn.ExecutionOmitted > 0 {
		parts = append(parts, fmt.Sprintf("- [omitted] %d execution item(s) omitted", turn.ExecutionOmitted))
	}
	if len(turn.Progress) > 0 {
		var lines []string
		for _, progress := range turn.Progress {
			lines = append(lines, "- "+hookFactsSingleLine(progress))
		}
		if len(lines) > 0 {
			parts = append(parts, "Assistant Progress:\n"+lines[0])
			parts = append(parts, lines[1:]...)
		}
	}
	var status string
	if strings.TrimSpace(turn.TurnStatus) != "" {
		status = "Turn Status: " + turn.TurnStatus
	}
	if strings.TrimSpace(turn.AgentResponse) != "" || turn.TurnStatus != memorypkg.TurnStatusInterrupted {
		if status != "" {
			status += "\n"
		}
		parts = append(parts, status+"Agent Response: "+turn.AgentResponse)
	} else if len(parts) > 0 {
		parts[len(parts)-1] += "\n" + status
	} else {
		parts = append(parts, status)
	}
	if len(parts) > 0 && strings.TrimSpace(turn.CreatedAt) != "" {
		parts[0] = memoryConversationTimePrefix + turn.CreatedAt + "\n" + parts[0]
	}
	return parts
}

func hookFactsSingleLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

func hookFactsParts(turns []MemoryTurn) ([]hookFactsPart, string, []memoryTurnSpan) {
	var parts []hookFactsPart
	var texts []string
	var spans []memoryTurnSpan
	pos := 0
	for i, turn := range turns {
		turnParts := hookFactsTurnParts(turn)
		if len(turnParts) == 0 {
			continue
		}
		turnStart := -1
		for _, text := range turnParts {
			if len(texts) > 0 {
				pos++ // joining newline between every part
			}
			start := pos
			pos += len(text)
			if turnStart < 0 {
				turnStart = start
			}
			parts = append(parts, hookFactsPart{text: text, start: start, end: pos, turnNo: i + 1})
			texts = append(texts, text)
		}
		turnEnd := pos
		spans = append(spans, memoryTurnSpan{start: turnStart, end: turnEnd, number: i + 1})
	}
	conversation := strings.Join(texts, "\n")
	return parts, conversation, spans
}

func hookFactsWindows(conversation string, parts []hookFactsPart, budget int) []hookFactsWindowSpan {
	if budget <= 0 {
		budget = hookFactsWindowRunes
	}
	byTurn := make(map[int][]hookFactsPart)
	var turnOrder []int
	for _, part := range parts {
		if _, exists := byTurn[part.turnNo]; !exists {
			turnOrder = append(turnOrder, part.turnNo)
		}
		byTurn[part.turnNo] = append(byTurn[part.turnNo], part)
	}
	var windows []hookFactsWindowSpan
	var current *hookFactsWindowSpan
	flush := func() {
		if current != nil && current.end > current.start {
			current.turnNumbers = uniqueInts(current.turnNumbers)
			windows = append(windows, *current)
		}
		current = nil
	}
	startWindow := func(start, end, turnNo int) {
		current = &hookFactsWindowSpan{start: start, end: end, turnNo: turnNo, turnNumbers: []int{turnNo}}
	}
	extendWindow := func(end, turnNo int) {
		current.end = end
		current.turnNumbers = append(current.turnNumbers, turnNo)
	}
	runeLen := func(start, end int) int {
		return utf8.RuneCountInString(conversation[start:end])
	}
	for _, turnNo := range turnOrder {
		turnParts := byTurn[turnNo]
		turnStart := turnParts[0].start
		turnEnd := turnParts[len(turnParts)-1].end
		turnRunes := runeLen(turnStart, turnEnd)
		if turnRunes <= budget {
			if current != nil && runeLen(current.start, turnEnd) <= budget {
				extendWindow(turnEnd, turnNo)
				continue
			}
			flush()
			startWindow(turnStart, turnEnd, turnNo)
			continue
		}
		flush()
		firstWindowOfTurn := true
		emitWindow := func(start, end int) {
			current := hookFactsWindowSpan{
				start: start, end: end, turnNo: turnNo, turnNumbers: []int{turnNo},
				continuation: !firstWindowOfTurn,
			}
			firstWindowOfTurn = false
			windows = append(windows, current)
		}
		var wStart, wEnd int
		hasWindow := false
		for _, part := range turnParts {
			if hasWindow && runeLen(wStart, part.end) <= budget {
				wEnd = part.end
				continue
			}
			if hasWindow {
				emitWindow(wStart, wEnd)
				hasWindow = false
			}
			if runeLen(part.start, part.end) <= budget {
				wStart, wEnd, hasWindow = part.start, part.end, true
				continue
			}
			emitSplitPart(conversation, part.start, part.end, budget, emitWindow)
		}
		if hasWindow {
			emitWindow(wStart, wEnd)
		}
	}
	flush()
	return windows
}

func emitSplitPart(conversation string, start, end, budget int, emit func(int, int)) {
	if start >= end {
		return
	}
	cursor := start
	for cursor < end {
		// Find the largest rune prefix within budget.
		remaining := conversation[cursor:end]
		runes := 0
		cut := len(remaining)
		for offset := range remaining {
			if runes == budget {
				cut = offset
				break
			}
			runes++
		}
		if cut <= 0 {
			_, size := utf8.DecodeRuneInString(remaining)
			if size <= 0 {
				return
			}
			cut = size
		}
		emit(cursor, cursor+cut)
		cursor += cut
	}
}

func hookFactsUserTask(userInput string) string {
	userInput = strings.TrimSpace(userInput)
	if userInput == "" {
		return ""
	}
	return memorypkg.TruncateHeadTail(memorypkg.RedactText(userInput), hookFactsUserTaskRunes)
}

func uniqueInts(values []int) []int {
	seen := make(map[int]bool, len(values))
	out := make([]int, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func renderHookFactsHistory(turns []MemoryTurn) string {
	processed := prepareHookFactsTurns(turns)
	var blocks []string
	for _, turn := range processed {
		parts := hookFactsTurnParts(turn)
		if len(parts) == 0 {
			continue
		}
		blocks = append(blocks, strings.Join(parts, "\n"))
	}
	return strings.Join(blocks, "\n")
}
