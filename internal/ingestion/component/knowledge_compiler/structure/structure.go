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

// Package structure implements the "structure" variant of KnowledgeCompiler:
// document-level structure compilation (list / set / hypergraph — the graph
// kind) as a two-stage entity → relation LLM extraction with template-driven
// prompts, followed by LLM-judged in-run merge dedup. Stage semantics and
// prompts mirror ; the
// Go port keeps all intermediate state in memory (no ES reads/writes).
package structure

import (
	"context"
	"fmt"
	"sync"

	"ragflow/internal/agent/runtime"
	appcommon "ragflow/internal/common"
	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// batchSubmitter fans out the MAP-stage extraction jobs on the process-wide
// knowledge-compilation pool. It is injected by the knowledge_compiler wiring
// (component.go) so every stage shares one vCPU-sized concurrency bound; when
// nil the batches run sequentially (the historic default).
var batchSubmitter func(ctx context.Context, jobs []func() error) error

// SetBatchSubmitter installs the shared-pool fan-out used by Run's MAP stage.
// Pass nil to revert to serial execution.
func SetBatchSubmitter(submit func(ctx context.Context, jobs []func() error) error) {
	batchSubmitter = submit
}

// runBatches executes the MAP-stage jobs. When a shared-pool submitter is
// wired in, the jobs run concurrently under the single process-wide, vCPU-sized
// compiler-pool concurrency bound; otherwise they run sequentially. On any
// error the first non-nil error is returned after all jobs settle — the global
// pool is never StopWait'd, so an error here does not disrupt other stages.
func runBatches(ctx context.Context, jobs []func() error) error {
	if len(jobs) == 0 {
		return nil
	}
	if batchSubmitter != nil {
		return batchSubmitter(ctx, jobs)
	}
	for _, j := range jobs {
		if err := j(); err != nil {
			return err
		}
	}
	return nil
}

// reportEvidenceSamples emits the sampled rejections of one stage as its own
// message. It stays separate from the summary line so the counts remain one
// short line and a document with no rejections pays nothing.
func reportEvidenceSamples(ctx context.Context, compileType Type, batch, batches int, stage string, stats EvidenceGateStats) {
	detail := stats.SampleDetail()
	if detail == "" {
		return
	}
	runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
		"%s-template: batch %d/%d %s evidence rejects: %s", compileType, batch, batches, stage, detail))
}

// structureInputBudget mirrors _build_chunk_batches' default mode:
// input_budget = max(int(max_length * INPUT_UTILIZATION) - prompt_overhead, 1024)
// with INPUT_UTILIZATION = 0.5 and prompt_overhead
// the larger of the two stage prompts. A batch is one LLM call's whole input,
// so a budget that ignores the model window changes how many calls a document
// takes — and with it which entities land in which batch.
func structureInputBudget(modelContextLen, promptOverhead int) int {
	const (
		utilization = 0.5
		floor       = 1024
	)
	if modelContextLen <= 0 {
		return 0
	}
	budget := int(float64(modelContextLen)*utilization) - promptOverhead
	if budget < floor {
		budget = floor
	}
	return budget
}

// structureBatchCap returns the optional STRUCT_MAX_CHUNKS_PER_BATCH override
// (0 means off). appcommon.GetEnvInt falls back to 0 on an unset or unparseable
// value, so the caller only needs to check cap > 0.
func structureBatchCap() int {
	v := appcommon.GetEnvInt("STRUCT_MAX_CHUNKS_PER_BATCH", 0)
	if v <= 0 {
		return 0
	}
	return v
}

// Run executes the structure variant:
//  1. MAP — per-batch two-stage (node → edge) extraction, parallel across
//     batches, results kept in batch order (mirrors _run_chunked_pipeline).
//  2. DEDUP — sequential LLM-judged merge in batch order, grouped by
//     relation endpoints, then a relation-rewrite pass for entity aliases
//     (mirrors _struct_local_dedup).
//  3. KIND POST-PROCESSING — chain validation and kind-specific cleanup.
//  4. GRAPH — one compact {"entities","relations"} summary row (mirrors
//     _struct_rebuild_graph_json).
//
// It never writes ES; the downstream writer persists the returned products.
func Run(ctx context.Context, deps common.Deps, param common.Param, inputs common.Inputs) (common.Outputs, error) {
	parserConfig, _ := inputs.VariantSpecific["parser_config"].(map[string]any)
	compileType := InferType(parserConfig)
	if err := common.RequireCompilationFeature(string(compileType)); err != nil {
		return common.Outputs{}, err
	}
	switch compileType {
	case TypeList, TypeSet, TypeHypergraph:
	default:
		if _, err := common.KindToVariant(string(compileType)); err != nil {
			return common.Outputs{}, err
		}
	}
	docID := common.FirstNonEmpty(inputs.DocID, deps.DatasetID, "unknown")
	llmID := common.FirstNonEmpty(param.LLMID, inputs.LLMID)
	cfg := CompileConfig{
		LLMID:        llmID,
		Type:         compileType,
		TenantID:     deps.TenantID,
		DocID:        docID,
		Variant:      common.VariantStructure,
		Lang:         param.Language,
		ParserConfig: parserConfig,
		TemplateID:   param.TemplateID,
		// A caller that wants one chunk per extraction call says so here; the
		// env override below stays the global knob for the other variants.
		ChunksPerBatch: param.ChunksPerBatch,
	}

	nodePrompt, edgePromptTmpl := HypergraphPrompts(parserConfig, param.Language)
	gateMode := EvidenceGateMode(parserConfig)

	// ---- MAP ----
	// Prompt overhead is counted the same way does: the larger of the
	// two stage prompts, subtracted from the window-derived input budget. The
	// tokenizer is optional (offline tests wire none) — without it the
	// overhead is 0 and PackBatches degrades to per-chunk counting.
	promptOverhead := 0
	if deps.Tokenizer != nil {
		promptOverhead = deps.Tokenizer.NumTokens(nodePrompt)
		if t := deps.Tokenizer.NumTokens(edgePromptTmpl); t > promptOverhead {
			promptOverhead = t
		}
	}
	budget := structureInputBudget(deps.ModelContextLen, promptOverhead)
	if budget <= 0 {
		// Model window unknown (the wiring did not set it): keep the historic
		// conservative constant rather than guessing a large window.
		budget = 4096
	}
	batches := common.PackBatches(inputs.Chunks, budget, deps.Tokenizer)
	// The per-run cap wins over the env knob: a caller that feeds one section
	// per chunk (memory facts) asked for one call per chunk, and packing several
	// of them into one call is exactly the summarising behaviour it is avoiding.
	// _STRUCT_MAX_CHUNKS_PER_BATCH stays the global default for everything else
	// (0 = window-packed only — a heading has to see its whole section to own it;
	// the 4-per-batch rule belongs to tree's claim harvesting).
	batchCap := cfg.ChunksPerBatch
	if batchCap <= 0 {
		batchCap = structureBatchCap()
	}
	if batchCap > 0 {
		batches = capBatchChunkCount(batches, batchCap)
	}
	runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
		"%s-template: %d chunk(s) -> %d batch(es)", compileType, len(inputs.Chunks), len(batches)))
	// Extraction and embedding are two phases (upstream): the pool workers only
	// extract; buildRows (which calls Embed.Encode) runs serially afterwards so
	// embedding batch jobs are never nested inside a compiler-pool worker.
	type extractedBatch struct {
		nodes, edges []map[string]any
		batchIDs     []string
	}
	extracted := make([]extractedBatch, len(batches))
	perBatch := make([][]common.Product, len(batches))
	jobs := make([]func() error, 0, len(batches))
	// The progress callback is supplied by the caller and is not required to be
	// goroutine-safe; pool workers report out of order, so serialise it.
	var progressMu sync.Mutex
	// Evidence-gate accounting for the whole document. The gate removes quotes it
	// cannot locate, and in soft mode it keeps the payload without the field — so
	// a document that ends up with no evidence anywhere is explained only by what
	// arrived versus what survived. Without these totals the two causes ("the
	// model emitted no quotes" / "every quote was rejected") are identical in the
	// output. Guarded by progressMu: batch workers run concurrently.
	var nodeEvidenceTotal, edgeEvidenceTotal EvidenceGateStats
	// LLM extraction owns 80%; the four subsequent phases share the remainder.
	mapWindow := deps.Progress
	mapWindow.Span *= 0.8
	remainingWindow := deps.Progress
	remainingWindow.Base += mapWindow.Span
	remainingWindow.Span -= mapWindow.Span
	mapDone := mapWindow.WithPhase("batch:map").Counter(ctx, len(batches))
	for i, batch := range batches {
		i, batch := i, batch
		jobs = append(jobs, func() error {
			runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
				"%s-template: extracting batch %d/%d", compileType, i+1, len(batches)))
			packed, batchIDs := PackBatch(batch)
			if len(batchIDs) == 0 {
				mapDone()
				return nil
			}
			checkpointKey, err := memoryBatchCheckpointKey(deps, cfg, nodePrompt, edgePromptTmpl, gateMode, packed, batchIDs)
			if err != nil {
				return err
			}
			cached, found, err := loadMemoryBatchCheckpoint(ctx, deps.MapCheckpoints, checkpointKey)
			if err != nil {
				return err
			}
			var nodes, edges []map[string]any
			var nodeEvidence, edgeEvidence EvidenceGateStats
			if found {
				nodes, edges = cached.Nodes, cached.Edges
				nodeEvidence = EvidenceArrived(nodes)
				edgeEvidence = EvidenceArrived(edges)
				runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
					"%s-template: restored batch %d/%d from checkpoint", compileType, i+1, len(batches)))
			} else {
				nodes, edges, err = extractHypergraph(ctx, deps, cfg, nodePrompt, edgePromptTmpl, packed)
				if err != nil {
					return err
				}
				// Evidence gate (mirrors _struct_process_batch): validate
				// quotes while the batch's source text is still in hand. It is
				// pure validation — no embedding — so it stays inside the worker,
				// and the vectors buildRows builds later are computed from the
				// surviving payload. Relations are gated only when the template
				// asked them to carry evidence.
				textByID := batchTextByID(batch)
				nodes, nodeEvidence = GateEvidence(nodes, textByID, gateMode)
				// D15 runs after the gate because it needs the field's verbatim quote,
				// and the gate is what proves that quote exists in the source. It has
				// to run before the row is built: a value that names the executor must
				// never reach a row where a reader could mistake it for a permission.
				if cleared := ClearPerformerAuthorizations(nodes, textByID); cleared > 0 {
					runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
						"%s-template: batch %d/%d d15 cleared %d authorization value(s) that named the performer",
						compileType, i+1, len(batches), cleared))
				}
				if len(edges) > 0 {
					if RelationExpectsEvidence(parserConfig) {
						edges, edgeEvidence = GateEvidence(edges, textByID, gateMode)
					} else {
						// Not gated: count what arrived anyway, so the log still
						// separates "this template never asked for quotes" from
						// "the model produced none".
						edgeEvidence = EvidenceArrived(edges)
					}
				}
				if err := saveMemoryBatchCheckpoint(ctx, deps.MapCheckpoints, checkpointKey, memoryBatchCheckpoint{Nodes: nodes, Edges: edges}); err != nil {
					return err
				}
			}
			// Keep embedding out of the compiler-pool worker. buildRows calls
			// Embed.Encode, which may submit its own batch jobs to that pool;
			// the serial loop after runBatches owns it.
			extracted[i] = extractedBatch{nodes: nodes, edges: edges, batchIDs: batchIDs}
			progressMu.Lock()
			nodeEvidenceTotal = nodeEvidenceTotal.Merge(nodeEvidence)
			edgeEvidenceTotal = edgeEvidenceTotal.Merge(edgeEvidence)
			runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
				"%s-template: batch %d/%d done: %d entities, %d relations",
				compileType, i+1, len(batches), len(nodes), len(edges)))
			runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
				"%s-template: batch %d/%d evidence (gate=%s): entity %s | relation %s",
				compileType, i+1, len(batches), gateMode, nodeEvidence.Summary(), edgeEvidence.Summary()))
			// "How many quotes failed" and "why they failed" are different
			// questions, so the samples get their own message. A document with
			// no rejections emits nothing extra.
			reportEvidenceSamples(ctx, compileType, i+1, len(batches), "entity", nodeEvidence)
			reportEvidenceSamples(ctx, compileType, i+1, len(batches), "relation", edgeEvidence)
			progressMu.Unlock()
			mapDone()
			return nil
		})
	}
	// The extraction batches are LLM-bounded, not CPU-bounded: run them on the
	// shared global compiler pool (vCPU-sized) when a submitter is wired in,
	// otherwise fall back to serial execution (historic default).
	if err := runBatches(ctx, jobs); err != nil {
		return common.Outputs{}, err
	}
	// One line per document, whatever the batch count: this is the message that
	// answers "why did the compiled output carry no evidence?" — the declared
	// flags say what the prompt asked for, the counts say what came back and how
	// much of it survived the gate.
	runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
		"%s-template: evidence totals (gate=%s, declared entity=%t relation=%t): entity %s | relation %s",
		compileType, gateMode, EntityExpectsEvidence(parserConfig), RelationExpectsEvidence(parserConfig),
		nodeEvidenceTotal.Summary(), edgeEvidenceTotal.Summary()))
	mapWindow.Report(ctx, 1)
	// Embed each extracted batch serially after all MAP jobs have returned.
	// This avoids nesting Embed.Encode (and its batch jobs) inside a worker
	// already occupied by the shared compiler pool.
	// Batches whose chunks carried no text never reach buildRows. Count only
	// the batches that will actually embed so the position reaches its total.
	embeddable := 0
	for _, result := range extracted {
		if len(result.batchIDs) > 0 {
			embeddable++
		}
	}
	rowCount := 0
	embedded := 0
	for i, result := range extracted {
		if len(result.batchIDs) == 0 {
			continue
		}
		rows, err := buildRows(ctx, deps, cfg, result.nodes, result.edges, result.batchIDs)
		if err != nil {
			return common.Outputs{}, err
		}
		perBatch[i] = rows
		rowCount += len(rows)
		embedded++
		// Report the embed batch position (not a row count, which is unknown
		// before the loop), counting only batches that actually embed.
		remainingWindow.Sub(0, 4).WithPhase("batch:embed").ReportPosition(ctx, uint32(embedded), uint32(embeddable))
		runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
			"%s-template: embedded batch %d/%d (%d rows so far)", compileType, embedded, embeddable, rowCount))
	}
	runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
		"%s-template: deduplicating %d row(s)", compileType, rowCount))

	remainingWindow.Sub(0, 4).Report(ctx, 1)
	// ---- DEDUP ----
	// Sequential in batch order so merge outcomes are deterministic and match
	// _struct_local_dedup (which folds docs in list order)
	srcField, tgtField := RelationMemberFields(cfg.ParserConfig)
	decider := NewLLMMergeDecider(deps.Chat, llmID, deps.Embed, param.SimilarityThreshold)
	decider.SetRelationMembers(srcField, tgtField)
	deduper := NewGroupedDeduper(decider)
	dedupDone := remainingWindow.Sub(1, 4).WithPhase("row:dedup").Counter(ctx, rowCount)
	for _, rows := range perBatch {
		for _, row := range rows {
			if err := deduper.Add(ctx, row); err != nil {
				return common.Outputs{}, err
			}
			dedupDone()
		}
	}
	remainingWindow.Sub(1, 4).Report(ctx, 1)
	if err := deduper.RewriteRelations(ctx, decider.Aliases(), deps.Embed); err != nil {
		return common.Outputs{}, err
	}
	remainingWindow.Sub(2, 4).Report(ctx, 1)
	stats := deduper.Stats()
	prods := filterSelfLoopRelations(deduper.Rows())
	// Relations carry their endpoint classes so the ontology model graph can be
	// drawn and counted from relation rows alone. Run after dedup so aliases and
	// merges have settled; see stampRelationEndpointTypes.
	stampRelationEndpointTypes(prods)
	// Then enforce the declared domain / range. Must run after stamping, which is
	// what resolves each endpoint to its class. A template that declares no
	// domain / range (every non-ontology template, and knowledge_graph.yaml)
	// yields no object properties here, so nothing is dropped for them.
	// Rejected assertions come back as rows of their own (kind
	// "dropped_relation") instead of disappearing. The feedback loop has to see
	// what was rejected before it can act on it, and a later re-projection after
	// widening a declaration cannot recover an assertion that was never written
	// down (ontology.md §2.7 (1) / §8 (18)).
	prods, rejectedRelations := filterOutOfOntologyRelations(prods, parserConfig)
	if len(rejectedRelations) > 0 {
		runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
			"%s-template: %d relation(s) rejected by the declared domain/range, kept as dropped_relation rows",
			compileType, len(rejectedRelations)))
	}
	prods = append(prods, rejectedRelations...)
	// Then materialize the hypernode / hyperedge layer OG-RAG's retrieval
	// consumes (ontology.md §5 step ④⑤). Runs on the final rows — after dedup,
	// stamping and filtering — because the descent needs settled names and
	// endpoint classes. Returns nothing unless the template is an ontology.
	hyperRows, err := buildHypergraph(ctx, deps, cfg, prods)
	if err != nil {
		return common.Outputs{}, err
	}
	prods = append(prods, hyperRows...)
	runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
		"%s-template: dedup done: %d row(s), %d duplicate(s) dropped",
		compileType, len(prods), stats.DuplicatesDropped))

	// ---- KIND POST-PROCESSING ----
	// Chain relations must form a strict linear chain.
	if isChainKind(compileType) {
		chunksByID := make(map[string]string, len(inputs.Chunks))
		for _, ch := range inputs.Chunks {
			if id := ch.ID; id != "" {
				chunksByID[id] = common.FirstNonEmpty(ch.Text, ch.Content)
			}
		}
		prods = validateAndCorrectChain(ctx, deps, llmID, prods, chunksByID, compileType)
	}
	prods = postprocessAdditionalKind(compileType, prods)

	// stamps the inferred compile kind (list/set/hypergraph) as each
	// row's compile_kwd; the chunk converter picks it up from Meta.
	for i := range prods {
		prods[i].Meta["compile_kwd"] = string(compileType)
	}

	// The deduplicated entity/relation products are the whole output; the
	// component merges them into the upstream chunk stream. (The compact graph
	// blob was removed: knowledge_graph_kwd="graph" is no longer a storage row,
	// which also saves one embedding call per compile.)
	products := append([]common.Product{}, prods...)
	runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
		"%s-template: produced %d row(s)", compileType, len(products)))

	out := common.Outputs{
		Products:          products,
		DuplicatesDropped: stats.DuplicatesDropped,
	}
	return out, nil
}

// capBatchChunkCount splits window-packed batches into sub-batches of at most
// cap chunks ( batch_size_cap greedy mode, chunk-count cutoff). Order is
// preserved; PackBatch labels are per-batch positional so sub-batches renumber
// from C1 exactly like freshly packed batches.
func capBatchChunkCount(batches [][]common.Chunk, cap int) [][]common.Chunk {
	if cap < 1 {
		return batches
	}
	var out [][]common.Chunk
	for _, b := range batches {
		for start := 0; start < len(b); start += cap {
			end := start + cap
			if end > len(b) {
				end = len(b)
			}
			out = append(out, b[start:end])
		}
	}
	return out
}
