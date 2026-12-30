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
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cloudwego/eino/schema"
	"go.uber.org/zap"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/agentic_rag"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/dao/transaction"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/permission"
	serviceontology "ragflow/internal/service/ontology"
	"ragflow/internal/tokenizer"
)

// agenticRunTimeout is the wall-clock budget of one agentic turn. The ReAct
// loop is bounded by MaxIterations on its own, but a provider that answers
// every call just slowly enough can otherwise hold a request open indefinitely.
const agenticRunTimeout = 15 * time.Minute

// defaultAgenticTemplateID is the agent a reasoning-level-selected turn runs.
// It must name a template in conf/agentic_rag.yaml; resolveTemplateFor fails
// the turn loudly if it does not, which is the intended behaviour for an
// operator who removed or renamed the template.
const defaultAgenticTemplateID = "smart-reasoning"

func resolveChatAgenticTemplate(chat *entity.Chat, kwargs map[string]interface{}) (agentic_rag.Template, error) {
	mode, _ := kwargs["agent_mode"].(string)
	if mode == "" {
		mode = defaultAgenticTemplateID
	}
	override, err := agentic_rag.ParseOverride(chat.PromptConfig["agentic_rag"])
	if err != nil {
		return agentic_rag.Template{}, err
	}
	return agentic_rag.ResolveTemplate(mode, override)
}

// agenticRag drives ONE conversation turn through the smart-reasoning agent
// (internal/agentic_rag): an eino-ADK ReAct explorer whose toolset is the
// corpus itself (grep / lexical / semantic locate, list_chunks deep read).
// Dispatched from AsyncChat before the retrieval phases when the request asks
// for reasoning level reasoningLevelAgentic or the dialog binds a knowledge
// layer - the agent runs its own retrieval, so the pipeline's search and
// generation phases do not apply.
//
// The streamed shape matches the naive pipeline's: thinking deltas framed by
// StartToThink/EndToThink, and exactly one Final result carrying the answer
// with its reference payload built from the answer's own chunk_id citations
// (see buildAgenticReference).
// defaultAgenticTokenBudget is the per-run token ceiling. It bounds the cost of
// a runaway search; 0 disables the ceiling.
const defaultAgenticTokenBudget = 500_000

func (s *ChatPipelineService) agenticRag(
	ctx context.Context,
	chat *entity.Chat,
	messages []map[string]interface{},
	stream bool,
	kwargs map[string]interface{},
	quote bool,
) (<-chan AsyncChatResult, error) {
	userID := permission.UserIDFromContext(ctx)
	tmpl, err := resolveChatAgenticTemplate(chat, kwargs)
	if err != nil {
		return nil, err
	}
	out := make(chan AsyncChatResult, 16)
	// Wire the document-metadata resolver the metadata_search tool needs. The
	// eino agentic_rag package must not import service (service imports it), so
	// the concrete *service.MetadataService is injected here, per turn.
	agentic_rag.SetMetadataService(NewMetadataService())
	// agent_mode selects the template id for this run (validated non-empty by
	// AsyncChat before dispatch). Resolved per-run so conf/agentic_rag.yaml
	// edits take effect without restart.
	//
	// A turn selected by reasoning level reasoningLevelAgentic names no
	// template — the level is a retrieval strategy, not a config id — so it
	// lands on the one agent this build ships. An explicit agent_mode still
	// wins and is still validated strictly, so a bad id from a direct API
	// caller fails loudly rather than silently running a different agent.
	//
	// AsyncChat dispatches here for an agentic reasoning level or whenever the
	// dialog binds a knowledge layer (with or without a KB scope). The citation
	// lookup is kb_id-bounded in both cases: the conversation's own datasets
	// when it has any, the binding's knowledge datasets otherwise (see
	// referenceDatasets below). An unconfigured turn is never dispatched here,
	// so the lookup is never left without a scope.
	// The template was resolved once above and travels into the run, so the id
	// that selects the knowledge binding is the same id the run executes.
	mode := tmpl.ID
	// The knowledge layer's binding for this turn, resolved once from the three
	// layers that may declare it (request → assistant → template). Nil means the
	// turn runs exactly as it would without the feature.
	ontology := serviceontology.OntologyBindingFor(kwargs, chat.PromptConfig, mode)
	// The datasets this answer's citations are looked up in. It starts as the
	// conversation's own datasets. Only when the dialog has none — an
	// ontology-only turn, which answers from a knowledge library — does the
	// binding's knowledge scope take its place, so an assertion's cited chunks
	// still resolve against the dataset they were compiled from.
	//
	// The binding says the turn may use a knowledge library; it does not say this
	// user may read it. Each fallback id therefore has to pass the same
	// dataset-access check the retrieval path applies before it can scope a
	// citation lookup: an id the caller cannot read is dropped here, so its
	// chunks cannot be fetched into the reference payload.
	//
	// The two scopes are never merged: references resolve by chunk id, so a
	// lookup spanning both would let a knowledge-library chunk answer a citation
	// the conversation's own documents were supposed to explain (and the reverse).
	referenceDatasets := chatDatasetIDs(chat)
	if ontology != nil {
		// A knowledge-layer assertion points at a chunk in the knowledge
		// dataset, not necessarily in the conversation's document datasets.
		// Citation lookup therefore has to include the authorized knowledge
		// datasets as well; otherwise the model's [ID:n] handle resolves to
		// nothing and the reference payload is empty even though the assertion
		// and its receipt both claimed a quotation.
		for _, id := range filterAuthorizedDatasetIDs(ctx, checkDatasetAccess, userID, ontology.KnowledgeDatasetIDs) {
			if !slices.Contains(referenceDatasets, id) {
				referenceDatasets = append(referenceDatasets, id)
			}
		}
	}

	go func() {
		defer close(out)

		runCtx, cancel := context.WithTimeoutCause(agentic_rag.WithTurnContext(ctx), agenticRunTimeout, fmt.Errorf("agentic run timed out after %s", agenticRunTimeout))
		defer cancel()
		// The run's evidence registry: every tool result stamps its passages with
		// the [ID:n] handle the model cites, and buildAgenticReference resolves
		// those handles against the same numbering.
		registry := agentic_rag.NewEvidenceRegistry()
		runCtx = agentic_rag.WithEvidenceRegistry(runCtx, registry)
		// The turn's question, published on the run context because the
		// sufficiency filter needs it per passage while the retrieval tools are
		// never given it.
		query := lastUserQuestion(messages)
		runCtx = agentic_rag.WithQuery(runCtx, query)
		// The run's token ceiling. Exceeding it cancels this run and the
		// terminating fallback answers from the evidence already gathered, so a
		// runaway search costs a bounded amount instead of an unbounded one.
		if limit := common.GetEnvInt(common.EnvAgenticTokenBudget, defaultAgenticTokenBudget); limit > 0 {
			runCtx = common.WithTokenBudget(runCtx, int64(limit))
			defer common.LogTokenBudget(runCtx)
		}
		// Per-turn token accounting. Every LLM call inside the run records its
		// usage into this sink (models.EinoChatModel does it for both the
		// non-streaming and streaming paths). Its totals are emitted on the final
		// result and stored with the assistant message.
		runCtx = tokenizer.WithRunUsage(runCtx)
		runCtx = tokenizer.WithRunAttrs(runCtx, &tokenizer.RunAttrs{UserID: userID})
		turnStarted := time.Now()
		// The retrieval tools authorize their datasets as the CALLER of the run,
		// not as the chat's tenant: NLPRetrievalAdapter.Search reads that identity
		// from the run's runtime state (state.Sys["user_id"]) and treats a missing
		// state as an empty subject, which fails every dataset permission check and
		// kills the vector-only locate tool. The canvas path gets this state from
		// its compile step; the agentic path has no canvas, so attach it here.
		runState := runtime.NewCanvasState("", chat.ID)
		if userID != "" {
			runState.SetSys("user_id", userID)
			runState.SetSys("tenant_id", chat.TenantID)
		}
		runCtx = runtime.WithState(runCtx, runState)
		// A result is abandoned only when the CALLER is gone. runCtx is not the
		// delivery signal: the token budget cancels it precisely so that the
		// terminating fallback can answer from the evidence already gathered, so
		// treating that cancellation as "nobody is listening" dropped the very
		// answer the run had just built and shipped an empty reply. Delivery is
		// tried first and unconditionally, because out is buffered and the
		// consumer always drains it.
		blocks := pipelineBlocks(ctx)
		var transcript turnTranscript
		var switched atomic.Bool
		if blocks != nil {
			runCtx = modelModule.WithModelRetry(runCtx, func() { switched.Store(true) })
		}
		sendResult := func(result AsyncChatResult) bool {
			if blocks != nil && !result.Final {
				transcript.add(result)
			}
			select {
			case out <- result:
				return true
			default:
			}
			select {
			case out <- result:
				return true
			case <-ctx.Done():
				return false
			}
		}
		var answerFilter, reasoningFilter citationStreamFilter
		var previous AsyncChatResult
		emitResult := func(result AsyncChatResult) bool {
			retry := switched.Swap(false)
			if retry {
				blocks.retry()
			}
			if blocks != nil {
				blocks.identify(&result)
			}
			if !quote {
				// Flush before a boundary so buffered text stays in its section.
				if retry || result.StartToThink || result.EndToThink || result.Final || result.ThinkEvent != nil || result.BlockID != previous.BlockID {
					if text := reasoningFilter.flush(); text != "" {
						tail := previous
						tail.Reasoning = text
						if !sendResult(tail) {
							return false
						}
					}
					if text := answerFilter.flush(); text != "" {
						tail := previous
						tail.Answer = text
						if !sendResult(tail) {
							return false
						}
					}
				}
				previous = AsyncChatResult{AttemptID: result.AttemptID, BlockID: result.BlockID, DeltaKind: result.DeltaKind}
				if !result.Final && (result.Answer != "" || result.Reasoning != "") {
					result.Answer = answerFilter.write(result.Answer)
					result.Reasoning = reasoningFilter.write(result.Reasoning)
					if result.Answer == "" && result.Reasoning == "" {
						return true
					}
				}
			}
			return sendResult(result)
		}

		chain, chainFlipGroups, chainErr := s.agenticModelChain(runCtx, chat)
		if chainErr != nil {
			common.ErrorCtx(runCtx, "agentic_rag: resolve chat model", chainErr)
			emitResult(chatFailure(chainErr))
			return
		}
		// A chain entry that failed a provider-wide failure reports its
		// tenant-model ID here; members expanded from a gp- group are
		// retired from exactly the groups they came from, so the dialog's
		// next turn re-resolves onto a healthy member — the same convergence
		// the regular chat path gets from dao.InvokeWithGroupFailover.
		onMemberFailure := func(fctx context.Context, memberID string, err error) {
			for _, groupID := range chainFlipGroups[memberID] {
				flipped, ferr := dao.MarkGroupMemberInactive(fctx, dao.DB, chat.TenantID, groupID, memberID, entity.ModelTypeChat)
				if ferr != nil {
					common.WarnCtx(fctx, "agentic_rag: model group flip failed",
						zap.String("member_id", memberID), zap.String("group_id", groupID), zap.Error(ferr))
					continue
				}
				common.InfoCtx(fctx, "agentic_rag: failed model member retired from group",
					zap.String("member_id", memberID), zap.String("group_id", groupID),
					zap.Bool("flipped", flipped), zap.Error(err))
			}
		}
		docIDs := s.chatMetadataDocIDs(runCtx, chat, lastUserQuestion(messages), chain[0], nil, chatDatasetIDs(chat))
		modelType := entity.ModelTypeChat.String()
		if info := chain[0].Info(); info != nil && entity.ModelTypeFromStrings(info.ModelTypes).Has(entity.ModelTypeImage2Text) {
			modelType = entity.ModelTypeImage2Text.String()
		}
		agentMessages, attachmentErr := s.convertMessagesToEino(runCtx, modelType, messages)
		if attachmentErr != nil {
			emitResult(chatFailure(attachmentErr))
			return
		}
		// Image-bearing turns cannot fail over to a text-only model.
		for _, msg := range agentMessages {
			if len(msg.UserInputMultiContent) > 0 {
				visionChain := chain[:0]
				for _, candidate := range chain {
					if info := candidate.Info(); info != nil && entity.ModelTypeFromStrings(info.ModelTypes).Has(entity.ModelTypeImage2Text) {
						visionChain = append(visionChain, candidate)
					}
				}
				chain = visionChain
				break
			}
		}

		// Apply the dialog's LLM settings with per-request overrides exactly
		// like the regular AsyncChat path does, then let the template pin its
		// sampling when it declares one (smart-reasoning pins 0.5).
		chatCfg := BuildChatConfig(chat, kwargs)
		if temp := tmpl.Temperature; temp != nil {
			pinned := *chatCfg
			pinned.Temperature = temp
			chatCfg = &pinned
		}
		// Keep agent and synthesis on the ONE resolved model set, so a failover
		// that moved the chain's cursor mid-turn cannot leave the researcher
		// and the summariser on different providers.
		//
		// A single-member chain is wrapped by the same failover constructor: it
		// is the identity case (one entry, nothing to fail over to) and keeps
		// one construction path instead of branching on len(chain).
		model, chainErr := modelModule.NewFailoverEinoChatModelWithFlip(chain, nil, chatCfg, onMemberFailure)
		if chainErr != nil {
			common.ErrorCtx(runCtx, "agentic_rag: build chat model", chainErr)
			emitResult(chatFailure(chainErr))
			return
		}
		model = model.WithDefaultCallTask(modelModule.ModelCallTaskAgenticRAG)
		synth, synthErr := modelModule.NewFailoverEinoChatModelWithFlip(chain, nil, chatCfg, onMemberFailure)
		if synthErr != nil {
			common.ErrorCtx(runCtx, "agentic_rag: build synthesis model", synthErr)
			emitResult(chatFailure(synthErr))
			return
		}
		synth = synth.WithDefaultCallTask(modelModule.ModelCallTaskAgenticRAG)

		// The same counters feed the turn log and the final event.
		toolCounts := map[string]int{}
		toolErrors := map[string]int{}

		var reasoning strings.Builder
		onDelta, closeThinking := newAgenticOnDelta(emitResult, &reasoning)
		// Upstream's tool-call think events (only streamed clients get blocks),
		// plus this branch's Run call: Run returns the turn's answer and the
		// knowledge-layer digest in one value, and the ontology binding rides
		// into the run.
		var onTool func(string, string, string)
		if blocks != nil {
			started := map[string]time.Time{}
			onTool = func(id, name, status string) {
				step := &ThinkEvent{Kind: "tool_result", Stage: "retrieval", CallID: id, Tool: name, Status: status, Summary: name}
				if status == "running" {
					step.Kind = "tool_call"
					if id != "" {
						started[id] = time.Now()
					}
				} else if start, ok := started[id]; ok {
					step.DurationMS = new(time.Since(start).Milliseconds())
					delete(started, id)
				}
				emitResult(AsyncChatResult{ThinkEvent: step})
			}
		}
		turn, runErr := agentic_rag.Run(runCtx, agentic_rag.Input{
			Model:      model,
			SynthModel: synth,
			Messages:   agentMessages,
			TemplateID: mode,
			// The same resolved template the turn's model setup used: resolving
			// twice would let an override applied between the two reads produce a
			// prompt and a tool set from different revisions.
			Template: &tmpl,
			TenantID: chat.TenantID,
			UserID:   userID,
			// An empty document scope is what puts the turn in the direct-answer
			// mode: the knowledge layer is then the only thing there is to read.
			Ontology: ontology,
			// The corpus index set is resolved from these datasets' own tenants.
			DatasetIDs:      chatDatasetIDs(chat),
			DocIDs:          docIDs,
			ConversationKey: chat.ID,
			Stream:          stream,
			ToolCallCounts:  toolCounts,
			ToolCallErrors:  toolErrors,
			OnDelta:         onDelta,
			OnTool:          onTool,
		})
		// The turn's two deliverables: the answer the stream ships, and the
		// knowledge layer it read. The digest is rendered into the receipt below
		// so a caller can see which model version and which assertions steered
		// this answer — nil when the turn ran without the knowledge layer.
		final := turn.Answer
		digest := turn.Digest
		closeThinking()

		usageFields := agenticUsageFields(runCtx, tokenizer.GetRunUsage(runCtx))
		if runErr != nil {
			common.ErrorCtx(runCtx, "agentic_rag: run", runErr)
			// A failed turn still spent tokens; log them under their own event so
			// the cost of timeouts and tool failures is visible instead of
			// disappearing with the error.
			common.InfoCtx(ctx, "agentic turn failed", append([]zap.Field{
				zap.String("mode", mode),
				zap.Bool("stream", stream),
				zap.Int64("elapsed_ms", time.Since(turnStarted).Milliseconds()),
				zap.Any("tool_calls", toolCounts),
				zap.Any("tool_errors", toolErrors),
				zap.String("error", runErr.Error()),
			}, usageFields...)...)
			emitResult(AsyncChatResult{Answer: fmt.Sprintf("**ERROR**: %s", runtime.MarkdownSafeErrorText(runErr)), Phase: turnFailed, Final: true})
			return
		}
		common.InfoCtx(ctx, "agentic turn done", append([]zap.Field{
			zap.String("mode", mode),
			zap.Bool("stream", stream),
			zap.Int64("elapsed_ms", time.Since(turnStarted).Milliseconds()),
			zap.Any("tool_calls", toolCounts),
			zap.Any("tool_errors", toolErrors),
			zap.Int("final_bytes", len(final)),
		}, usageFields...)...)

		// Citations off means neither the [ID:N] markers nor the reference
		// payload, matching what the regular pipeline ships when quote is
		// false.
		transcript.closeText()
		draft := agenticDraft{answer: final, blocks: transcript.blocks}
		if n := len(draft.blocks); n > 0 && draft.blocks[n-1].Kind == "answer" {
			draft.blocks = draft.blocks[:n-1]
		}
		if blocks == nil && reasoning.Len() > 0 {
			draft.blocks = []turnBlock{{Kind: "reasoning", Text: reasoning.String()}}
		}
		if blocks != nil && final != "" && len(draft.blocks) > 0 {
			last := &draft.blocks[len(draft.blocks)-1]
			if last.Kind == "reasoning" && strings.HasSuffix(last.Text, final) {
				last.Text = strings.TrimSuffix(last.Text, final)
				if strings.TrimSpace(last.Text) == "" {
					draft.blocks = draft.blocks[:len(draft.blocks)-1]
				}
			}
		}
		// Upstream builds the reference from the draft (its markers rewritten in
		// place); this branch narrows the lookup to the authorized dataset scope
		// and attaches the knowledge layer's receipt when the turn ran one.
		reference := map[string]any{}
		if quote {
			reference = s.buildAgenticReference(ctx, referenceDatasets, docIDs, &draft, registry)
		} else {
			if len(agentic_rag.CitedIDsFromMarkers(draft.answer, registry)) > 0 || len(agentic_rag.ExtractCitedChunkIDs(draft.answer)) > 0 {
				common.InfoCtx(ctx, "agentic citations suppressed by quote=false")
			}
			draft.rewrite(stripCitations)
		}
		// The retrieval receipt travels with the answer it explains. It is
		// attached here rather than stored on the message because the same
		// answer can be rendered from a stored message that never had one, and
		// a receipt that appeared only sometimes would be read as "nothing to
		// report" the rest of the time.
		if receipt := serviceontology.OntologyDigestReceipt(digest); receipt != nil {
			receipt["assertions"] = serviceontology.OntologyAssertionsReceipt(digest)
			reference["ontology"] = receipt
		}
		answer := draft.content()
		// What the turn cost, on the wire for the same reason the log line
		// exists: nothing else tells the client. The chat page renders it under
		// the answer, and a caller comparing runs reads it instead of grepping
		// the server log.
		promptTokens, completionTokens, totalTokens, _ := tokenizer.GetRunUsage(runCtx).Snapshot()

		// Persist the same thinking and final answer the stream renders, with
		// the final answer's citation handles compacted against its reference.
		emitResult(AsyncChatResult{
			Answer:                answer,
			Reference:             reference,
			Final:                 true,
			AnswerIsAuthoritative: true,
			VisibleAnswer:         &draft.answer, FinalBlocks: draft.blocks,
			ToolCallCounts: toolCounts, ToolCallErrors: toolErrors,
			Usage: &TurnUsage{
				PromptTokens:     promptTokens,
				CompletionTokens: completionTokens,
				TotalTokens:      totalTokens,
			},
			ElapsedMs: float64(time.Since(turnStarted).Milliseconds()),
		})
	}()

	return out, nil
}

// agenticTemplateIDFor resolves which agent template a turn runs.
//
// An explicit agent_mode wins and is validated later by the agent itself, so a
// bad id still fails loudly. A turn selected by reasoning level names no
// template — the level is a retrieval strategy, not a config id — so it lands
// on the one agent this build ships.
//
// Both the dispatch decision and the run resolve the template through this
// function: two copies of the rule would let a turn be dispatched as agentic and
// then run a template whose defaults were never consulted.
func agenticTemplateIDFor(kwargs map[string]interface{}) string {
	mode, _ := kwargs["agent_mode"].(string)
	if mode == "" {
		return defaultAgenticTemplateID
	}
	return mode
}

// newAgenticOnDelta frames agentic_rag reasoning deltas with a single
// StartToThink / EndToThink pair. Empty deltas (such as tool-call-only chunks
// at the end of a ReAct round) must not close the think block; EndToThink fires
// only when final answer content arrives or closeThinking is called.
func newAgenticOnDelta(
	emitResult func(AsyncChatResult) bool,
	reasoning *strings.Builder,
) (onDelta func(contentDelta, thinkingDelta string), closeThinking func()) {
	thinking := false
	onDelta = func(contentDelta, thinkingDelta string) {
		reasoning.WriteString(thinkingDelta)
		startToThink, endToThink := false, false
		if thinkingDelta != "" {
			if !thinking {
				startToThink = true
				thinking = true
			}
		} else if thinking && contentDelta != "" {
			endToThink = true
			thinking = false
		}
		// Markers travel on their own chunks: the frontend appends
		// '<think>' / '</think>' AFTER the chunk's answer text, so a
		// marker riding on a content chunk would strand that text on
		// the wrong side of the think section.
		if startToThink {
			emitResult(AsyncChatResult{Final: false, StartToThink: true})
		}
		if endToThink {
			emitResult(AsyncChatResult{Final: false, EndToThink: true})
		}
		if contentDelta != "" || thinkingDelta != "" {
			emitResult(AsyncChatResult{
				Answer:    contentDelta,
				Reasoning: thinkingDelta,
				Final:     false,
			})
		}
	}
	closeThinking = func() {
		if thinking {
			thinking = false
			emitResult(AsyncChatResult{Final: false, EndToThink: true})
		}
	}
	return onDelta, closeThinking
}

// agenticUsageFields renders a turn's LLM cost as structured log fields.
//
// The final response and stored message carry token totals. The log also records
// call counts and per-phase totals for benchmarks and support investigations.
// The per-call breakdown goes to the debug log to keep the INFO line one line
// per turn.
//
// usage_missing_calls counts calls whose provider reported no usable split.
// They are counted rather than silently folded into the totals, so "cheap"
// turns that actually lost usage are distinguishable from genuinely cheap ones.
func agenticUsageFields(ctx context.Context, usage *tokenizer.RunUsage) []zap.Field {
	if usage == nil {
		return []zap.Field{zap.Bool("usage_tracked", false)}
	}
	promptTokens, completionTokens, totalTokens, calls := usage.Snapshot()
	records := usage.CallSnapshot()
	missing := 0
	byModel := map[string]int{}
	byPhase := map[string]int{}
	topModel, topTokens := "", 0
	for _, call := range records {
		if call.TotalTokens <= 0 {
			missing++
		}
		if call.Model != "" {
			byModel[call.Model] += call.TotalTokens
			if byModel[call.Model] > topTokens {
				topModel, topTokens = call.Model, byModel[call.Model]
			}
		}
		phase := call.Phase
		if phase == "" {
			phase = "unspecified"
		}
		byPhase[phase] += call.TotalTokens
		common.DebugCtx(ctx, "agentic_rag: llm call",
			zap.Int("seq", call.Seq),
			zap.Float64("at_seconds", call.AtSeconds),
			zap.String("model", call.Model),
			zap.String("phase", call.Phase),
			zap.Int("prompt_tokens", call.PromptTokens),
			zap.Int("completion_tokens", call.CompletionTokens),
			zap.Int("total_tokens", call.TotalTokens))
	}

	fields := []zap.Field{
		zap.Int("prompt_tokens", promptTokens),
		zap.Int("completion_tokens", completionTokens),
		zap.Int("total_tokens", totalTokens),
		zap.Int("llm_calls", calls),
		zap.Int("usage_missing_calls", missing),
		zap.Any("tokens_by_phase", byPhase),
		zap.String("top_model", topModel),
	}
	if calls > 0 {
		fields = append(fields, zap.Int("tokens_per_call", totalTokens/calls))
	}
	if len(byModel) > 1 {
		fields = append(fields, zap.Any("tokens_by_model", byModel))
	}
	if missing > 0 {
		fields = append(fields, zap.Bool("usage_incomplete", true))
	}
	return fields
}

// agenticModelChain resolves only the model explicitly selected by the dialog
// (or the tenant default when no model is selected), plus any failover members
// the dialog configures. Agentic RAG must not silently broaden the dialog's
// model choice to every chat model owned by the tenant: a failover chain is
// exactly the list the dialog's author chose, and nothing else.
//
// A gp- reference is the author's choice of a GROUP: it expands to that
// group's active members in position order, so the in-memory sweep can walk
// the whole roster the dialog points at. It returns the members that came
// from a group expansion mapped to the groups they came from — the flip
// callback retires a failed member exactly from those groups, the same
// convergence dao.InvokeWithGroupFailover gives the regular chat path.
func (s *ChatPipelineService) agenticModelChain(ctx context.Context, chat *entity.Chat) ([]*modelModule.ChatModel, map[string][]string, error) {
	ctx = permission.WithTenantID(ctx, chat.TenantID)
	var (
		chain      []*modelModule.ChatModel
		flipGroups = map[string][]string{}
		seen       = map[string]bool{}
	)
	appendModel := func(model *modelModule.ChatModel) {
		if model == nil || model.ModelDriver == nil {
			return
		}
		if model.ModelID != "" && seen[model.ModelID] {
			return
		}
		if model.ModelID != "" {
			seen[model.ModelID] = true
		}
		chain = append(chain, model)
	}
	appendRef := func(ref string) error {
		// A gp- reference expands to the group's active members, each built
		// against its own tenant-model record (so its ModelID is set).
		if groupID, ok := common.ParseGroupModelRef(ref); ok {
			members, lerr := transaction.ListActiveGroupMembers(ctx, dao.DB, groupID, entity.ModelTypeChat)
			if lerr != nil {
				return fmt.Errorf("resolve model group %s: %w", groupID, lerr)
			}
			for _, member := range members {
				model, merr := s.ModelFactory.NewChatModel(ctx, member.ID)
				if merr != nil || model == nil {
					common.WarnCtx(ctx, "agentic_rag: skipping unresolvable group member",
						zap.String("group_id", groupID), zap.String("member_id", member.ID), zap.Error(merr))
					continue
				}
				appendModel(model)
				if model.ModelID != "" {
					flipGroups[model.ModelID] = append(flipGroups[model.ModelID], groupID)
				}
			}
			return nil
		}
		model, err := s.ModelFactory.NewChatModel(ctx, ref)
		if err != nil {
			return err
		}
		if model == nil {
			return fmt.Errorf("no chat model resolved for reference %q", ref)
		}
		appendModel(model)
		return nil
	}
	// The primary fails the turn loudly: a dialog pointing at a model (or a
	// group with no usable member) has nothing to serve on. An empty dialog
	// reference falls back to the tenant's default chat model — resolved as a
	// REFERENCE first, so a gp- default still expands to the whole group with
	// per-member flip provenance instead of collapsing to the one picked
	// member (DefaultModelReference exists exactly for that).
	primaryRef := chat.LLMID
	if primaryRef == "" {
		ref, derr := s.ModelFactory.DefaultModelReference(ctx, entity.ModelTypeChat)
		if derr != nil {
			return nil, nil, fmt.Errorf("resolve chat model: %w", derr)
		}
		primaryRef = ref
	}
	if err := appendRef(primaryRef); err != nil {
		return nil, nil, fmt.Errorf("resolve chat model: %w", err)
	}
	// Failover members are best-effort per entry: a member that no longer
	// resolves (deleted, deactivated, or re-typed) must not take the whole turn
	// down when a working primary exists. Skipping it keeps the surviving
	// members usable instead of collapsing to a hard error.
	for _, llmID := range agenticFailoverModelIDs(chat) {
		if llmID == "" || llmID == chat.LLMID {
			continue
		}
		if err := appendRef(llmID); err != nil {
			common.WarnCtx(ctx, "agentic_rag: skipping unresolvable failover model",
				zap.String("llm_id", llmID), zap.Error(err))
			continue
		}
	}
	if len(chain) == 0 {
		return nil, nil, fmt.Errorf("resolve chat model: no chat model resolved for tenant %s", chat.TenantID)
	}
	common.InfoCtx(ctx, "agentic model chain resolved",
		zap.Int("chain", len(chain)), zap.String("primary", chat.LLMID))
	return chain, flipGroups, nil
}

// agenticFailoverModelIDs reads the dialog's ordered failover list from
// llm_setting. Order is the author's priority: EinoChatModel walks the chain in
// order and the sticky cursor keeps a healthy member in front, so a member that
// failed once is not re-probed on every call of a long turn.
//
// The list is per conversation and lives in llm_setting rather than a tenant
// group table, so it needs no cross-entity join and cannot outlive its dialog.
func agenticFailoverModelIDs(chat *entity.Chat) []string {
	if chat == nil || chat.LLMSetting == nil {
		return nil
	}
	raw, ok := chat.LLMSetting["failover_llm_ids"]
	if !ok {
		return nil
	}
	items, ok := raw.([]interface{})
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if id, ok := item.(string); ok && id != "" {
			out = append(out, id)
		}
	}
	return out
}

// convertMessagesToEino converts pre-filtered user/assistant messages into
// eino schema messages, resolving uploaded attachments throughout the history.
// Message text goes through historyMessageContent: a previous answer's [ID:n]
// markers refer to that turn's chunks, and the agentic run numbers its own
// evidence from scratch.
func (s *ChatPipelineService) convertMessagesToEino(ctx context.Context, modelType string, messages []map[string]interface{}) ([]*schema.Message, error) {
	out := make([]*schema.Message, 0, len(messages))
	for _, m := range messages {
		role, _ := m["role"].(string)
		content, _ := m["content"].(string)
		content = historyMessageContent(role, content)
		switch role {
		case "user":
			text, images, err := s.splitChatAttachments(ctx, m["files"])
			if err != nil {
				return nil, err
			}
			if text != "" {
				content += "\n\n" + text
			}
			msg := schema.UserMessage(content)
			images, _ = gateImageAttachments("", modelType, images)
			if len(images) > 0 {
				msg.UserInputMultiContent = append(msg.UserInputMultiContent, schema.MessageInputPart{Type: schema.ChatMessagePartTypeText, Text: content})
				for _, uri := range images {
					msg.UserInputMultiContent = append(msg.UserInputMultiContent, schema.MessageInputPart{
						Type:  schema.ChatMessagePartTypeImageURL,
						Image: &schema.MessageInputImage{MessagePartCommon: schema.MessagePartCommon{URL: new(uri)}},
					})
				}
			}
			out = append(out, msg)
		case "assistant":
			out = append(out, schema.AssistantMessage(content, nil))
		default:
			// system messages are stripped upstream; skip anything else.
			continue
		}
	}
	return out, nil
}

// chatDatasetIDs reads the conversation's bound dataset ids.
func chatDatasetIDs(chat *entity.Chat) []string {
	if chat == nil {
		return nil
	}
	ids := make([]string, 0, len(chat.KBIDs))
	for _, raw := range chat.KBIDs {
		if id, ok := raw.(string); ok && id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}
