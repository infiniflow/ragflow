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

// Native DeepSeek Harness (DSH) plugin for RAGFlow Agent Memory capture.
//
// It listens to the event-sourced session log (`session/event`) and the
// `agent/pre-step` waterfall. Human prompts are forwarded locally to the
// RAGFlow CLI hook at pre-step, which captures them in the local queue and
// returns the first-turn/post-compaction recall reminder that is injected into
// the same request. Tool calls/results, final assistant text, turn end,
// compaction and session lifecycle events are streamed from the session log.
// No transcript files are ever opened and no network call is made here.

import {
  buildEvent,
  contentAttachments,
  contentText,
  digestSessionEvent,
  isSubagentSession,
  name,
  parentSessionID,
  preStepPromptEvent,
  reminderUserMessage,
  runHook,
  sessionID,
  sessionMeta,
} from './adapter.js'

export { name }

export const inject = ['sessions']

export function apply(ctx, rawConfig = {}) {
  const config = {
    cliPath: rawConfig.cliPath || 'ragflow-cli',
    configPath: rawConfig.configPath || '',
    queueDir: rawConfig.queueDir || '',
  }
  const state = {
    lastAssistant: new Map(),
    assistantEntries: new Map(),
    toolCalls: new Map(),
    pendingReminder: new Map(),
    subagents: new Map(),
    subagentEvidence: new Map(),
    subagentStarted: new Set(),
    subagentDone: new Set(),
  }

  const rememberSubagent = (session) => {
    if (!isSubagentSession(session)) return ''
    const child = sessionID(session)
    const parent = parentSessionID(session)
    if (child && parent && child !== parent) state.subagents.set(child, parent)
    return child
  }

  const addEvidence = (child, line) => {
    if (!child || !line) return
    const list = state.subagentEvidence.get(child) || []
    if (list.length < 8) list.push(String(line).replace(/\s+/g, ' ').slice(0, 180))
    state.subagentEvidence.set(child, list)
  }

  const stopSubagent = (child, event) => {
    const parent = state.subagents.get(child) || ''
    if (!parent || state.subagentDone.has(child)) return
    const result = state.lastResponse?.get(child) || ''
    const evidence = state.subagentEvidence.get(child) || []
    const summary = [
      result,
      evidence.length ? `Evidence: ${evidence.join('; ')}` : '',
    ].filter(Boolean).join('\n').slice(0, 280)
    state.subagentDone.add(child)
    runHook(config, buildEvent('dsh', parent, 'SubagentStop', {
      agent_id: child,
      agent_type: 'subagent',
      last_assistant_message: summary,
    }))
  }

  ctx.on('session/created', (session) => {
    try {
      const child = rememberSubagent(session)
      if (child) return
      const id = sessionID(session)
      if (!id) return
      const meta = sessionMeta(session)
      runHook(config, buildEvent('dsh', id, 'SessionStart', {
        source: 'startup',
        cwd: meta?.cwd || '',
      }))
    } catch {
      // Hook failures must not veto session creation.
    }
  })

  ctx.on('session/event', (session, event) => {
    try {
      const id = sessionID(session)
      const isChild = isSubagentSession(session) || state.subagents.has(id)
      if (isChild) {
        rememberSubagent(session)
        const data = event?.data || {}
        if (event?.type === 'tool/call') {
          const args = data.arguments && typeof data.arguments === 'object'
            ? (data.arguments.command || data.arguments.path || data.arguments.file_path || '')
            : String(data.arguments || '')
          addEvidence(id, `${data.name || 'tool'} ${args}`)
        } else if (event?.type === 'tool/result') {
          const error = data.error?.reason || data.error?.name || data.error?.code
          addEvidence(id, `result${error ? ' error: ' + error : ''}`)
        }
        const outgoing = digestSessionEvent(state, session, event)
        if (event?.type === 'turn/end') stopSubagent(id)
        else if (outgoing) {
          // Child public messages stay associated with the parent turn through
          // the bounded SubagentStop summary; they are not separate sessions.
        }
        return
      }
      const outgoing = digestSessionEvent(state, session, event)
      if (outgoing) runHook(config, outgoing)
    } catch {
      // Hook failures are isolated from the host session.
    }
  })

  if (typeof ctx.on === 'function') {
    ctx.on('session/disposed', (session) => {
      try {
        const sessionId = sessionID(session)
        if (!sessionId) return
        if (isSubagentSession(session) || state.subagents.has(sessionId)) {
          stopSubagent(sessionId, undefined)
          state.subagents.delete(sessionId)
          state.subagentEvidence.delete(sessionId)
          state.subagentStarted.delete(sessionId)
          state.subagentDone.delete(sessionId)
          state.lastResponse?.delete(sessionId)
          state.toolCalls?.delete(sessionId)
          return
        }
        state.lastAssistant.delete(sessionId)
        state.assistantEntries.delete(sessionId)
        state.toolCalls?.clear?.()
        state.pendingReminder.delete(sessionId)
        runHook(config, {
          host: 'dsh',
          hook_event_name: 'SessionEnd',
          session_id: sessionId,
          timestamp: new Date().toISOString(),
        })
      } catch {
        // ignore
      }
    })
  }

  ctx.on('agent/pre-step', async (payload, next) => {
    const agent = payload?.agent
    const session = agent?.session || agent
    rememberSubagent(session)
    const sessionId = String(agent?.id ?? sessionID(session))
    const isChild = isSubagentSession(session) || state.subagents.has(sessionId)
    if (isChild) {
      try {
        const outgoing = preStepPromptEvent(agent, payload)
        const parent = state.subagents.get(sessionId) || parentSessionID(session)
        if (outgoing && parent) {
          if (!state.subagentStarted.has(sessionId)) {
            state.subagentStarted.add(sessionId)
            runHook(config, buildEvent('dsh', parent, 'SubagentStart', {
              agent_id: sessionId,
              agent_type: 'subagent',
            }))
          }
          runHook(config, buildEvent('dsh', parent, 'UserPromptSubmit', {
            agent_id: sessionId,
            prompt: outgoing.prompt,
            attachments: outgoing.attachments,
            cwd: outgoing.cwd,
          }))
        }
      } catch {
        // Child capture stays isolated from the parent step.
      }
      return await next()
    }
    try {
      const outgoing = preStepPromptEvent(agent, payload)
      if (outgoing) {
        const reminder = runHook(config, outgoing)
        if (reminder) state.pendingReminder.set(sessionId, reminder)
      }
    } catch {
      // A local capture failure must never block the step.
    }
    const decision = await next()
    if (!decision || decision.kind === 'reject') return decision
    const reminder = state.pendingReminder.get(sessionId)
    if (!reminder) return decision
    state.pendingReminder.delete(sessionId)
    const message = reminderUserMessage(reminder)
    const messages = Array.isArray(decision.messages) ? decision.messages.slice() : []
    messages.push(message)
    return { ...decision, messages }
  })
}
