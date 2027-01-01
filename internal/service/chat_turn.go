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
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/observability"
)

const (
	turnStarting    = "starting"
	turnRunning     = "running"
	turnWaiting     = "waiting_input"
	turnStopping    = "stopping"
	turnCompleted   = "completed"
	turnInterrupted = "interrupted"
	turnRejected    = "rejected"
	turnFailed      = "failed"
	maxTurnView     = 128 << 10
	maxStepSummary  = 2 << 10
)

func chatFailure(err error) AsyncChatResult {
	return AsyncChatResult{Answer: "**ERROR**: " + err.Error(), Phase: turnFailed, Final: true}
}

// failureText returns the user-facing reason carried by a failed result.
// Pipeline failures encode the reason in Answer behind a "**ERROR**: " prefix;
// keeping the extraction here gives both the native web and embed-web writers
// one source for a precise, human-readable error message.
func (r AsyncChatResult) failureText() string {
	return strings.TrimPrefix(r.Answer, "**ERROR**: ")
}

// TurnOptions is consumed by the session, before generation parameters reach a model.
type TurnOptions struct {
	Version         int    `json:"turn_view_version"`
	ClientMessageID string `json:"client_message_id"`
	ConfigVersion   string `json:"config_version"`
	IncludePrompt   *bool  `json:"-"`
}

type turnOptionsKey struct{}
type turnAttemptKey struct{}

func pipelineBlocks(ctx context.Context) *turnBlocks {
	attempt, _ := ctx.Value(turnAttemptKey{}).(string)
	if attempt == "" {
		return nil
	}
	return &turnBlocks{attempt: attempt, execution: currentExecution(ctx)}
}

func WithTurnOptions(ctx context.Context, options TurnOptions) context.Context {
	return context.WithValue(ctx, turnOptionsKey{}, options)
}

type turnCapabilities struct {
	Steer     bool `json:"steer"`
	Interrupt bool `json:"interrupt"`
	AskUser   bool `json:"ask_user"`
}

type turnInteraction struct {
	Kind        string          `json:"kind"`
	Status      string          `json:"status"`
	RequestID   string          `json:"request_id,omitempty"`
	OperationID string          `json:"operation_id,omitempty"`
	Summary     string          `json:"summary,omitempty"`
	Questions   json.RawMessage `json:"questions,omitempty"`
}

type turnFrame struct {
	TitlePending bool              `json:"title_pending,omitempty"`
	Version      int               `json:"turn_view_version,omitempty"`
	QueueEnabled *bool             `json:"queue_enabled,omitempty"`
	Creation     string            `json:"creation,omitempty"`
	TurnID       string            `json:"turn_id,omitempty"`
	AttemptID    string            `json:"attempt_id,omitempty"`
	Seq          int               `json:"seq,omitempty"`
	Phase        string            `json:"phase,omitempty"`
	Capabilities *turnCapabilities `json:"capabilities,omitempty"`
	BlockID      string            `json:"block_id,omitempty"`
	DeltaKind    string            `json:"delta_kind,omitempty"`
	Interaction  *turnInteraction  `json:"interaction,omitempty"`
	Saved        *bool             `json:"saved,omitempty"`
	Released     *bool             `json:"released,omitempty"`
	ErrorCode    string            `json:"error_code,omitempty"`
	View         *turnView         `json:"turn_view,omitempty"`
}

type turnView struct {
	Version   int         `json:"version"`
	TurnID    string      `json:"turn_id"`
	Phase     string      `json:"phase"`
	ElapsedMS int64       `json:"elapsed_ms"`
	Blocks    []turnBlock `json:"blocks"`
}

type turnBlock struct {
	BlockID       string           `json:"block_id"`
	AttemptID     string           `json:"attempt_id"`
	Kind          string           `json:"kind"`
	Text          string           `json:"text,omitempty"`
	CallID        string           `json:"call_id,omitempty"`
	Stage         string           `json:"stage,omitempty"`
	Tool          string           `json:"tool,omitempty"`
	Args          string           `json:"args,omitempty"`
	Summary       string           `json:"summary,omitempty"`
	Status        string           `json:"status,omitempty"`
	DurationMS    *int64           `json:"duration_ms,omitempty"`
	ExitCode      *int             `json:"exit_code,omitempty"`
	Interaction   *turnInteraction `json:"interaction,omitempty"`
	ErrorCode     string           `json:"error_code,omitempty"`
	Message       string           `json:"message,omitempty"`
	OmittedBlocks int              `json:"omitted_blocks,omitempty"`
	OmittedBytes  int              `json:"omitted_bytes,omitempty"`
}

func clipTurnText(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// Assign IDs before filtering so delayed text and the stored snapshot share identity.
type turnBlocks struct {
	execution   *turnExecution
	boundary    uint64
	attempt     string
	next        int
	thinking    bool
	currentID   string
	currentKind string
	calls       map[string]string
}

func (b *turnBlocks) newID() string {
	b.next++
	return "b" + strconv.Itoa(b.next)
}

func (b *turnBlocks) retry() {
	if b == nil {
		return
	}
	b.identify(&AsyncChatResult{AttemptID: common.GenerateToken()})
	if e := b.execution; e != nil {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.owner.AttemptID = b.attempt
	}
}

func (b *turnBlocks) identify(r *AsyncChatResult) {
	if b.execution != nil {
		if boundary := b.execution.boundary.Load(); boundary != b.boundary {
			b.currentID = ""
			b.boundary = boundary
		}
	}
	if r.AttemptID != "" && r.AttemptID != b.attempt {
		b.attempt, b.currentID, b.calls, b.thinking = r.AttemptID, "", nil, false
	}
	if b.attempt == "" {
		b.attempt = common.GenerateToken()
	}
	r.AttemptID = b.attempt
	if r.StartToThink || r.EndToThink {
		b.thinking = r.StartToThink
		b.currentID = ""
	}
	if r.Final {
		return
	}
	if step := r.ThinkEvent; step != nil {
		b.currentID = ""
		r.DeltaKind = "narration"
		r.BlockID = b.calls[step.CallID]
		if r.BlockID == "" {
			r.BlockID = b.newID()
			if step.CallID != "" {
				if b.calls == nil {
					b.calls = make(map[string]string)
				}
				b.calls[step.CallID] = r.BlockID
			}
		}
		if step.Kind == "tool_result" {
			delete(b.calls, step.CallID)
		}
		return
	}
	if r.Reasoning == "" && r.Answer == "" {
		return
	}
	r.DeltaKind = "answer"
	if b.thinking || r.Reasoning != "" {
		r.DeltaKind = "reasoning"
	}
	if b.currentID == "" || r.DeltaKind != b.currentKind {
		b.currentID, b.currentKind = b.newID(), r.DeltaKind
	}
	r.BlockID = b.currentID
}

// Only the active text builder grows on a token. Closed blocks are immutable
// except for tool outcomes and question resolution.
type turnTranscript struct {
	blocks  []turnBlock
	index   map[string]int
	active  turnBlock
	text    strings.Builder
	started time.Time
	omitted int
}

func (t *turnTranscript) closeText() {
	if t.text.Len() == 0 {
		return
	}
	t.active.Text = t.text.String()
	if t.active.Kind == "reasoning" {
		t.active.DurationMS = new(time.Since(t.started).Milliseconds())
	}
	t.blocks = append(t.blocks, t.active)
	t.text.Reset()
	t.active = turnBlock{}
}

func (t *turnTranscript) add(r AsyncChatResult) {
	if r.StartToThink || r.EndToThink || r.BlockID != t.active.BlockID {
		t.closeText()
	}
	if r.BlockID == "" {
		return
	}
	if step := r.ThinkEvent; step != nil {
		if t.index == nil {
			t.index = make(map[string]int)
		}
		i, found := t.index[r.BlockID]
		if !found {
			if step.Kind == "tool_result" {
				observability.ObserveChatTurn("unpaired_result", 0)
			}
			i = len(t.blocks)
			t.index[r.BlockID] = i
			t.blocks = append(t.blocks, turnBlock{BlockID: r.BlockID, AttemptID: r.AttemptID, Kind: "tool", CallID: step.CallID, Tool: step.Tool, Stage: step.Stage})
		}
		block := &t.blocks[i]
		if step.Kind == "tool_call" && block.Status != "" {
			return
		}
		block.Status, block.DurationMS = step.Status, step.DurationMS
		block.ExitCode = step.ExitCode
		if block.Status == "" {
			block.Status = "completed"
			if step.Kind == "tool_call" {
				block.Status = "running"
			}
		}
		if step.Args != "" {
			block.Args = clipTurnText(step.Args, maxStepSummary)
		}
		block.Summary = clipTurnText(step.Summary, maxStepSummary)
		t.omitted += len(step.Summary) - len(block.Summary)
		return
	}
	if t.text.Len() == 0 {
		t.active = turnBlock{BlockID: r.BlockID, AttemptID: r.AttemptID, Kind: r.DeltaKind}
		t.started = time.Now()
	}
	t.text.WriteString(r.Reasoning)
	t.text.WriteString(r.Answer)
}

func (t *turnTranscript) finish(id, attempt, phase string, elapsed time.Duration) (turnView, string) {
	t.closeText()
	answer := ""
	if n := len(t.blocks); n > 0 && t.blocks[n-1].Kind == "answer" {
		answer = t.blocks[n-1].Text
		t.blocks = t.blocks[:n-1]
	}
	view := turnView{Version: 1, TurnID: id, Phase: phase, ElapsedMS: elapsed.Milliseconds(), Blocks: []turnBlock{}}
	// Reserve space for the envelope and omission counts. Measure encoded
	// bytes: escaping Markdown and URLs can expand text considerably.
	remaining := maxTurnView - 512
	omitted := turnBlock{BlockID: "omitted", AttemptID: attempt, Kind: "truncated", OmittedBytes: t.omitted}
	for _, block := range t.blocks {
		if block.Status == "running" || block.Status == "inProgress" {
			block.Status = "interrupted"
		}
		raw, _ := json.Marshal(block)
		if len(raw)+1 > remaining {
			omitted.OmittedBlocks++
			omitted.OmittedBytes += len(raw)
			continue
		}
		remaining -= len(raw) + 1
		view.Blocks = append(view.Blocks, block)
	}
	if omitted.OmittedBytes > 0 {
		view.Blocks = append(view.Blocks, omitted)
	}
	return view, answer
}
