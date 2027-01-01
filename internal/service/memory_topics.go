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

// memory_topics.go — the ordered topic sequence of one conversation session.
//
// A fact row is one statement, and a session holds dozens of them. Asked "in
// which order did I bring these up", a reader that only has statements has to
// group them into aspects itself, and it merges the wrong ones: measured on
// BEAM, every ordering answer named broader topics than the question's items and
// lost the order doing it. The structure the question needs — one entry per
// aspect, in the order the user raised them — is a property of the session, not
// of any single statement, so it is derived once at write time and stored as its
// own rows.
//
// The rows are derived from each raw conversation's full transcript while the
// raw write is prepared, before handoff to extraction (not from the extracted
// facts): a session whose extraction was thin still has an order worth answering
// from, and the model sees every turn in the order it happened instead of the
// order the fact extractor happened to emit. They are not consolidation sources
// and they never merge into observations — a topic line is a position in a
// sequence, and merging two of them is exactly the failure this exists to
// prevent.

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
)

const (
	// memoryTopicsMessageType is the message_type of a topic-sequence row. Like
	// observation it is a derived row type, never a configurable memory pipeline.
	memoryTopicsMessageType = "memory_topics"
	// memorySessionTopicLimit is what the prompt asks for. An aspect per user
	// question is already the dataset's own reading, and a long session holds
	// more than that; asking for a small number made the model keep the opening
	// setup lines and drop the follow-ups, which are the aspects a reader asks
	// about.
	memorySessionTopicLimit = 16
	// memorySessionTopicMaxRows is the storage bound. The prompt is guidance, and
	// a model that ignores it must not write an unbounded sequence.
	memorySessionTopicMaxRows = 20
)

// memorySessionTopicSystemPrompt fixes the shape of the answer. It is separate
// from the transcript so the rules survive a long session.
const memorySessionTopicSystemPrompt = `You index ONE conversation session as the ordered sequence of aspects of the work in it.
Return JSON: {"headline": "...", "topics": ["...", "..."]}

- headline: the session's main work in one line, naming the concrete thing the session was about ("Set up the budget tracker's authentication, expense tracking and charts"). It is the line a reader would use to answer "what did I work on in this session", so it must not be a list of everything.

- topics: the session told as an ordered list of self-contained sentences, earliest first.

Rules:
- Order by time first. An entry happened before every entry after it: a decision taken,
  a change made, a problem that showed up, a fix that followed. Do not group entries by
  subject when that would jump backwards in time.
- Each entry is a complete sentence that stands alone: name the thing, and keep the
  numbers, names, versions, error codes and thresholds it carries. A reader who sees only
  this list must be able to say what happened and when.
- Write what happened, not that it was discussed: "added a 120-second Gunicorn timeout"
  rather than "discussed Gunicorn". Never write "discussion about X" or "talked about Y".
- Never merge two things into one entry: the order is the answer, and a merged entry
  loses the position of both. Never split one thing across entries either.
- Cover the whole session, including its last turns, not just the opening.
- Skip greetings, thanks and acknowledgements.
- At most %d entries. Keep the transcript's own language; never translate.`

// memorySessionTopicUserPrompt renders the transcript the sequence is read from.
func memorySessionTopicUserPrompt(transcript string) string {
	return "SESSION TRANSCRIPT\n" + transcript
}

// memorySessionTopicReply is the JSON body the model answers with.
//
// Headline is the session's main work in one line. The aspect sequence answers
// "which order did the aspects come up", but an ordering question asks for the
// N things the user worked on, and BEAM's gold is one dominant theme per
// session — the sequence's sixteen aspects hide that theme behind the order.
// Measured on BEAM, a page carrying only aspects still failed the ordering
// questions because the model picked a different aspect per session than the
// gold named; the headline is the granularity the question expects.
type memorySessionTopicReply struct {
	Headline string   `json:"headline"`
	Topics   []string `json:"topics"`
}

// storeSessionTopics derives the session's ordered topic sequence and stores one
// row per aspect. It is best-effort: model, lookup, or storage failures are
// logged and never block the raw write, while cancellation and a lost task lease
// remain fatal to the caller.
func (s *MemoryMessageService) storeSessionTopics(ctx context.Context, mem *CreateMemoryResponse, msg MemoryMessage, task *entity.MemoryTask) error {
	if s == nil || mem == nil || task == nil || s.memories == nil {
		return nil
	}
	if err := memoryTaskContextError(ctx); err != nil {
		return err
	}
	existing, err := s.hasSessionTopics(ctx, mem, task)
	if err != nil {
		if taskErr := memoryTopicTaskError(ctx, err); taskErr != nil {
			return taskErr
		}
		common.Warn(fmt.Sprintf("memory: check session topics for task %s failed: %v", task.TaskID, err))
		return nil
	}
	if existing {
		return nil
	}
	transcript := strings.TrimSpace(renderTranscript(msg.turns()))
	if transcript == "" {
		return nil
	}
	chat := s.consolidationChat
	if chat == nil {
		chat = s.chatForConsolidation
	}
	systemPrompt := fmt.Sprintf(memorySessionTopicSystemPrompt, memorySessionTopicLimit)
	reply, err := chat(ctx, mem, systemPrompt, memorySessionTopicUserPrompt(transcript))
	if err != nil {
		if taskErr := memoryTopicTaskError(ctx, err); taskErr != nil {
			return taskErr
		}
		common.Warn(fmt.Sprintf("memory: session topics for task %s failed: %v", task.TaskID, err))
		return nil
	}
	headline, topics := parseSessionTopics(reply)
	if headline == "" && len(topics) == 0 {
		return nil
	}
	if err := memoryTaskContextError(ctx); err != nil {
		return err
	}

	reference := memoryReferenceTime(msg)
	items := make([]extractedMemory, 0, len(topics)+1)
	// TopicSeq 0 marks the headline: it is written first, so a reader that
	// simply follows the stored order sees the session's main work before its
	// aspects, and the sequence stays 1-based for everything else.
	if headline != "" {
		items = append(items, extractedMemory{
			MessageType: memoryTopicsMessageType,
			Content:     headline,
			Meta:        memoryRowMeta{FactType: memoryFactTypeWorld, TopicSeq: 0},
		})
	}
	for index, topic := range topics {
		items = append(items, extractedMemory{
			MessageType: memoryTopicsMessageType,
			Content:     topic,
			Meta:        memoryRowMeta{FactType: memoryFactTypeWorld, TopicSeq: index + 1},
		})
	}
	materialized := materializeMemoryExtraction(ctx, items, reference, s.kvrocksClient)
	messages := make([]map[string]any, 0, len(materialized))
	for _, item := range materialized {
		messages = append(messages, buildExtractedMessage(task.SourceID, task.MemoryID, msg, item))
	}
	if err := memoryTaskContextError(ctx); err != nil {
		return err
	}
	save := s.saveMessages
	if save == nil {
		save = s.embedAndSaveMessages
	}
	if err := save(ctx, mem, messages); err != nil {
		if taskErr := memoryTopicTaskError(ctx, err); taskErr != nil {
			return taskErr
		}
		common.Warn(fmt.Sprintf("memory: store %d session topic(s) for task %s failed: %v", len(messages), task.TaskID, err))
		return nil
	}
	if err := memoryTaskContextError(ctx); err != nil {
		return err
	}
	common.Info(fmt.Sprintf("memory: wrote %d ordered topic(s) for task %s (session %q)", len(messages), task.TaskID, msg.SessionID))
	return nil
}

// hasSessionTopics scopes retry deduplication to the same memory, parent raw
// source, and topic row type. Other raw messages in the session keep their own
// rows and must still extract their topics.
func (s *MemoryMessageService) hasSessionTopics(ctx context.Context, mem *CreateMemoryResponse, task *entity.MemoryTask) (bool, error) {
	if s.memories == nil || s.memories.docEngine == nil {
		return false, nil
	}
	result, err := s.memories.docEngine.Search(ctx, &types.SearchRequest{
		IndexNames:   memorySearchIndexNames([]*entity.Memory{&mem.Memory}, s.memories.docEngine),
		Limit:        1,
		SelectFields: []string{"id"},
		Filter: map[string]interface{}{
			"memory_id":    []string{task.MemoryID},
			"source_id":    []interface{}{task.SourceID},
			"message_type": []string{memoryTopicsMessageType},
		},
		MatchExprs: []interface{}{},
	})
	if err != nil {
		return false, err
	}
	if result == nil {
		return false, errors.New("memory: missing session topic lookup result")
	}
	return result.Total > 0 || len(result.Chunks) > 0, nil
}

// memoryTopicTaskError separates task cancellation and lease loss from ordinary
// topic extraction failures that are safe to ignore.
func memoryTopicTaskError(ctx context.Context, err error) error {
	if taskErr := memoryTaskContextError(ctx); taskErr != nil {
		return taskErr
	}
	if errors.Is(err, dao.ErrMemoryTaskLeaseLost) || errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

// parseSessionTopics reads the model's reply into ordered, cleaned labels.
//
// The order is the contract, so nothing is sorted or deduplicated here: the
// model's array order is the sequence, and a repeated label that survives
// cleaning is a real second mention.
func parseSessionTopics(reply string) (string, []string) {
	payload := extractJSONObject(reply)
	if payload == "" {
		payload = strings.TrimSpace(reply)
	}
	var parsed memorySessionTopicReply
	if err := json.Unmarshal([]byte(payload), &parsed); err == nil {
		return cleanSessionTopic(parsed.Headline), cleanSessionTopics(parsed.Topics)
	}
	// A model that ignored the JSON envelope still usually answers one topic per
	// line; keep that instead of losing the whole sequence. The envelope carried
	// the headline, so this fallback has none rather than mistaking the first
	// line for one.
	var list []string
	if err := json.Unmarshal([]byte(payload), &list); err == nil {
		return "", cleanSessionTopics(list)
	}
	lines := make([]string, 0, memorySessionTopicLimit)
	for _, line := range strings.Split(payload, "\n") {
		if topic := cleanSessionTopic(line); topic != "" {
			lines = append(lines, topic)
		}
	}
	return "", lines
}

// cleanSessionTopics trims the labels, drops list markers and blanks, and caps
// the sequence at the storage bound.
func cleanSessionTopics(raw []string) []string {
	topics := make([]string, 0, len(raw))
	for _, item := range raw {
		if topic := cleanSessionTopic(item); topic != "" {
			topics = append(topics, topic)
		}
		if len(topics) == memorySessionTopicMaxRows {
			break
		}
	}
	return topics
}

// cleanSessionTopic removes the bullet or number a model likes to add, and caps
// one label at a length the reader can scan.
func cleanSessionTopic(raw string) string {
	topic := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(raw), "-*•`\"'"))
	topic = sessionTopicWithoutMarker(topic)
	topic = strings.TrimSpace(strings.Trim(topic, "\"'`"))
	if utf8Len(topic) > 160 {
		topic = string([]rune(topic)[:160])
	}
	return topic
}

// sessionTopicWithoutMarker drops a leading "1." / "2)" / "3]" list marker. A
// leading number that is part of the label ("300ms debounce") is kept: only a
// marker character directly after the digits makes it decoration.
func sessionTopicWithoutMarker(topic string) string {
	digits := 0
	for digits < len(topic) && topic[digits] >= '0' && topic[digits] <= '9' {
		digits++
	}
	if digits == 0 {
		return topic
	}
	rest := topic[digits:]
	if rest == "" {
		return ""
	}
	marker, _ := utf8.DecodeRuneInString(rest)
	if !strings.ContainsRune(".)]:、", marker) {
		return topic
	}
	return strings.TrimSpace(strings.TrimLeft(rest, ".)]:、"))
}

// utf8Len counts characters, so the cap below never cuts a multi-byte label.
func utf8Len(value string) int {
	return len([]rune(value))
}
