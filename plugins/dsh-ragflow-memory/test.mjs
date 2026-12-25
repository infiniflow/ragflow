/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import path from 'node:path'
import {
  digestSessionEvent,
  isHumanMessage,
  isSubagentSession,
  parentSessionID,
  preStepPromptEvent,
  reminderUserMessage,
  sessionID,
  toolArguments,
} from './adapter.js'

const here = path.dirname(fileURLToPath(import.meta.url))
const samples = JSON.parse(readFileSync(path.join(here, '..', 'samples', 'dsh', 'session_events.json'), 'utf8'))
const state = { lastAssistant: new Map(), assistantEntries: new Map() }
const session = { id: samples.session_id, meta: { cwd: samples.cwd } }
const out = []
for (const event of samples.events) {
  const normalized = digestSessionEvent(state, session, event)
  if (normalized) out.push(normalized)
}
assert.equal(out[0].hook_event_name, 'SessionStart')
const toolCall = out.find((e) => e.hook_event_name === 'PreToolUse')
assert.equal(toolCall.turn_id, '1')
assert.deepEqual(toolCall.tool_input, { command: 'go test ./internal/cli/...' })
const toolResult = out.find((e) => e.hook_event_name === 'PostToolUse')
assert.equal(toolResult.tool_use_id, 'c1')
const stop = out.find((e) => e.hook_event_name === 'Stop')
assert.equal(stop.turn_id, '1')
assert.equal(stop.last_assistant_message, 'All queue tests pass.')

// assistant/message hidden reasoning blocks are excluded; only text blocks remain.
state.assistantEntries.delete('s-hidden')
const hidden = digestSessionEvent(state, session, {
  type: 'assistant/message',
  data: { turn: 2, message: { content: [{ type: 'thinking', text: 'SECRET_REASONING' }, { type: 'text', text: 'public answer' }] } },
})
assert.equal(hidden, null)
assert.deepEqual(state.assistantEntries.get(samples.session_id), ['public answer'])

// A multi-step turn keeps earlier public assistant text as progress while the
// last assistant message remains the final response.
state.assistantEntries.clear()
digestSessionEvent(state, session, { type: 'assistant/message', data: { turn: 2, message: { content: [{ type: 'text', text: 'progress note' }] } } })
digestSessionEvent(state, session, { type: 'assistant/message', data: { turn: 2, message: { content: [{ type: 'text', text: 'final reply' }] } } })
const stopWithProgress = digestSessionEvent(state, session, { type: 'turn/end', data: { turn: 2, reason: 'completed' } })
assert.deepEqual(stopWithProgress.progress, ['progress note'])
assert.equal(stopWithProgress.last_assistant_message, 'final reply')

const prompt = preStepPromptEvent(session, {
  turn: 3,
  messages: [
    { id: 'm1', role: 'user', source: { kind: 'user' }, content: [{ type: 'text', text: 'hello' }, { type: 'image', mimeType: 'image/png' }] },
    { id: 'm2', role: 'user', source: { kind: 'ragflow-memory' }, content: [{ type: 'text', text: 'reminder must not be captured' }] },
  ],
})
assert.equal(prompt.hook_event_name, 'UserPromptSubmit')
assert.equal(prompt.prompt, 'hello')
assert.equal(prompt.attachments.length, 1)
assert.equal(isHumanMessage({ role: 'user', source: { kind: 'ragflow-memory' } }), false)
assert.equal(toolArguments('{"a":1}').a, 1)
const reminder = reminderUserMessage('recall')
assert.equal(reminder.role, 'user')
assert.equal(reminder.source.kind, 'ragflow-memory')
assert.equal(reminder.source.summary, 'recall')
assert.equal(sessionID(session), samples.session_id)
const child = { id: 'child-1', header: { origin: 'subagent', parentSession: samples.session_id, cwd: '/repo' } }
assert.equal(isSubagentSession(child), true)
assert.equal(parentSessionID(child), samples.session_id)
console.log('dsh plugin adapter tests passed')

// Mixed sample: injected skill/runtime messages never become human prompts,
// hidden reasoning never enters captured text, and an out-of-order tool result
// still carries its id/status while the later call carries the tool name/input.
const mixed = JSON.parse(readFileSync(path.join(here, '..', 'samples', 'dsh', 'session_events_mixed.json'), 'utf8'))
const humanMessages = mixed.events
  .filter((event) => event.type === 'user/message')
  .map((event) => ({ id: String(event.seq), role: event.data.role, source: event.data.source, content: event.data.content }))
const mixedPrompt = preStepPromptEvent({ id: mixed.session_id, session: { meta: { cwd: mixed.cwd } } }, { turn: 1, messages: humanMessages })
assert.equal(mixedPrompt.prompt, 'real user question')
assert.equal(isHumanMessage({ role: 'user', source: { kind: 'skill-catalog' } }), false)
assert.equal(isHumanMessage({ role: 'user', source: { kind: 'runtime-context' } }), false)
assert.equal(isHumanMessage({ role: 'developer', source: { kind: 'user' } }), false)
const mixedState = { lastAssistant: new Map(), assistantEntries: new Map(), toolCalls: new Map(), lastResponse: new Map() }
const mixedSession = { id: mixed.session_id, meta: { cwd: mixed.cwd } }
const mixedOut = []
for (const event of mixed.events) {
  const normalized = digestSessionEvent(mixedState, mixedSession, event)
  if (normalized) mixedOut.push(normalized)
}
const lateResult = mixedOut.find((event) => event.tool_use_id === 'late-call')
assert.equal(lateResult.is_error, true)
assert.equal(lateResult.tool_name, undefined)
const lateCall = mixedOut.find((event) => event.hook_event_name === 'PreToolUse' && event.tool_use_id === 'late-call')
assert.equal(lateCall.tool_name, 'bash')
assert.deepEqual(lateCall.tool_input, { command: 'go test ./...' })
const ownResult = mixedOut.find((event) => event.tool_use_id === 'mcp-own')
assert.equal(ownResult.tool_name, 'mcp__ragflow__memory_search_facts')
const mixedStop = mixedOut.find((event) => event.hook_event_name === 'Stop')
assert.equal(mixedStop.last_assistant_message, 'public intermediate reply')
assert.ok(!JSON.stringify(mixedOut).includes('hidden reasoning must not be captured'))
assert.ok(!JSON.stringify(mixedOut).includes('injected skill must not enter facts'))
assert.ok(!JSON.stringify(mixedOut).includes('runtime injection must not enter facts'))
console.log('dsh mixed adapter tests passed')
