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

// Package component — Message component (T3).
//
// Message is the canvas terminal output node. It resolves a
// Jinja2-style {{...}} template against the current *CanvasState
// and (optionally) emits the result as a single SSE chunk.
//
// Capabilities:
//   - output_format rendering (html / Markdown / plain) via render.go
//   - auto_play → TTS engine dispatch via internal/agent/audio
//   - download extraction from inputs (the {doc_id, filename,
//     mime_type} walk from Python's _extract_downloads)
//   - memory_save persistence via the registered MemorySaver
//     (default stub returns ErrMemoryServiceMissing until a real
//     implementation is wired at boot)
package component

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"ragflow/internal/agent/audio"
	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/compliance"

	"gorm.io/gorm"
)

const componentNameMessage = "Message"

// MessageComponent is the canvas terminal output node. It owns
// the resolved text template as a per-instance field — the factory
// sets it from the DSL params at build time, and Invoke falls back
// to it when the input map does not carry a fresh "text" override.
//
// Per-instance format / TTS / memory config lets the build-time
// DSL declarations take effect without input-map plumbing.
type MessageComponent struct {
	name         string
	text         string
	outputFormat OutputFormat
	autoPlay     audio.Engine
	voice        string
	lang         string
	memoryIDs    []string
	userID       string
}

// NewMessageComponent constructs a Message component. The params map
// may carry:
//
//   - "text"          (string) — the canonical v2 name
//   - "content"       (string | []string | []any) — the v1 name
//   - "output_format" (string) — "html" | "markdown" | "plain"
//   - "auto_play"     (bool | string) — TTS engine toggle
//     (true → "gtts", string → that engine name)
//   - "voice"         (string) — TTS voice hint
//   - "lang"          (string) — TTS language tag
//   - "memory_ids"    ([]string | []any) — list of memory
//     stores to persist into when memory_save=true
//
// At least one of text/content must produce a non-empty string;
// otherwise the node emits an empty content (it is the canvas
// terminal, so a runtime error would be louder than a missing
// template).
func NewMessageComponent(params map[string]any) (Component, error) {
	tpl := extractMessageText(params)
	format := OutputFormatPlain
	if v, ok := params["output_format"].(string); ok {
		format = OutputFormat(v)
	}
	engine, voice, lang := extractAudioConfig(params)
	memIDs := extractMemoryIDsFromAny(params["memory_ids"])
	userID, _ := params["user_id"].(string)
	return &MessageComponent{
		name:         componentNameMessage,
		text:         tpl,
		outputFormat: format,
		autoPlay:     engine,
		voice:        voice,
		lang:         lang,
		memoryIDs:    memIDs,
		userID:       userID,
	}, nil
}

// extractAudioConfig reads auto_play / voice / lang from the
// params map. auto_play=true → EngineGTTS; auto_play="edge-tts"
// → EngineEdge; false/missing → EngineEmpty. The string form
// is preferred when the user typed a specific engine name.
func extractAudioConfig(params map[string]any) (audio.Engine, string, string) {
	var engine audio.Engine
	if v, ok := params["auto_play"]; ok {
		switch x := v.(type) {
		case bool:
			if x {
				engine = audio.EngineGTTS
			}
		case string:
			engine = audio.Engine(x)
		}
	}
	voice, _ := params["voice"].(string)
	lang, _ := params["lang"].(string)
	return engine, voice, lang
}

// extractMessageText reads text / content from params in the v1 / v2
// order documented on NewMessageComponent. Returns the empty string
// when neither key is present or content has no string entries.
func extractMessageText(params map[string]any) string {
	if v, ok := params["text"].(string); ok {
		return v
	}
	if v, ok := params["content"]; ok {
		switch x := v.(type) {
		case string:
			return x
		case []string:
			return strings.Join(x, "")
		case []any:
			content := make([]string, 0, len(x))
			for _, item := range x {
				if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
					content = append(content, s)
				}
			}
			return strings.Join(content, "")
		}
	}
	return ""
}

// Name returns the registered component name.
func (m *MessageComponent) Name() string { return m.name }

// Invoke resolves inputs["text"] (or the per-instance text seeded
// from params at build time) as a template against the current
// *CanvasState and returns the resolved string at outputs["content"].
//
// Message Invoke behaviour:
//   - input-format override: inputs["output_format"] wins over the
//     per-instance format so an orchestrator can re-render
//     downstream
//   - downloads: walks inputs for {doc_id, filename, mime_type}
//     entries; sets outputs["downloads"] when any are present
//   - auto_play: when m.autoPlay is non-empty, dispatches the
//     resolved content through the registered audio.Synthesizer
//     and surfaces base64 audio under outputs["audio"]
//   - memory_save: when true, calls the registered MemorySaver
//     with the resolved content (errors are surfaced but not fatal
//     so a missing memory service does not break the message)
//
// inputs["text"] takes precedence over the per-instance text so the
// same node can be reused with different templates at run time when
// the orchestrator wants to override the DSL-declared value.
func (m *MessageComponent) Invoke(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	state, err := runtime.GetStateFromContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("Message: %w", err)
	}
	if state == nil {
		return nil, fmt.Errorf("Message: nil canvas state")
	}

	// A configured Message template is authoritative. The canvas edge also
	// carries the upstream output map, whose generic `content` field must not
	// override an explicit attachment/result selection. An explicit runtime
	// `text` input remains an override for callers that use the component
	// dynamically.
	text, hasRuntimeText := "", false
	if _, ok := inputs["text"]; ok {
		text, hasRuntimeText = extractMessageText(inputs), true
	}
	if !hasRuntimeText && m.text != "" {
		text = m.text
	}
	if text == "" && !hasRuntimeText {
		text = extractMessageText(inputs)
	}
	if text == "" {
		text = formalizedContentFallback(inputs)
	}

	// A direct Agent→Message edge stores a lazy DeferredStream in the Agent
	// output. Message is the owner of that stream: opening it here preserves
	// Python's partial(async_generator) execution order and makes this node the
	// only visible SSE producer.
	resolved, streamed, streamErr := m.resolveDeferredTemplate(ctx, text, state)
	if streamErr != nil {
		return nil, streamErr
	}

	// Extract downloads. Walks inputs for download-info maps so
	// callers can attach binaries to the message body.
	downloads := ExtractDownloads(resolved)
	if downloads == nil {
		downloads = make([]DownloadInfo, 0)
	}
	if len(downloads) > 0 && downloadInfoString(resolved) {
		resolved = ""
	}
	for key, v := range inputs {
		if key == "text" {
			continue
		}
		downloads = appendUniqueDownloads(downloads, ExtractDownloads(v))
	}

	// Pick the effective output format. inputs["output_format"]
	// overrides the per-instance declaration so the orchestrator can
	// re-render downstream.
	format := m.outputFormat
	if v, ok := inputs["output_format"].(string); ok {
		format = OutputFormat(v)
	}

	rendered := ""
	if resolved != "" {
		rendered = Render(RenderRequest{
			Format: format,
			Text:   resolved,
		})
	}
	// The runtime emitter owns Agent-to-Message de-duplication. It suppresses
	// only an exact copy of content already streamed by an upstream Agent, so a
	// Message node that intentionally transforms the answer is still visible.
	if rendered != "" && !streamed {
		// Shared streams render once per template. Split only model substitutions,
		// leaving literals and the stored Message output intact.
		presented := rendered
		if runtime.HasMessageContentSplitter(ctx) {
			var reasoning string
			presented, reasoning = splitMessageTemplate(ctx, state, text, format, rendered, make(map[string]bool))
			if reasoning != "" {
				runtime.EmitCanvasMessageEvent(ctx, reasoning, runtime.MessageReasoning)
			}
			if presented != rendered || reasoning != "" {
				runtime.RememberMessagePresentation(ctx, state, rendered, presented, reasoning)
			}
		}
		runtime.EmitCanvasMessage(ctx, presented)
	}

	// Python's Message output schema always contains downloads, including an
	// empty list. Keeping the key is also important for the full terminal
	// output recorded in Canvas history between conversation turns.
	out := map[string]any{
		"content":   rendered,
		"downloads": downloads,
	}
	safeResolved := compliance.FilterText(ctx, resolved)
	safeRendered := compliance.FilterText(ctx, rendered)

	// File export (the "Download file type" selector). Python's
	// _convert_content receives the resolved, un-rendered content and
	// converts it via pypandoc/pandas; each format writer owns its own
	// markdown handling. Exporting the format-rendered string instead
	// would double-process the body (html export would ship the escaped
	// text as literal content). Failures are logged, never fatal —
	// mirroring Python's try/except around the conversion.
	if exportFmt := messageExportFormat(string(format)); exportFmt != "" && resolved != "" {
		attachment, exportErr := exportMessageAttachment(ctx, exportFmt, safeResolved)
		if exportErr != nil {
			common.Error("Message: export attachment failed", exportErr)
		} else if attachment != nil {
			out["attachment"] = attachment
		}
	}

	// auto_play TTS dispatch. The audio bytes are returned under
	// outputs["audio"] as a structured envelope; the SSE layer
	// can choose to forward them on a separate event channel.
	if m.autoPlay != audio.EngineEmpty {
		engine := m.autoPlay
		if v, ok := inputs["auto_play"]; ok {
			switch x := v.(type) {
			case bool:
				if x {
					engine = audio.EngineGTTS
				}
			case string:
				engine = audio.Engine(x)
			}
		}
		voice := m.voice
		if v, ok := inputs["voice"].(string); ok && v != "" {
			voice = v
		}
		lang := m.lang
		if v, ok := inputs["lang"].(string); ok && v != "" {
			lang = v
		}
		synth := audio.GetSynthesizer()
		resp, ttsErr := synth.Synthesize(ctx, audio.SynthesizeRequest{
			Engine: engine,
			Text:   safeRendered,
			Voice:  voice,
			Lang:   lang,
		})
		if ttsErr != nil {
			// TTS failures are non-fatal — the textual content is
			// already in `content`. Surface the error under a
			// dedicated key so callers can decide whether to retry.
			out["audio_error"] = ttsErr.Error()
		} else if resp != nil && len(resp.Audio) > 0 {
			out["audio"] = map[string]any{
				"media_type": resp.MediaType,
				// Base64 is the standard SSE wire shape for
				// binary payloads.
				"data_b64": resp.Audio,
			}
		}
	}

	// Memory persistence. The call is best-effort: a missing
	// memory service returns ErrMemoryServiceMissing which we
	// surface under outputs["memory_error"] so the message still
	// flows.
	//
	// The effective memory IDs come from inputs (runtime override)
	// or fall back to the DSL-declared m.memoryIDs. This matches
	// the Python Message component, which saves whenever
	// memory_ids is non-empty.
	memIDs := extractMemoryIDs(inputs)
	if len(memIDs) == 0 {
		memIDs = m.memoryIDs
	}
	if len(memIDs) > 0 {
		userID := m.userID
		// If userID is a canvas variable reference (e.g. "{cpn@user_id}"),
		// resolve it against the current state. Mirrors Python's
		// agent/component/message.py:569-571.
		if userID != "" && runtime.VarRefPattern.MatchString(userID) {
			userID = runtime.ResolveTemplateForDisplay(userID, state)
		}
		if userID == "" {
			userID = stringFromStateSys(state, "user_id")
		}
		saver := GetMemorySaver()
		saveErr := saver.Save(ctx, MemorySaveRequest{
			MemoryIDs:     memIDs,
			UserID:        userID,
			AgentID:       memoryAgentID(state),
			SessionID:     memorySessionID(state),
			UserInput:     stringFromStateSys(state, "query"),
			AgentResponse: safeRendered,
		})
		if saveErr != nil {
			out["memory_error"] = saveErr.Error()
			common.Error("Message: memory_save failed", saveErr)
		}
	}

	return out, nil
}

func memoryAgentID(state *runtime.CanvasState) string {
	if agentID := stringFromStateSys(state, "agent_id"); agentID != "" {
		return agentID
	}
	if canvasID := stringFromStateSys(state, "canvas_id"); canvasID != "" {
		return canvasID
	}
	if state == nil {
		return ""
	}
	return state.SessionID
}

func memorySessionID(state *runtime.CanvasState) string {
	if sessionID := stringFromStateSys(state, "session_id"); sessionID != "" {
		return sessionID
	}
	if state == nil {
		return ""
	}
	return state.RunID
}

func splitModelReference(ctx context.Context, state *runtime.CanvasState, ref, value string, visiting map[string]bool) (string, string) {
	source := runtime.MessageSourceFromContext(ctx, state, ref)
	if source.Split != nil {
		answer, inline := source.Split(value, true)
		return answer, source.Thinking + inline
	}
	// A resumed run has stored Message content but no presentation cache.
	// Reconstruct only if its template still renders the exact stored value.
	if source.Params == nil || visiting[ref] {
		return value, ""
	}
	text := extractMessageText(source.Params)
	format, _ := source.Params["output_format"].(string)
	resolved := runtime.ResolveTemplateForDisplay(text, state)
	if Render(RenderRequest{Format: OutputFormat(format), Text: resolved}) != value {
		return value, ""
	}
	visiting[ref] = true
	defer delete(visiting, ref)
	return splitMessageTemplate(ctx, state, text, OutputFormat(format), value, visiting)
}

func splitMessageTemplate(ctx context.Context, state *runtime.CanvasState, text string, format OutputFormat, rendered string, visiting map[string]bool) (string, string) {
	changed := false
	var reasoning strings.Builder
	visible := runtime.VarRefPattern.ReplaceAllStringFunc(text, func(match string) string {
		ref := runtime.VarRefPattern.FindStringSubmatch(match)[1]
		value := runtime.ResolveTemplateForDisplay(match, state)
		answer, thought := splitModelReference(ctx, state, ref, value, visiting)
		reasoning.WriteString(thought)
		changed = changed || answer != value
		return answer
	})
	if !changed {
		return rendered, reasoning.String()
	}
	return Render(RenderRequest{Format: format, Text: visible}), reasoning.String()
}

// resolveDeferredTemplate resolves a Message template while consuming any
// lazy Agent stream it references. It returns the complete visible text and a
// flag indicating whether the template was presented incrementally.
func (m *MessageComponent) resolveDeferredTemplate(ctx context.Context, text string, state *runtime.CanvasState) (string, bool, error) {
	matches := runtime.VarRefPattern.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return text, false, nil
	}
	// Ordinary Message templates are rendered and emitted once by Invoke.
	// Only templates that actually reference a DeferredStream belong to the
	// incremental presentation path below.  Emitting literals/normal variable
	// values here and then emitting the fully rendered string in Invoke would
	// produce duplicate SSE message events for every non-deferred template.
	hasDeferred := false
	shared := false
	for _, match := range matches {
		ref := text[match[2]:match[3]]
		value, _ := state.GetVar(ref)
		if value == nil {
			if nodeID, _, ok := strings.Cut(ref, "@"); ok {
				value, _ = state.GetVar(nodeID + "@content")
			}
		}
		if deferred, ok := value.(*runtime.DeferredStream); ok && deferred != nil && deferred.Open != nil {
			hasDeferred = true
			if deferred.Shared {
				shared = true
				break
			}
		}
	}
	if !hasDeferred {
		if _, err := runtime.ResolveTemplate(text, state); err != nil && !optionalMissingAttachmentRefs(text, state) {
			return "", false, err
		}
		return runtime.ResolveTemplateForDisplay(text, state), false, nil
	}
	// Parallel templates share one model call, but each Message owns its
	// presentation. Let Invoke emit each fully rendered template once.
	emitText := func(s string) {
		if !shared {
			runtime.EmitCanvasMessageEvent(ctx, s, runtime.MessageAnswer)
		}
	}
	var out strings.Builder
	last := 0
	for _, match := range matches {
		start, end := match[0], match[1]
		refStart, refEnd := match[2], match[3]
		literal := text[last:start]
		if literal != "" {
			emitText(literal)
			out.WriteString(literal)
		}
		ref := text[refStart:refEnd]
		deferredNodeID := ""
		value, _ := state.GetVar(ref)
		if value == nil {
			if nodeID, _, ok := strings.Cut(ref, "@"); ok {
				deferredNodeID = nodeID
				value, _ = state.GetVar(deferredNodeID + "@content")
			}
		}
		deferred, ok := value.(*runtime.DeferredStream)
		if !ok || deferred == nil || deferred.Open == nil {
			resolved := runtime.ResolveTemplateForDisplay(text[start:end], state)
			if !shared {
				answer, thought := splitModelReference(ctx, state, ref, resolved, make(map[string]bool))
				if thought != "" {
					runtime.EmitCanvasMessageEvent(ctx, thought, runtime.MessageReasoning)
				}
				emitText(answer)
			}
			out.WriteString(resolved)
			last = end
			continue
		}

		inThinking := false
		visible := strings.Builder{}
		var sink runtime.AgentDeltaSink
		var finish func()
		if !shared && deferredNodeID == "" {
			present := func(contentDelta, reasoningDelta string) {
				if reasoningDelta != "" {
					if !inThinking {
						runtime.EmitCanvasMessageEvent(ctx, "", runtime.MessageThinkingStart)
						inThinking = true
					}
					runtime.EmitCanvasMessageEvent(ctx, reasoningDelta, runtime.MessageReasoning)
				}
				if contentDelta != "" {
					if inThinking {
						runtime.EmitCanvasMessageEvent(ctx, "", runtime.MessageThinkingEnd)
						inThinking = false
					}
					runtime.EmitCanvasMessageEvent(ctx, contentDelta, runtime.MessageAnswer)
				}
			}
			split := runtime.MessageSourceFromContext(ctx, state, ref).Split
			sink = func(content, reasoning string) {
				visible.WriteString(content)
				if split != nil && content != "" {
					answer, inline := split(content, false)
					present(answer, reasoning+inline)
					return
				}
				present(content, reasoning)
			}
			if split != nil {
				finish = func() { present(split("", true)) }
			}
		}
		result, err := deferred.Open(ctx, sink)
		if finish != nil {
			finish()
		}
		if inThinking {
			runtime.EmitCanvasMessageEvent(ctx, "", runtime.MessageThinkingEnd)
		}
		targetNodeID := deferredNodeID
		if targetNodeID == "" && strings.Contains(ref, "@") {
			targetNodeID, _, _ = strings.Cut(ref, "@")
		}
		if targetNodeID != "" && result != nil {
			// Keep the deferred handle discoverable by readers of other fields
			// until all those fields are available.
			for key, output := range result {
				if key != "content" {
					state.SetVar(targetNodeID, key, output)
				}
			}
			if content, ok := result["content"]; ok {
				state.SetVar(targetNodeID, "content", content)
			}
		}
		if err != nil {
			if targetNodeID != "" {
				state.SetVar(targetNodeID, "content", "**ERROR**: "+runtime.MarkdownSafeErrorText(err))
				runtime.CompleteDeferredNode(ctx, targetNodeID, err)
			}
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return "", true, &runtime.DeferredStreamError{Err: err}
			}
			// Eino reuses nested graph errors, discarding outer wrappers; keep
			// ordinary stream failures as text so the deferred marker survives.
			return "", true, &runtime.DeferredStreamError{Text: "**ERROR**: " + runtime.MarkdownSafeErrorText(err)}
		}
		if resultErr, _ := result["_ERROR"].(string); strings.TrimSpace(resultErr) != "" {
			if targetNodeID != "" {
				state.SetVar(targetNodeID, "content", resultErr)
				runtime.CompleteDeferredNode(ctx, targetNodeID, errors.New(resultErr))
			}
			return "", true, &runtime.DeferredStreamError{Text: resultErr}
		}
		finalText := visible.String()
		if result != nil {
			if completedContent, ok := result["content"].(string); ok {
				finalText = completedContent
			}
		}
		if targetNodeID != "" {
			runtime.CompleteDeferredNode(ctx, targetNodeID, nil)
		}
		resolved := runtime.ResolveTemplateForDisplay(text[start:end], state)
		if strings.HasSuffix(ref, "@content") {
			resolved = finalText
		}
		if sink == nil {
			emitText(resolved)
		}
		out.WriteString(resolved)
		last = end
	}
	if last < len(text) {
		tail := text[last:]
		emitText(tail)
		out.WriteString(tail)
	}
	if _, err := runtime.ResolveTemplate(text, state); err != nil && !optionalMissingAttachmentRefs(text, state) {
		return "", !shared, err
	}
	return out.String(), !shared, nil
}

// Attachment outputs are optional side-channel values. A Message that asks
// for an attachment must still be able to emit an empty text body when the
// upstream branch produced no file; ordinary missing references remain hard
// errors.
func optionalMissingAttachmentRefs(text string, state *runtime.CanvasState) bool {
	for _, ref := range runtime.ExtractRefs(text) {
		value, err := state.GetVar(ref)
		if err != nil || value != nil {
			continue
		}
		if !strings.HasSuffix(ref, "@attachment") && !strings.HasSuffix(ref, "@attachments") {
			return false
		}
	}
	return true
}

// extractMemoryIDs normalises a memory_ids value from inputs /
// params. Accepts []string and []any[string].
func extractMemoryIDs(inputs map[string]any) []string {
	return extractMemoryIDsFromAny(inputs["memory_ids"])
}

// extractMemoryIDsFromAny normalises a memory_ids value from any
// source (DSL params or runtime inputs). Accepts []string and
// []any[string].
func extractMemoryIDsFromAny(v any) []string {
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func formalizedContentFallback(inputs map[string]any) string {
	if inputs == nil {
		return ""
	}
	if text, _ := inputs["formalized_content"].(string); strings.TrimSpace(text) != "" {
		return text
	}
	return ""
}

// stringFromStateSys reads a sys-level state value. Returns ""
// when state or the key is missing. Used by the memory-save path
// to pull the user's original query.
func stringFromStateSys(state *runtime.CanvasState, key string) string {
	if state == nil {
		return ""
	}
	if v, ok := state.GetSys(key); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// Stream resolves the message and emits the content chunk. The outer
// Agent SSE handler owns the final [DONE] frame, matching Python's
// agent_api.py rather than leaking a component-local done marker.
func (m *MessageComponent) Stream(ctx context.Context, db *gorm.DB, inputs map[string]any) (<-chan map[string]any, error) {
	ch := make(chan map[string]any, 16)
	go func() {
		defer close(ch)
		result, err := m.Invoke(ctx, db, inputs)
		if err != nil {
			select {
			case ch <- map[string]any{"error": err.Error()}:
			case <-ctx.Done():
			}
			return
		}
		text, _ := result["content"].(string)
		select {
		case ch <- map[string]any{"content": text, "thinking": ""}:
		case <-ctx.Done():
		}
	}()
	return ch, nil
}

// Inputs returns the public parameter surface. Field types match
// the Python DSL contract (text template, stream toggle,
// memory_save toggle).
func (m *MessageComponent) Inputs() map[string]string {
	return map[string]string{
		"text":          "Template string with {{...}} references; resolved against the canvas state.",
		"stream":        "When true, the resolved content is delivered as an SSE stream.",
		"memory_save":   "When true, persist the message via the registered MemorySaver (default stub returns ErrMemoryServiceMissing).",
		"memory_ids":    "List of memory-store IDs to persist into (used when memory_save=true).",
		"output_format": "'html' | 'markdown' | 'plain' rendering; file formats (markdown/md, html, docx, xlsx, pdf) additionally export the content as a downloadable attachment.",
		"auto_play":     "When truthy, dispatch the resolved text through the audio.Synthesizer.",
		"voice":         "TTS voice hint (engine-specific).",
		"lang":          "TTS language tag (BCP-47, e.g. 'en' or 'zh-CN').",
	}
}

// Outputs returns the resolved template plus optional side-channel outputs.
func (m *MessageComponent) Outputs() map[string]string {
	return map[string]string{
		"content":      "Resolved and rendered message body.",
		"downloads":    "Extracted download descriptors ({doc_id, filename, mime_type, url}).",
		"attachment":   "{doc_id, format, file_name} descriptor for the exported file when output_format selects a file format.",
		"audio":        "{media_type, data_b64} envelope populated when auto_play is wired and a TTS engine succeeds.",
		"audio_error":  "Surfaced when TTS dispatch fails; the textual content is still returned.",
		"memory_error": "Surfaced when memory persistence fails; the textual content is still returned.",
	}
}

func init() {
	Register(componentNameMessage, func(params map[string]any) (Component, error) {
		// DSL factories run before execution; direct callers may supply text at Invoke.
		if err := validateMessageContent(params); err != nil {
			return nil, runtime.NewUserFacingError(fmt.Sprintf("[Message] %s", err))
		}
		return NewMessageComponent(params)
	})
}
