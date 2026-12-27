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
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/tokenizer"
)

const thinkOpen = "<think>"
const thinkClose = "</think>"

var stripThinkReplacer = strings.NewReplacer("<think>", "", "</think>", "")

// ThinkStreamState holds accumulated state across streaming LLM chunks
// so that <think>...</think> tags can be surfaced as structured markers
type ThinkStreamState struct {
	// fullText accumulates all text received so far.
	fullText string
	// lastModelFull is the previous model-full snapshot for diffing
	lastModelFull string
	// inThink is true when we are currently inside a <think> block.
	inThink bool
	// closePending defers emission of </think> when no visible text follows the tag
	closePending bool
	// pendingAfterClose collects text received after a deferred </think>
	pendingAfterClose string
	// thinkBuffer is the think-buffer
	thinkBuffer string
	// answerBuffer accumulates answer-side text before token-batch flushing
	answerBuffer string
	// carry holds text at the end of a chunk that may be a partial <think> or </think> prefix.
	carry string
	// carryReasoning records the section the current carry belongs to so a
	// later flush routes it to the same channel even after ExitReasoning.
	carryReasoning bool
	// inReasoning tracks whether the model is currently streaming reasoning chunks
	// (via a dedicated reason field).  Kept separate from inThink, which tracks
	// <think>/</think> tag boundaries parsed from the text stream itself.
	inReasoning bool
}

// EnterReasoning marks the start of a reasoning block (model-level, not tag-based).
// It also writes a <think> marker into fullText so that ExtractVisibleAnswer can
// strip the reasoning segment from the final answer when the model exposes
// reasoning through a separate channel (e.g. delta.reasoning_content).
// Returns true when this is a new transition (reasoning was not already active).
func (s *ThinkStreamState) EnterReasoning() bool {
	if s.inReasoning {
		return false
	}
	s.inReasoning = true
	s.fullText += "<think>"
	return true
}

// ExitReasoning marks the end of a reasoning block (model-level, not tag-based).
// It writes a matching </think> marker into fullText so the reasoning segment is
// closed before the visible answer text begins.
// Returns true when this is a new transition (reasoning was active).
func (s *ThinkStreamState) ExitReasoning() bool {
	if !s.inReasoning {
		return false
	}
	s.inReasoning = false
	s.fullText += "</think>"
	return true
}

// ThinkDeltaKind describes the type of a think-tag delta event.
type ThinkDeltaKind int

const (
	ThinkDeltaText   ThinkDeltaKind = iota // think-side or answer-side text
	ThinkDeltaMarker                       // <think> or </think> tag boundary
)

// ThinkDelta is a single event produced by NextThinkDelta.
type ThinkDelta struct {
	Kind  ThinkDeltaKind
	Value string
	// Reasoning marks text that belongs to the thinking section. Callers with a
	// separate reasoning channel (the OpenAI-compatible encoder) route it there;
	// the native protocol still folds it into the answer between the think
	// markers, so a zero value keeps the existing behaviour.
	Reasoning bool
}

// emitText returns the batched text and its kind.
func emitText(state *ThinkStreamState, section string, text string, minTokens int) (string, ThinkDeltaKind) {
	if text == "" {
		return "", 0
	}
	if section == "think" {
		state.thinkBuffer += text
		if tokenizer.NumTokensFromString(state.thinkBuffer) >= minTokens {
			out := state.thinkBuffer
			state.thinkBuffer = ""
			return out, ThinkDeltaText
		}
		return "", 0
	}
	state.answerBuffer += text
	if tokenizer.NumTokensFromString(state.answerBuffer) >= minTokens {
		out := state.answerBuffer
		state.answerBuffer = ""
		return out, ThinkDeltaText
	}
	return "", 0
}

func flushThinkBufferInternal(state *ThinkStreamState) ThinkDelta {
	if state.thinkBuffer == "" {
		return ThinkDelta{}
	}
	out := state.thinkBuffer
	state.thinkBuffer = ""
	return ThinkDelta{Kind: ThinkDeltaText, Value: out, Reasoning: true}
}

func flushAnswerBufferInternal(state *ThinkStreamState) ThinkDelta {
	if state.answerBuffer == "" {
		return ThinkDelta{}
	}
	out := state.answerBuffer
	state.answerBuffer = ""
	return ThinkDelta{Kind: ThinkDeltaText, Value: out}
}

func stripThinkTags(s string) string {
	if s == "" {
		return ""
	}
	return stripThinkReplacer.Replace(s)
}

// tagPrefixLen returns the length of the longest suffix of s that could be a
// PARTIAL start of "<think>" or "</think>". Returns 0 if the suffix is a complete
// tag or no prefix match exists.
func tagPrefixLen(s string) int {
	for i := 0; i < len(s); i++ {
		sub := s[i:]
		if sub == thinkOpen || sub == thinkClose {
			return 0 // complete tag, not a partial prefix
		}
		if strings.HasPrefix(thinkOpen, sub) || strings.HasPrefix(thinkClose, sub) {
			return len(sub)
		}
	}
	return 0
}

// NextThinkDelta processes the next chunk of LLM output and returns any
// visible text or tag boundary markers that should be emitted.
func NextThinkDelta(state *ThinkStreamState, chunk string, minTokens int) []ThinkDelta {
	if state == nil {
		return nil
	}

	var newPart string
	if strings.HasPrefix(chunk, state.lastModelFull) {
		newPart = chunk[len(state.lastModelFull):]
		state.lastModelFull = chunk
	} else {
		newPart = chunk
		state.lastModelFull += chunk
	}
	if newPart == "" {
		return nil
	}
	state.fullText += newPart
	return processThinkDelta(state, newPart, minTokens)
}

// processThinkDelta consumes incremental text without snapshot deduplication.
func processThinkDelta(state *ThinkStreamState, newPart string, minTokens int) []ThinkDelta {
	// Prepend carry from previous chunk that may complete a partial tag.
	pending := state.carry + newPart
	state.carry = ""

	// Check if pending ends with a partial <think> or </think> prefix.
	// Save it as carry so it isn't emitted as visible text.
	if n := tagPrefixLen(pending); n > 0 {
		state.carry = pending[len(pending)-n:]
		pending = pending[:len(pending)-n]
	}

	var deltas []ThinkDelta

	// Phase 1: handle deferred </think> from a previous chunk.
	if state.closePending {
		state.closePending = false
		if piece := flushThinkBufferInternal(state); piece.Value != "" {
			deltas = append(deltas, piece)
		}
		state.inThink = false
		deltas = append(deltas, ThinkDelta{Kind: ThinkDeltaMarker, Value: thinkClose})
		if state.pendingAfterClose != "" {
			pending = state.pendingAfterClose + pending
			state.pendingAfterClose = ""
		}
	}

	// Phase 2: process pending text for think tags.
	for pending != "" {
		openIdx := strings.Index(pending, thinkOpen)
		closeIdx := strings.Index(pending, thinkClose)

		// No tags remaining — emit to the appropriate section.
		if openIdx == -1 && closeIdx == -1 {
			if piece := stripThinkTags(pending); piece != "" {
				section := "answer"
				if state.inThink || state.inReasoning {
					section = "think"
				}
				if out, kind := emitText(state, section, piece, minTokens); out != "" {
					deltas = append(deltas, ThinkDelta{Kind: kind, Value: out, Reasoning: section == "think"})
				}
			}
			break
		}

		// <think> appears first (or no </think> found).
		if openIdx != -1 && (closeIdx == -1 || openIdx < closeIdx) {
			before := pending[:openIdx]
			if before != "" {
				piece := stripThinkTags(before)
				section := "answer"
				if state.inThink || state.inReasoning {
					section = "think"
				}
				if out, kind := emitText(state, section, piece, minTokens); out != "" {
					deltas = append(deltas, ThinkDelta{Kind: kind, Value: out, Reasoning: section == "think"})
				}
			}
			pending = pending[openIdx+len(thinkOpen):]
			if !state.inThink {
				if answerPiece := flushAnswerBufferInternal(state); answerPiece.Value != "" {
					deltas = append(deltas, answerPiece)
				}
				if thinkPiece := flushThinkBufferInternal(state); thinkPiece.Value != "" {
					deltas = append(deltas, thinkPiece)
				}
				state.inThink = true
				deltas = append(deltas, ThinkDelta{Kind: ThinkDeltaMarker, Value: thinkOpen})
			}
			continue
		}

		// </think> appears first.
		before := pending[:closeIdx]
		after := pending[closeIdx+len(thinkClose):]
		if before != "" {
			piece := stripThinkTags(before)
			section := "answer"
			if state.inThink || state.inReasoning {
				section = "think"
			}
			if out, kind := emitText(state, section, piece, minTokens); out != "" {
				deltas = append(deltas, ThinkDelta{Kind: kind, Value: out, Reasoning: section == "think"})
			}
		}
		if strings.TrimSpace(after) != "" {
			if thinkPiece := flushThinkBufferInternal(state); thinkPiece.Value != "" {
				deltas = append(deltas, thinkPiece)
			}
			state.inThink = false
			deltas = append(deltas, ThinkDelta{Kind: ThinkDeltaMarker, Value: thinkClose})
			pending = after
			continue
		}
		// No visible text after close — defer the marker.
		state.closePending = true
		if after != "" {
			state.pendingAfterClose += after
		}
		pending = ""
		break
	}

	// Record which section the residual carry belongs to. A deferred </think>
	// (closePending) already ended the think section even though inThink is
	// cleared only when the marker is emitted.
	if state.carry != "" {
		state.carryReasoning = state.inReasoning || (state.inThink && !state.closePending)
	} else {
		state.carryReasoning = false
	}

	return deltas
}

// FlushRemaining drains all remaining buffered text and handles deferred
// markers. Call this after all LLM chunks have been processed.
func FlushRemaining(state *ThinkStreamState) []ThinkDelta {
	if state == nil {
		return nil
	}
	var deltas []ThinkDelta
	if state.thinkBuffer != "" {
		deltas = append(deltas, ThinkDelta{Kind: ThinkDeltaText, Value: state.thinkBuffer, Reasoning: true})
		state.thinkBuffer = ""
	}
	if state.closePending {
		state.inThink = false
		state.closePending = false
		deltas = append(deltas, ThinkDelta{Kind: ThinkDeltaMarker, Value: thinkClose})
	}
	if state.answerBuffer != "" {
		deltas = append(deltas, ThinkDelta{Kind: ThinkDeltaText, Value: state.answerBuffer})
		state.answerBuffer = ""
	}
	if state.pendingAfterClose != "" {
		deltas = append(deltas, ThinkDelta{Kind: ThinkDeltaText, Value: state.pendingAfterClose})
		state.pendingAfterClose = ""
	}
	if state.carry != "" {
		deltas = append(deltas, ThinkDelta{Kind: ThinkDeltaText, Value: state.carry, Reasoning: state.carryReasoning})
		state.carry = ""
		state.carryReasoning = false
	}
	return deltas
}

// StreamThinkTagDelta — channel-based pipeline.
// ---------------------------------------------------------------------------

// StreamThinkTagDelta takes a channel of raw LLM text chunks and produces a
// channel of structured deltas.  When ctx is cancelled (e.g. client
// disconnect), the goroutine drains the input channel silently and exits.
func StreamThinkTagDelta(ctx context.Context, chunks <-chan string, minTokens int) <-chan ThinkDelta {
	out := make(chan ThinkDelta, 32)
	go func() {
		defer close(out)
		state := &ThinkStreamState{}
		for {
			select {
			case <-ctx.Done():
				go func() {
					for range chunks {
					}
				}()
				return
			case chunk, ok := <-chunks:
				if !ok {
					for _, d := range FlushRemaining(state) {
						select {
						case out <- d:
						case <-ctx.Done():
							return
						}
					}
					return
				}
				deltas := NextThinkDelta(state, chunk, minTokens)
				for _, d := range deltas {
					select {
					case out <- d:
					case <-ctx.Done():
						go func() {
							for range chunks {
							}
						}()
						return
					}
				}
			}
		}
	}()
	return out
}

// ExtractVisibleAnswer returns the visible answer text after the last </think>.
// A trailing <think> without a matching </think> means the model was cut off
// mid-reasoning: everything from that marker on is reasoning, not answer.
// Stray <think>/</think> tags are stripped.
func ExtractVisibleAnswer(raw string) string {
	if raw == "" {
		return ""
	}
	if open := strings.LastIndex(raw, thinkOpen); open > strings.LastIndex(raw, thinkClose) {
		raw = raw[:open]
	}
	// Cut through the last </think> (common.StripThinkTrailing), then strip
	// residual stray tags.
	return stripThinkTags(common.StripThinkTrailing(raw))
}

// ExtractReasoning returns the thinking text of the last <think> block. The
// native pipeline keeps reasoning inside the answer between the markers while
// the OpenAI protocol carries it in a separate field. An unclosed last block
// still counts as reasoning: a truncated stream must not surface it as answer.
func ExtractReasoning(raw string) string {
	if raw == "" {
		return ""
	}
	end := strings.LastIndex(raw, thinkClose)
	start := strings.LastIndex(raw, thinkOpen)
	if start > end {
		return strings.TrimSpace(stripThinkTags(raw[start+len(thinkOpen):]))
	}
	if end < 0 || start < 0 {
		return ""
	}
	return strings.TrimSpace(stripThinkTags(raw[start+len(thinkOpen) : end]))
}

// ReasoningOf returns the reasoning a result carries: the driver-reported
// field when the driver separates the think block, otherwise the inline block
// the native path leaves in Answer.
func ReasoningOf(result AsyncChatResult) string {
	if result.Reasoning != "" {
		return result.Reasoning
	}
	return ExtractReasoning(result.Answer)
}

// BufferAnswerDelta processes an answer delta through the think-state lifecycle.
// When closePending is true, it first flushes the deferred think buffer and </think>
// marker, then processes pendingAfterClose + the new answer text.
func BufferAnswerDelta(state *ThinkStreamState, text string, minTokens int) []ThinkDelta {
	if state == nil || text == "" {
		return nil
	}
	state.fullText += text

	var deltas []ThinkDelta
	if state.closePending {
		state.closePending = false
		if piece := flushThinkBufferInternal(state); piece.Value != "" {
			deltas = append(deltas, piece)
		}
		state.inThink = false
		deltas = append(deltas, ThinkDelta{Kind: ThinkDeltaMarker, Value: thinkClose})
		if state.pendingAfterClose != "" {
			text = state.pendingAfterClose + text
			state.pendingAfterClose = ""
		}
	}

	if out, kind := emitText(state, "answer", text, minTokens); out != "" {
		deltas = append(deltas, ThinkDelta{Kind: kind, Value: out})
	}
	return deltas
}
