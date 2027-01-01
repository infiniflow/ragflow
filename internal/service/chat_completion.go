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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/observability"
	"ragflow/internal/permission"
)

var (
	errDeliveryUnknown   = errors.New("operation delivery unknown")
	errChatConfigChanged = errors.New("chat settings changed")
	errChatAttachment    = errors.New("attachment unavailable")
	turnIdentifier       = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	turnInstance         = common.GenerateToken()
)

func ValidTurnID(s string) bool { return turnIdentifier.MatchString(s) }

func turnDigest(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func chatDefaultModel(ctx context.Context, chat *entity.Chat) (string, error) {
	if chat.LLMID != "" {
		return "", nil
	}
	return NewModelFactory().DefaultModelReference(permission.WithTenantID(ctx, chat.TenantID), entity.ModelTypeChat)
}

func chatConfigVersion(ctx context.Context, chat *entity.Chat) string {
	ref, err := chatDefaultModel(ctx, chat)
	if err != nil {
		return ""
	}
	return chatVersion(chat, ref)
}

func chatVersion(chat *entity.Chat, defaultRef string) string {
	var datasets []string
	for _, value := range chat.KBIDs {
		if id, ok := value.(string); ok && id != "" {
			datasets = append(datasets, id)
		}
	}
	slices.Sort(datasets)
	prompt := maps.Clone(chat.PromptConfig)
	for key := range prompt {
		if strings.HasSuffix(key, "_api_key") || key == "api_key" {
			delete(prompt, key)
		}
	}
	return turnDigest([]any{chat.LLMID, defaultRef, chat.LLMSetting, chat.DecisionID,
		slices.Compact(datasets), chat.MetaDataFilter, chat.PromptType, prompt, resolveWebSearchProvider(chat.PromptConfig) != nil, chat.Language,
		chat.SimilarityThreshold, chat.VectorSimilarityWeight, chat.TopN, chat.TopK, chat.DoRefer,
		chat.RerankID, chat.RerankCandidatesCount})
}

func modelMessage(msg map[string]any) map[string]any {
	message := make(map[string]any, len(msg))
	for key, value := range msg {
		switch strings.ToLower(key) {
		case "prompt", "usage", "elapsed_ms", "reference", "turn_id", "turn_view", "has_turn_view", "turn_view_version",
			"attempt_id", "client_message_id", "operation_id", "capabilities", "interaction", "phase", "status", "error_code",
			"content_display", "metadata", "mode_fallback", "replay", "turn_replay", "saved", "released", "config_version", "active_turn_id",
			"generation", "owner", "operations", "seq", "block_id", "delta_kind", "queue_enabled", "think_event", "creation", "turn_dataset_ids", "turn_model_ref":
			continue
		}
		message[key] = value
	}
	return message
}

func newChatTurn(sessionID, tenantID, userID, messageID string) *entity.ChatTurn {
	return &entity.ChatTurn{ID: common.GenerateToken(), SessionID: sessionID, TenantID: tenantID, UserID: userID,
		MessageID: messageID, ClientMessageID: common.GenerateToken(), AttemptID: common.GenerateToken(), Owner: turnInstance,
		Phase: turnStarting, Deadline: time.Now().Add(smartReasoningTimeout).UnixMilli()}
}

// completionWriter owns the single ordered stream. It publishes the terminal
// result only after the producer closes and the history transaction settles.
type completionWriter struct {
	session                      *entity.ChatSession
	ctx                          context.Context
	stream                       chan<- string
	streamLost                   bool
	chatID, sessionID, messageID string
	config                       string
	turn                         *entity.ChatTurn
	execution                    *turnExecution
	closedAttempts               map[string]bool
	native, legacy               bool
	omitPrompt                   bool
	transcript                   turnTranscript
	blocks                       turnBlocks
	raw                          strings.Builder
	lastReference                map[string]any
	modeFallback                 *chatModeFallback
}

func (w *completionWriter) send(data string) {
	w.write("data:" + data + "\n\n")
}

func (w *completionWriter) write(frame string) {
	if w.stream == nil || w.streamLost || w.ctx.Err() != nil {
		return
	}
	select {
	case w.stream <- frame:
		return
	default:
	}
	// A stalled HTTP writer cannot hold execution ownership indefinitely.
	// Keep draining the producer and let the client reconcile by receipt.
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case w.stream <- frame:
	case <-w.ctx.Done():
	case <-timer.C:
		w.streamLost = true
		if w.execution != nil {
			w.execution.cancel()
		}
	}
}

func (w *completionWriter) fail(err error) (map[string]any, error) {
	data := map[string]any{"answer": "**ERROR**: " + err.Error(), "reference": []any{}}
	if w.native {
		creation, code := "rejected", "invalid_request"
		switch {
		case errors.Is(err, dao.ErrTurnBusy):
			code = "busy"
		case errors.Is(err, errChatConfigChanged):
			code = "config_changed"
		case errors.Is(err, errChatAttachment):
			code = "attachment_unavailable"
		case errors.Is(err, dao.ErrTurnConflict):
			creation, code = "unknown", "id_conflict"
		case w.turn != nil:
			creation, code = "unknown", "storage_error"
		}
		data = map[string]any{"creation": creation, "error_code": code, "turn_view_version": 1}
	}
	responseCode := common.CodeServerError
	var coded *common.CodedError
	if errors.As(err, &coded) {
		responseCode = coded.Code
	}
	w.send(marshalJSONWithSpaces(sseWrapper{Code: int(responseCode), Message: err.Error(), Data: data}))
	return data, err
}

func turnReceipt(turn *entity.ChatTurn) map[string]any {
	if turn.Phase == "deleted" {
		return map[string]any{"creation": "deleted"}
	}
	data := map[string]any{"creation": "created", "id": turn.MessageID, "session_id": turn.SessionID, "turn_id": turn.ID,
		"attempt_id": turn.AttemptID, "phase": turn.Phase, "last_seq": turn.LastSeq, "saved": turn.Saved,
		"released": turn.ActiveSession == nil, "error_code": turn.ErrorCode, "turn_view_version": 1}
	// A lost terminal frame may have hidden the first turn’s refresh hint.
	if needsChatTitle(turn) {
		data["title_pending"] = true
	}
	return data
}

func (w *completionWriter) receipt(turn *entity.ChatTurn) (map[string]any, error) {
	observability.ObserveChatTurn("duplicate", 0)
	data := turnReceipt(turn)
	data["duplicate"] = true
	w.send(marshalJSONWithSpaces(sseWrapper{Code: 0, Message: "success", Data: data}))
	return data, nil
}

func (w *completionWriter) emit(data map[string]any, frame turnFrame) {
	if w.stream == nil {
		return
	}
	// Deltas and status events have always carried an empty prompt by default.
	if !w.omitPrompt && data["prompt"] == nil {
		data["prompt"] = ""
	}
	data["id"], data["session_id"] = w.messageID, w.sessionID
	if w.native {
		w.turn.LastSeq++
		if w.execution != nil {
			w.execution.lastSeq.Store(int64(w.turn.LastSeq))
		}
		frame.Seq, frame.TurnID, frame.AttemptID = w.turn.LastSeq, w.turn.ID, w.turn.AttemptID
		data["turn_frame"] = frame
	}
	w.send(sseMarshalChunk(sanitizeJSONFloats(data).(map[string]any), w.chatID))
}

func (w *completionWriter) delta(r AsyncChatResult) {
	if w.native && r.DeltaKind == "narration" && r.ThinkEvent == nil {
		return
	}
	marker := ""
	if r.StartToThink {
		marker = "<think>"
	} else if r.EndToThink {
		marker = "</think>"
	}
	text := r.Reasoning + r.Answer
	w.raw.WriteString(marker)
	w.raw.WriteString(text)
	frame := turnFrame{}
	if w.native {
		if r.BlockID == "" {
			w.blocks.identify(&r)
		}
		w.transcript.add(r)
		frame.BlockID, frame.DeltaKind = r.BlockID, r.DeltaKind
		if r.ThinkEvent != nil {
			text = ""
		}
	} else if w.legacy {
		text = w.raw.String()
	} else {
		text = marker + text
	}
	data := map[string]any{"answer": text, "created_at": float64(time.Now().UnixNano()) / 1e9, "think_event": r.ThinkEvent}
	if !w.legacy {
		data["start_to_think"], data["end_to_think"] = r.StartToThink, r.EndToThink
	}
	if w.legacy {
		data["reference"] = w.lastReference
	}
	w.emit(data, frame)
}

func (s *ChatSessionService) runCompletion(w *completionWriter, dialog *entity.Chat, messages []map[string]any, kwargs map[string]any) (map[string]any, error) {
	started := time.Now()
	visible := false
	if w.native {
		if w.turn == nil {
			return w.fail(errors.New("a stored session is required"))
		}
		w.blocks.attempt = w.turn.AttemptID
		w.ctx = context.WithValue(w.ctx, turnAttemptKey{}, w.turn.AttemptID)
		queueEnabled := turnEnabled(dialog.TenantID, "queue")
		w.emit(map[string]any{}, turnFrame{Version: 1, Creation: "created", Phase: turnStarting, Capabilities: &turnCapabilities{}, QueueEnabled: &queueEnabled})
	}
	ctx := w.ctx
	var execution *turnExecution
	var events <-chan turnFrame
	if w.turn != nil {
		ctx, execution = s.startExecution(w, dialog)
		w.execution = execution
		events = execution.events
	}
	ctx = context.WithValue(ctx, reportChatModeFallbackKey{}, func(fallback *chatModeFallback) {
		w.modeFallback = fallback
		w.emit(map[string]any{"mode_fallback": fallback}, turnFrame{})
	})
	results, runErr := s.pipeline.AsyncChat(ctx, dialog, messages, w.stream != nil, kwargs)
	var final AsyncChatResult
	if runErr != nil {
		final = chatFailure(runErr)
	} else {
		var keepalive <-chan time.Time
		if w.native && w.stream != nil {
			tick := time.NewTicker(15 * time.Second)
			defer tick.Stop()
			keepalive = tick.C
		}
		for results != nil {
			var result AsyncChatResult
			var ok bool
			select {
			case <-keepalive:
				w.write(": keep-alive\n\n")
				continue
			case event := <-events:
				w.event(event)
				continue
			case result, ok = <-results:
				if !ok {
					results = nil
					continue
				}
			}
			if final.Final {
				continue
			}
			if w.native && result.AttemptID != "" && result.AttemptID != w.turn.AttemptID {
				if !w.useAttempt(result.AttemptID) {
					continue
				}
				execution.mu.Lock()
				caps := execution.capabilities()
				phase := execution.phase
				execution.mu.Unlock()
				w.emit(map[string]any{}, turnFrame{Phase: phase, Capabilities: &caps})
			}
			if result.Reference != nil {
				w.lastReference = result.Reference
			}
			if !visible && (result.Answer != "" || result.Reasoning != "") && result.DeltaKind != "narration" {
				visible = true
				observability.ObserveChatTurn("first_text", time.Since(started))
			}
			if result.Final {
				final = result
				continue
			}
			w.delta(result)
		}
	}
	if execution != nil {
		stopped := s.stopExecution(execution)
		for len(events) > 0 {
			w.event(<-events)
		}
		if execution.remotePending {
			execution.recordPending(false)
			w.turn.Phase = "recovering"
			w.turn.ErrorCode = "remote_pending"
			w.emit(map[string]any{}, turnFrame{Phase: "recovering", ErrorCode: "remote_pending", Capabilities: &turnCapabilities{}})
			return turnReceipt(w.turn), nil
		}
		if (stopped || w.ctx.Err() != nil || w.streamLost) && (!final.Final || final.Phase == turnFailed) {
			final = AsyncChatResult{Phase: turnInterrupted, Final: true}
		}
		if stopped {
			observability.ObserveChatTurn("interrupt", time.Since(execution.stopStarted))
		}
	}
	if !final.Final {
		if w.stream == nil && !w.native && w.ctx.Err() == nil && w.raw.Len() > 0 {
			final = AsyncChatResult{Final: true, Answer: w.raw.String()}
		} else if w.ctx.Err() != nil || w.streamLost {
			final.Phase = turnInterrupted
		} else {
			final = chatFailure(errors.New("stream ended before final answer"))
		}
	}
	if !w.native && w.stream == nil && w.ctx.Err() != nil {
		final.Phase = turnInterrupted
	} else if !w.native && strings.Contains(final.Answer, "**ERROR**") {
		final.Phase = turnFailed
	}
	if final.Phase == "" {
		final.Phase = turnCompleted
	}
	final.Reference = w.lastReference
	if w.turn == nil {
		if runErr != nil {
			return w.fail(runErr)
		}
		return w.complete(final, turnFrame{}, nil)
	}
	turn := w.turn
	turn.Phase = final.Phase
	if final.Phase == turnFailed {
		turn.ErrorCode = "generation_failed"
	}
	if final.Phase == turnRejected {
		turn.ErrorCode = "input_rejected"
	}
	content := w.raw.String()
	if content == "" || final.AnswerIsAuthoritative || w.stream == nil {
		content = final.Answer
	}
	display := displayText(w.raw.String(), final.Answer)
	frame := turnFrame{}
	if w.native {
		if final.ReplayAnswer != "" {
			content = final.ReplayAnswer
		}
		if final.FinalBlocks != nil {
			w.transcript = turnTranscript{blocks: final.FinalBlocks}
		}
		view, tail := w.transcript.finish(turn.ID, turn.AttemptID, final.Phase, time.Since(started))
		display = final.Answer
		if display == "" {
			display = tail
		}
		if final.VisibleAnswer != nil {
			display = *final.VisibleAnswer
		}
		if final.Phase == turnFailed {
			display = tail
			// The error block is persisted in turn history. Never store raw
			// upstream/driver error text here — it may carry connection strings,
			// tokens, or stack details. Keep a client-safe reason only; the
			// precise cause stays in server logs and the transient failure frame.
			view.Blocks = append(view.Blocks, turnBlock{BlockID: "error", AttemptID: turn.AttemptID, Kind: "error", ErrorCode: turn.ErrorCode, Message: "Generation failed"})
		}
		if final.Phase != turnCompleted {
			display = stripCitations(display)
			for i := range view.Blocks {
				view.Blocks[i].Text = stripCitations(view.Blocks[i].Text)
			}
			final.Reference = nil
			content = display
		}
		final.Answer = display
		frame.View = &view
	}
	var message map[string]any
	if w.native || final.Phase == turnCompleted || final.Phase == turnRejected {
		message = map[string]any{"id": w.messageID, "turn_id": turn.ID, "role": "assistant", "content": content, "content_display": display, "created_at": float64(time.Now().UnixNano()) / 1e9, "status": turn.Phase, "reference": final.Reference}
		message["turn_dataset_ids"] = chatDatasetIDs(dialog)
		if w.native {
			message["turn_view_version"] = 1
		}
		if final.Prompt != "" {
			message["prompt"] = final.Prompt
		}
		attachTurnCost(message, final)
		if w.modeFallback != nil {
			message["mode_fallback"] = w.modeFallback
		}
		if len(final.ToolCallCounts) > 0 {
			message["tool_call_counts"] = final.ToolCallCounts
		}
		if len(final.ToolCallErrors) > 0 {
			message["tool_call_errors"] = final.ToolCallErrors
		}
	}
	if w.native && w.stream != nil {
		turn.LastSeq++
	}
	var titlePending bool
	if err := s.saveTurn(w.ctx, turn, message, frame.View); err != nil {
		if turn.ActiveSession != nil {
			execution.recordPending(true)
		}
		if !w.native {
			return w.fail(err)
		}
	} else {
		titlePending = s.startChatSessionTitle(w.ctx, w.session, turn)
	}
	if w.native {
		if turn.Phase == "deleted" {
			data := turnReceipt(turn)
			if w.stream != nil {
				w.emit(map[string]any{"final": true}, turnFrame{Creation: "deleted", Version: 1, Released: new(true), Saved: new(false), Capabilities: &turnCapabilities{}})
				w.send(marshalJSONWithSpaces(sseWrapper{Code: 0, Message: "success", Data: true}))
				return nil, nil
			}
			return data, nil
		}
		released := turn.ActiveSession == nil
		frame.Version, frame.Creation, frame.Phase, frame.ErrorCode = 1, "created", turn.Phase, turn.ErrorCode
		frame.Capabilities = &turnCapabilities{}
		queueEnabled := turnEnabled(turn.TenantID, "queue")
		frame.QueueEnabled = &queueEnabled
		frame.Saved, frame.Released = &turn.Saved, &released
		frame.View.Phase = turn.Phase
		if w.stream != nil {
			frame.TitlePending = titlePending
			turn.LastSeq--
		}
	} else if runErr != nil {
		return w.fail(runErr)
	}
	return w.complete(final, frame, s)
}

func (w *completionWriter) useAttempt(id string) bool {
	if id == w.turn.AttemptID {
		return true
	}
	if id == "" || w.closedAttempts[id] {
		return false
	}
	if w.closedAttempts == nil {
		w.closedAttempts = make(map[string]bool)
	}
	w.closedAttempts[w.turn.AttemptID] = true
	w.turn.AttemptID = id
	w.transcript.closeText()
	return true
}

func (w *completionWriter) event(frame turnFrame) {
	if !w.native || !w.useAttempt(frame.AttemptID) {
		return
	}
	if item := frame.Interaction; item != nil {
		w.transcript.closeText()
		id := item.RequestID
		if id == "" {
			id = item.OperationID
		}
		frame.BlockID = "i" + id
		snapshot := *item
		snapshot.Questions = nil
		block := turnBlock{Kind: "interaction", AttemptID: frame.AttemptID, BlockID: frame.BlockID, Interaction: &snapshot}
		for i := range w.transcript.blocks {
			if w.transcript.blocks[i].BlockID == block.BlockID {
				w.transcript.blocks[i] = block
				w.emit(map[string]any{}, frame)
				return
			}
		}
		w.transcript.blocks = append(w.transcript.blocks, block)
	}
	w.emit(map[string]any{}, frame)
}

func (s *ChatSessionService) saveTurn(ctx context.Context, turn *entity.ChatTurn, message map[string]any, view *turnView) error {
	update := ConversationHistoryUpdate{Turn: turn, QuestionID: turn.MessageID, Message: message}
	if view != nil && len(view.Blocks) > 0 {
		raw, err := json.Marshal(view)
		if err != nil {
			return err
		}
		update.TurnView = string(raw)
		message["has_turn_view"] = true
	}
	save := func() error {
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return s.chatSessionDAO.UpdateByID(saveCtx, dao.DB, turn.SessionID, map[string]any{"history_update": update})
	}
	if err := save(); err != nil {
		observability.ObserveChatTurn("save_failed", 0)
		turn.Phase, turn.ErrorCode = turnFailed, "save_failed"
		update.Message, update.TurnView = nil, ""
		if retryErr := save(); retryErr == nil {
			turn.ActiveSession = nil
		} else if dao.DB != nil {
			var stored entity.ChatTurn
			readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if readErr := dao.DB.WithContext(readCtx).Where("id = ? AND session_id = ?", turn.ID, turn.SessionID).Take(&stored).Error; readErr == nil && stored.ActiveSession == nil {
				*turn = stored
				if turn.Saved {
					return nil
				}
			}
		}
		return fmt.Errorf("save turn: %w", err)
	}
	turn.Saved, turn.ActiveSession = message != nil && turn.Phase != "deleted", nil
	return nil
}

func (w *completionWriter) complete(final AsyncChatResult, frame turnFrame, s *ChatSessionService) (map[string]any, error) {
	data := completionPayload(final)
	if !w.omitPrompt {
		data["prompt"] = final.Prompt
	}
	if w.modeFallback != nil {
		data["mode_fallback"] = w.modeFallback
	}
	data["id"], data["session_id"] = w.messageID, w.sessionID
	if w.chatID != "" {
		data["chat_id"] = w.chatID
	}
	if w.stream != nil {
		if w.legacy && !final.AnswerIsAuthoritative && w.raw.Len() > 0 && final.Phase == turnCompleted {
			data["answer"] = w.raw.String()
		}
		w.emit(data, frame)
		w.send(marshalJSONWithSpaces(sseWrapper{Code: 0, Message: "success", Data: true}))
		return nil, nil
	}
	if s != nil && !w.native {
		ref := final.Reference
		if ref == nil {
			ref = map[string]any{"doc_aggs": []any{}}
		}
		ref["chunks"] = s.chunksFormat(ref)
		data["reference"] = ref
	}
	if w.native {
		for key, value := range turnReceipt(w.turn) {
			if key != "last_seq" {
				data[key] = value
			}
		}
		data["turn_view"], data["capabilities"] = frame.View, frame.Capabilities
	}
	return sanitizeJSONFloats(data).(map[string]any), nil
}

func completionPayload(r AsyncChatResult) map[string]any {
	data := map[string]any{"answer": r.Answer, "reference": r.Reference, "audio_binary": r.AudioBinary, "final": true}
	attachTurnCost(data, r)
	if r.CreatedAt != 0 {
		data["created_at"] = r.CreatedAt
	}
	if r.ElapsedSeconds > 0 {
		data["elapsed_seconds"] = r.ElapsedSeconds
	}
	if len(r.ToolCallCounts) > 0 {
		data["tool_call_counts"] = r.ToolCallCounts
	}
	if len(r.ToolCallErrors) > 0 {
		data["tool_call_errors"] = r.ToolCallErrors
	}
	if len(r.ToolErrorSamples) > 0 {
		data["tool_error_samples"] = r.ToolErrorSamples
	}
	if len(r.RetrievedDocIDs) > 0 {
		data["retrieved_docids"] = r.RetrievedDocIDs
	}
	if len(r.ServedDocIDs) > 0 {
		data["served_docids"] = r.ServedDocIDs
	}
	if len(r.DeepReadChunkIDs) > 0 {
		data["deep_read_chunk_ids"] = r.DeepReadChunkIDs
	}
	if len(r.ShallowReadChunkIDs) > 0 {
		data["shallow_read_chunk_ids"] = r.ShallowReadChunkIDs
	}
	if r.DeepReadChunks > 0 {
		data["deep_read_chunks"] = r.DeepReadChunks
	}
	if r.ShallowReadChunks > 0 {
		data["shallow_read_chunks"] = r.ShallowReadChunks
	}
	if r.Compactions > 0 {
		data["compactions"] = r.Compactions
	}
	return data
}
