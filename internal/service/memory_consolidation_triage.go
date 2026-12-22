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

// memory_consolidation_triage.go — the decision-model exchange of a consolidation
// pass.
//
// The decision model is a JUDGE, not a language model: it returns a choice label
// (or a probability) per question and cannot write anything. So triage only
// decides what happens to a row, never what the row should say. Wording stays
// with the merge exchange, which runs on the memory's chat model.
//
// One row is one request. The questions are, in hindsight's shape:
//
//	relation      choice: restates | new | changes | chatter
//	match         choice: which stored observation the row refers to
//	covers_<k>    choice: does observation k already state this row
//	touches_<k>   choice: does this row make observation k stale or wrong
//
// The answers are read by label, never by threshold. A confidence threshold was
// tried in the design hindsight came from and rejected there: a judge that
// answers in the 0.3-0.7 band makes any threshold either drop good rows or keep
// bad ones. The cross-question veto below replaces it — a "touches" yes sends the
// row to the model no matter what "relation" said.
package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/permission"
)

const (
	// triageRelationQuestion asks what the row is relative to the stored
	// observations. It is the only question whose answer routes the row.
	triageRelationQuestion = "relation"
	// triageMatchQuestion names the observation the row is about, so a
	// restatement can attach to it without asking the merge model.
	triageMatchQuestion = "match"

	triageRelationRestates = "restates"
	triageRelationNew      = "new"
	triageRelationChanges  = "changes"
	triageRelationChatter  = "chatter"

	// triageAnswerYes is the label the yes/no choice questions use.
	triageAnswerYes = "yes"

	// triageCandidateLimit keeps one request inside the endpoint's question cap:
	// relation + match + 2 per candidate. Six candidates would already exceed
	// MaxDecisionQuestions, so the candidate set is what gets trimmed, never the
	// question set.
	triageCandidateLimit = 3

	// triagePassFailureLimit is how many consecutive call failures end triage for
	// the rest of a pass. Triage may only make a pass cheaper, so a broken judge
	// must stop costing requests and let every row through.
	triagePassFailureLimit = 3
)

// triageUnavailableModels caches the decision models whose endpoint rejected a
// choice question. The rejection is a property of the deployment, not of the
// request, so remembering it avoids paying one failed call per pass forever.
var triageUnavailableModels sync.Map

// triageDecision is what the judge said about one row.
type triageDecision struct {
	Relation string
	// Match is the observation the row restates, when the judge named one.
	Match *consolidationObservation
}

// triageQuestionSet renders the questions for one row and its candidates.
func triageQuestionSet(row consolidationSourceRow, candidates []consolidationObservation) map[string]modelModule.Question {
	questions := make(map[string]modelModule.Question, 2+2*len(candidates))
	questions[triageRelationQuestion] = modelModule.Choice{
		Instructions: "Which relation does this row have to the memory's stored observations?\n\nRow: " + oneLine(row.Content),
		Criteria: map[string]string{
			triageRelationRestates: "The row says the same thing an observation already says.",
			triageRelationNew:      "The row adds knowledge no observation has.",
			triageRelationChanges:  "The row states a value that conflicts with, or supersedes, an observation.",
			triageRelationChatter:  "The row carries no durable knowledge (greeting, thanks, small talk, a momentary state).",
		},
	}
	if len(candidates) > 1 {
		criteria := make(map[string]string, len(candidates))
		for i, candidate := range candidates {
			criteria[triageCandidateID(i)] = oneLine(candidate.Text)
		}
		questions[triageMatchQuestion] = modelModule.Choice{
			Instructions: "Which observation is this row about?\n\nRow: " + oneLine(row.Content),
			Criteria:     criteria,
		}
	}
	for i, candidate := range candidates {
		id := triageCandidateID(i)
		reference := "Observation " + id + ": " + oneLine(candidate.Text)
		questions["covers_"+id] = modelModule.Choice{
			Instructions: "Does this observation already state the row?\n\nRow: " + oneLine(row.Content) + "\n" + reference,
			Criteria: map[string]string{
				"yes": "The observation already states it.",
				"no":  "The observation does not state it.",
			},
		}
		questions["touches_"+id] = modelModule.Choice{
			Instructions: "Does the row make this observation stale or wrong?\n\nRow: " + oneLine(row.Content) + "\n" + reference,
			Criteria: map[string]string{
				"yes": "The observation is now stale, superseded or contradicted.",
				"no":  "The observation remains correct.",
			},
		}
	}
	return questions
}

func triageCandidateID(index int) string {
	return fmt.Sprintf("c%d", index)
}

// triageState carries the row together with the observations it may restate.
//
// The candidates must be in the state, not only inside the per-candidate
// covers/touches questions: asked "which relation" with the observations
// nowhere in its context, the judge answers "new" even for a row whose text is
// a 0.98-cosine duplicate of a stored observation (measured). With the same
// observations in the state the same pair flips to "restates".
func triageState(row consolidationSourceRow, candidates []consolidationObservation) map[string]string {
	state := map[string]string{"fact": oneLine(row.Content)}
	if len(candidates) == 0 {
		return state
	}
	var rendered strings.Builder
	for i, candidate := range candidates {
		rendered.WriteString(triageCandidateID(i))
		rendered.WriteString(": ")
		rendered.WriteString(oneLine(candidate.Text))
		rendered.WriteString("\n")
	}
	state["observations"] = strings.TrimRight(rendered.String(), "\n")
	return state
}

// judgeRow asks the decision model about one row and reads the answers by label.
func (s *MemoryMessageService) judgeRow(ctx context.Context, target *modelTarget, row consolidationSourceRow, candidates []consolidationObservation) (*triageDecision, error) {
	questions := triageQuestionSet(row, candidates)
	name := target.ModelName
	response, err := target.Driver.Decide(ctx, &name, &modelModule.DecideRequest{
		State:     triageState(row, candidates),
		Questions: questions,
	}, target.APIConfig, nil)
	if err != nil {
		return nil, err
	}
	if response == nil || len(response.Answers) == 0 {
		return nil, fmt.Errorf("memory: triage returned no answers for row %s", row.ID)
	}

	return triageDecisionFromAnswers(response.Answers, candidates), nil
}

// triageDecisionFromAnswers turns one response into the routing decision. It is
// pure so the routing rules can be tested without an endpoint.
func triageDecisionFromAnswers(answers map[string]modelModule.DecisionAnswer, candidates []consolidationObservation) *triageDecision {
	decision := &triageDecision{Relation: triageAnswerLabel(answers[triageRelationQuestion])}

	// A "touches" yes vetoes the relation: the observation is stale or
	// contradicted, which only the merge model can resolve, so the row must
	// reach it even when the relation says the row restates something.
	for i := range candidates {
		if triageAnswerLabel(answers["touches_"+triageCandidateID(i)]) == triageAnswerYes {
			decision.Relation = triageRelationChanges
			decision.Match = &candidates[i]
			return decision
		}
	}

	if decision.Relation == triageRelationRestates {
		if match := triageMatchedObservation(answers, candidates); match != nil {
			decision.Match = match
			return decision
		}
		// A restatement with no target cannot be attached; the merge model still
		// sees the row and decides what to do with it.
		decision.Relation = triageRelationNew
	}
	return decision
}

// triageMatchedObservation picks the candidate the judge named, and only when
// that candidate actually covers the row.
//
// The covers answer is what makes attaching safe: relation alone is the coarse
// question and it over-fires once the candidates are in the state (measured 38
// of 40 rows called "restates"), while attaching a row to an observation that
// does not state it would drop the row's content instead of merging it. So a
// restatement needs both the relation and a covers=yes on its target.
func triageMatchedObservation(answers map[string]modelModule.DecisionAnswer, candidates []consolidationObservation) *consolidationObservation {
	if len(candidates) == 1 {
		if triageAnswerLabel(answers["covers_"+triageCandidateID(0)]) == triageAnswerYes {
			return &candidates[0]
		}
		return nil
	}
	label := triageAnswerLabel(answers[triageMatchQuestion])
	for i := range candidates {
		if triageCandidateID(i) != label {
			continue
		}
		if triageAnswerLabel(answers["covers_"+triageCandidateID(i)]) == triageAnswerYes {
			return &candidates[i]
		}
		return nil
	}
	return nil
}

// triageAnswerLabel reads a choice answer by label. The endpoint already picks
// the winning label, so the distribution is only a fallback for a reply that
// carries probabilities without a chosen label.
func triageAnswerLabel(answer modelModule.DecisionAnswer) string {
	if label, ok := answer.ChosenLabel(); ok {
		return label
	}
	best := ""
	bestProbability := -1.0
	for label, probability := range answer.Probabilities {
		if probability > bestProbability {
			best, bestProbability = label, probability
		}
	}
	return best
}

// memoryDecisionTarget resolves the memory's decision model. A nil target with a
// nil error means the memory configures none, which is triage being off rather
// than a failure.
func (s *MemoryMessageService) memoryDecisionTarget(ctx context.Context, mem *CreateMemoryResponse) (*modelTarget, error) {
	if mem == nil {
		return nil, nil
	}
	ref := ""
	if mem.TenantDecisionID != nil {
		ref = strings.TrimSpace(*mem.TenantDecisionID)
	}
	if ref == "" && mem.DecisionID != nil {
		ref = strings.TrimSpace(*mem.DecisionID)
	}
	if ref == "" {
		return nil, nil
	}
	if _, unavailable := triageUnavailableModels.Load(ref); unavailable {
		return nil, nil
	}
	target, err := NewModelFactory().resolveConfig(permission.WithTenantID(ctx, mem.TenantID), entity.ModelTypeDecision, ref)
	if err != nil {
		return nil, err
	}
	return target, nil
}

// triageConsolidationRows is the pass's optional first exchange. Rows it calls
// chatter are stamped and never reach the merge prompt; rows it calls
// restatements attach to the observation they repeat and never reach it either.
// Everything else — new knowledge, changes, anything the judge is unsure about,
// and every row when the judge is unavailable — goes to the merge model.
func (s *MemoryMessageService) triageConsolidationRows(ctx context.Context, mem *CreateMemoryResponse, rows []consolidationSourceRow, now time.Time) (kept []consolidationSourceRow, handled int, err error) {
	if len(rows) == 0 {
		return rows, 0, nil
	}
	resolveTarget := s.triageTarget
	if resolveTarget == nil {
		resolveTarget = s.memoryDecisionTarget
	}
	judge := s.triageJudge
	if judge == nil {
		judge = s.judgeRow
	}
	target, resolveErr := resolveTarget(ctx, mem)
	if resolveErr != nil {
		// The configured model could not be resolved (deleted, no access). That
		// is a configuration fault, not a measurement, so it is reported and the
		// pass continues without triage.
		common.Warn(fmt.Sprintf("memory: triage skipped for %s, the configured decision model is unusable: %v", mem.ID, resolveErr))
		return rows, 0, nil
	}
	if target == nil {
		return rows, 0, nil
	}

	indexNames := memoryRowIndexNames(mem, s.memories.docEngine)
	if len(indexNames) == 0 {
		return rows, 0, fmt.Errorf("memory: no index for the memory's rows")
	}
	indexName := indexNames[0]
	stamp := now.Format(memoryTimeLayout)

	kept = make([]consolidationSourceRow, 0, len(rows))
	failures := 0
	var chatter, restates, judged, withCandidates, newRows, changes int
	for i, row := range rows {
		if err := memoryTaskContextError(ctx); err != nil {
			return nil, handled, err
		}
		if failures >= triagePassFailureLimit {
			kept = append(kept, rows[i:]...)
			return kept, handled, nil
		}
		candidates, err := s.recallTriageCandidates(ctx, mem, row)
		if err != nil {
			return nil, handled, err
		}
		if len(candidates) > 0 {
			withCandidates++
		}
		if err := memoryTaskContextError(ctx); err != nil {
			return nil, handled, err
		}
		decision, judgeErr := judge(ctx, target, row, candidates)
		if err := memoryTaskContextError(ctx); err != nil {
			return nil, handled, err
		}
		if isTemporaryConsolidationProviderError(judgeErr) {
			return nil, handled, judgeErr
		}
		if judgeErr != nil {
			failures++
			common.Warn(fmt.Sprintf("memory: triage skipped row %s of %s: %v", row.ID, mem.ID, judgeErr))
			if triageIsPermanentFailure(judgeErr) {
				triageUnavailableModels.Store(modelReferenceOf(mem), struct{}{})
				common.Warn(fmt.Sprintf("memory: triage disabled for memory %s, the decision endpoint does not accept these questions: %v", mem.ID, judgeErr))
				kept = append(kept, rows[i:]...)
				return kept, handled, nil
			}
			kept = append(kept, row)
			continue
		}
		failures = 0
		judged++

		switch decision.Relation {
		case triageRelationChatter:
			if memoryHasCustomMission(mem) {
				// A memory that says what it wants to track decides what counts as
				// chatter; the judge does not overrule an operator's mission.
				kept = append(kept, row)
				continue
			}
			if err := s.markRowsConsolidated(ctx, mem, []consolidationSourceRow{row}, now); err != nil {
				return kept, handled, err
			}
			handled++
			chatter++
		case triageRelationRestates:
			if decision.Match == nil {
				kept = append(kept, row)
				continue
			}
			if err := s.attachRestatement(ctx, mem, indexName, *decision.Match, row, stamp); err != nil {
				return kept, handled, err
			}
			handled++
			restates++
		case triageRelationChanges:
			changes++
			kept = append(kept, row)
		default:
			newRows++
			kept = append(kept, row)
		}
	}
	// The split is the measurement of a pass: without it "triage ran and found
	// nothing" and "triage never ran" look identical in the logs.
	common.Info(fmt.Sprintf("memory: triage judged %d row(s) of %s: chatter=%d restates=%d new=%d changes=%d candidates=%d kept=%d",
		judged, mem.ID, chatter, restates, newRows, changes, withCandidates, len(kept)))
	return kept, handled, nil
}

// recallTriageCandidates finds the observations a row may restate. It uses the
// merge exchange's own near-duplicate floor, not triage's wider one.
//
// The wider 0.75 floor was measured to be too loose for attaching: at 0.75 the
// judge called 38 of 40 rows "restates" while only a quarter of them were above
// 0.90 cosine, and attaching a row that merely *relates* to an observation drops
// the detail the row added. A restatement has to be a duplicate, so the recall
// uses the same 0.90 the merge exchange dedups at.
func (s *MemoryMessageService) recallTriageCandidates(ctx context.Context, mem *CreateMemoryResponse, row consolidationSourceRow) ([]consolidationObservation, error) {
	return s.recallObservationCandidates(ctx, mem, row.MergeGroup, row.Content, memoryConsolidationCandidateSimilarity, triageCandidateLimit, nil)
}

// attachRestatement adds a row to the observation that already says it. The
// wording is deliberately left alone: a restatement adds evidence, and rewriting
// it would churn the sentence every pass.
func (s *MemoryMessageService) attachRestatement(ctx context.Context, mem *CreateMemoryResponse, indexName string, observation consolidationObservation, row consolidationSourceRow, stamp string) error {
	mentionedAt := strings.TrimSpace(row.MentionedAt)
	if mentionedAt == "" {
		mentionedAt = stamp
	}
	merged := mergeMessageIDs(observation.SourceMessageIDs, []int64{row.MessageID})
	if err := s.rewriteObservation(ctx, mem, indexName, observation, observation.Text, merged, observation.History, mentionedAt, stamp); err != nil {
		return err
	}
	return s.stampObservationRows(ctx, mem, indexName,
		map[string]consolidationSourceRow{row.ID: row},
		map[string]string{row.ID: observation.ID}, stamp)
}

// memoryHasCustomMission reports whether the memory's own description scopes what
// it tracks. The default mission does not count: it says "track anything
// notable", which is exactly the case where chatter may be dropped.
func memoryHasCustomMission(mem *CreateMemoryResponse) bool {
	if mem == nil || mem.Description == nil {
		return false
	}
	return strings.TrimSpace(*mem.Description) != ""
}

// modelReferenceOf returns the reference triage resolved, for caching a
// deployment-level rejection.
func modelReferenceOf(mem *CreateMemoryResponse) string {
	if mem == nil {
		return ""
	}
	if mem.TenantDecisionID != nil && strings.TrimSpace(*mem.TenantDecisionID) != "" {
		return strings.TrimSpace(*mem.TenantDecisionID)
	}
	if mem.DecisionID != nil {
		return strings.TrimSpace(*mem.DecisionID)
	}
	return ""
}

// triageIsPermanentFailure reports whether retrying would be pointless: the
// endpoint rejected the request shape, or the driver does not implement Decide at
// all.
func triageIsPermanentFailure(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	for _, marker := range []string{"invalidparameter", "no such method", "unsupported", "invalid systemone request"} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}
