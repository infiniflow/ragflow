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

// memory_consolidation_prompt.go — the two prompt-driven exchanges of one
// consolidation pass.
//
//	merge      rewrite the batch into observations: create | update | merge | delete | skip
//	verify     one candidate pair at a time: is this the same knowledge?
//
// They are separate prompts because they answer different questions at
// different scopes: the merge model sees the observations it may rewrite, and the
// verify model compares exactly two sentences. Keeping them apart keeps each
// contract small enough for a json-object reply.
//
// Triage, the pass's optional third exchange, asks the decision model labelled
// questions one row at a time and renders no prompt: see
// memory_consolidation_triage.go.
package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// memoryDefaultConsolidationMission scopes what an observation tracks when the
// memory carries no description of its own.
const memoryDefaultConsolidationMission = "Track anything notable in the stored rows — names, numbers, dates, places, events, decisions, claims, relationships, and recurring patterns — and keep one observation per subject and attribute."

// buildMergeDecisionPrompt renders the one-candidate-pair question. It sees
// exactly two sentences, which is what makes a merge/keep answer reliable.
func buildMergeDecisionPrompt(statement string, candidate consolidationObservation) (string, string) {
	system := strings.Join([]string{
		"You decide whether a new statement is the same knowledge as an existing observation.",
		"",
		`Answer "merge" when both sentences describe the same subject and the same attribute, and the new statement adds evidence for the value the observation states (a restatement, a repeat, the same fact worded differently).`,
		`Answer "keep" when the subject, the attribute or the value differs, when the observation says less than the statement, or when the statement changes the value.`,
		"",
		"Return JSON only, with this shape:",
		`{"decision":"merge"}`,
	}, "\n")

	user := fmt.Sprintf("## Existing observation\nkey: %s\ntext: %s\n\n## New statement\ntext: %s\n",
		candidate.Key, oneLine(candidate.Text), oneLine(statement))
	return system, user
}

// parseMergeDecision reads the verify reply. Anything but an explicit merge is
// keep: creating a second observation is recoverable, folding two different
// facts into one is not.
func parseMergeDecision(reply string) bool {
	payload := extractJSONObject(reply)
	if payload == "" {
		return false
	}
	var wire struct {
		Decision string `json:"decision"`
	}
	if err := json.Unmarshal([]byte(payload), &wire); err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(wire.Decision), "merge")
}

// consolidationMission is the memory's description when it has one, else the
// default mission.
func consolidationMission(mem *CreateMemoryResponse) string {
	if mem != nil && mem.Memory.Description != nil {
		if custom := strings.TrimSpace(*mem.Memory.Description); custom != "" {
			return custom
		}
	}
	return memoryDefaultConsolidationMission
}

// buildConsolidationPrompt renders the mission, the observations the model may
// rewrite, and the new rows. The reply is an action set, not a list of
// observations: the model says what to do with each row, and the pass decides
// how that lands in storage.
func buildConsolidationPrompt(mem *CreateMemoryResponse, rows []consolidationSourceRow, observations []consolidationObservation) (string, string) {
	group := mergeGroupKey("", "")
	if len(rows) > 0 {
		group = rows[0].MergeGroup
	}
	system := strings.Join([]string{
		"You consolidate a memory bank into observations.",
		"",
		"An observation is one durable statement about a subject and one attribute: what is true, who or what is involved, and how it stands now. Rows arrive one message at a time; an observation is the merged, current understanding of those rows.",
		"",
		"Observations may have been written from earlier conversations. When the new rows continue, refine or contradict one of them, update that observation; never create a second observation for a subject and attribute an existing one already covers.",
		"",
		"Rules:",
		"- Only use the rows below. Never invent facts, names, numbers or dates.",
		"- Each observation has a stable ASCII kebab-case key describing subject and attribute, e.g. \"alice-employer\" or \"project-atlas-deadline\".",
		"- Return one action per outcome, never two actions for the same subject and attribute.",
		"",
		"Actions:",
		`- "create": the rows state knowledge no observation covers. Give "key", "text" and "source_message_ids".`,
		`- "update": an observation covers the same subject and attribute but its text must change (a new value, a corrected date). Give "target_observation_id" (or its key), "text" and "source_message_ids". Keep the newer value (later valid_at, or higher id / later row when valid_at matches) as the main current statement, and place the older value after "; previously ...".`,
		`- "merge": the rows restate an observation and add nothing. Give "target_observation_id" and "source_message_ids"; never send "text".`,
		`- "delete": an observation is no longer true and no row replaces it. Give "target_observation_id" and the rows that invalidate it.`,
		`- "skip": the rows carry no lasting knowledge (greeting, thanks, small talk, a momentary screen state). Give "source_message_ids" and a short "reason".`,
		"",
		"Every input row id must appear exactly once across all actions.",
		"- " + consolidationMergeInstruction(group),
		"- Write each observation in the language of its source rows; never translate.",
		"",
		"Return JSON only, with this shape:",
		`{"actions":[{"action":"create","key":"alice-employer","text":"Alice works at Acme (since 2024)","source_message_ids":[12,19]},{"action":"merge","target_observation_id":"<id from the list>","source_message_ids":[21]},{"action":"skip","source_message_ids":[7],"reason":"greeting"}]}`,
	}, "\n")

	var user strings.Builder
	user.WriteString("## Mission\n")
	user.WriteString(consolidationMission(mem))
	user.WriteString("\n\n## Existing observations\n")
	if len(observations) == 0 {
		user.WriteString("(none)\n")
	}
	for _, observation := range observations {
		user.WriteString(fmt.Sprintf("- id: %s", observation.ID))
		if validAt := strings.TrimSpace(observation.ValidAt); validAt != "" {
			user.WriteString(" | valid_at: " + validAt)
		}
		user.WriteString(fmt.Sprintf(" | key: %s | proof_count: %d | text: %s\n",
			observation.Key, observation.ProofCount, oneLine(observation.Text)))
	}
	user.WriteString("\n## New rows\n")
	for _, row := range rows {
		user.WriteString(fmt.Sprintf("- id: %d | valid_at: %s", row.MessageID, row.ValidAt))
		if row.InvalidAt != "" {
			user.WriteString(fmt.Sprintf(" | invalid_at: %s", row.InvalidAt))
		}
		user.WriteString(" | text: ")
		user.WriteString(oneLine(row.Content))
		user.WriteString("\n")
	}
	return system, user.String()
}

// consolidationMergeInstruction tells the model what one partition's
// observations state. A pass merges one group, so the instruction is fixed for
// the whole reply.
//
// The wording follows hindsight's split between world facts and experiences
// (its fact_type), extended with the one shape we keep apart on our side: a
// procedure, which is ordered steps rather than a statement.
func consolidationMergeInstruction(group string) string {
	switch group {
	case memoryFactTypeExperience + ":" + mergeShapeProcedure:
		return "These rows and observations are procedures the agent itself follows. State the goal and the ordered steps; never merge a one-off event into it."
	case memoryFactTypeWorld + ":" + mergeShapeProcedure:
		return "These rows and observations are procedures: a repeatable way of doing something. State the goal and the ordered steps; never merge a one-off event into it."
	case memoryFactTypeExperience + ":" + mergeShapeStatement:
		return "These rows and observations are experiences: what the agent or the user went through. State the action and its outcome; never turn an experience into a general truth about the world."
	default:
		return "These rows and observations are world facts: what is or was true. State the current state of the world; keep an event's occurrence window when it has one, and never write what someone did or felt about it as a general truth."
	}
}

// errNothingToMerge marks a reply that carried no usable action. It is not a
// model failure: the pass treats the batch as unmergeable and splits it.
var errNothingToMerge = errors.New("memory: consolidation reply has no usable action")
