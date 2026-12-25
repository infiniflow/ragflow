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

// Host adapter helpers for the native DSH Agent Memory plugin.
// The plugin reads only session events and pre-step messages; it never opens a
// transcript file and never sends network requests itself. Local queue writes
// go through the RAGFlow CLI hook command.

import { spawnSync } from 'node:child_process'
import { randomUUID } from 'node:crypto'

export const name = 'ragflow-memory'

export function contentText(content) {
  if (typeof content === 'string') return content
  if (!Array.isArray(content)) return ''
  const out = []
  for (const block of content) {
    if (!block || typeof block !== 'object') continue
    // Only public text blocks: hidden reasoning/thinking and tool-use blocks are
    // deliberately excluded from captured text.
    if ((block.type === 'text' || block.type === 'input_text' || block.type === 'output_text' || block.type === '') && typeof block.text === 'string') {
      out.push(block.text)
    }
  }
  return out.join('\n')
}

export function contentAttachments(content) {
  if (!Array.isArray(content)) return []
  const out = []
  for (const block of content) {
    if (!block || typeof block !== 'object') continue
    if (block.type !== 'image' && block.type !== 'file' && block.type !== 'attachment' && block.type !== 'document') continue
    const att = { count: 1 }
    const filename = block.filename || block.name || block.file_name
    if (typeof filename === 'string' && !filename.includes('://') && !filename.toLowerCase().includes('base64')) {
      att.filename = filename
    }
    const mime = block.mimeType || block.mime_type || block.mediaType
    if (typeof mime === 'string') att.mime_type = mime
    out.push(att)
  }
  return out
}

export function isHumanMessage(message) {
  if (!message || message.role !== 'user') return false
  if (!message.source) return true
  // Only real human prompts are captured. Skill catalogs, runtime/system
  // injections, compact checkpoints, subagent messages and RAGFlow's own
  // recall reminders all carry a non-user source kind.
  return message.source.kind === 'user'
}

export function buildEvent(host, sessionId, eventName, data = {}) {
  const event = {
    host,
    hook_event_name: eventName,
    session_id: sessionId,
    timestamp: new Date().toISOString(),
  }
  for (const [key, value] of Object.entries(data)) {
    if (value !== undefined && value !== null && value !== '') event[key] = value
  }
  return event
}

export function toolArguments(raw) {
  if (!raw) return undefined
  if (typeof raw === 'object') return raw
  if (typeof raw !== 'string') return undefined
  try {
    const parsed = JSON.parse(raw)
    return parsed && typeof parsed === 'object' ? parsed : { raw }
  } catch {
    return { raw }
  }
}

export function toolResultContent(data) {
  const message = data?.message
  if (!message) return undefined
  return contentText(message.content)
}

export function reminderUserMessage(text) {
  const summary = String(text || '').split('\n')[0].slice(0, 160)
  return Object.freeze({
    id: randomUUID(),
    role: 'user',
    content: [{ type: 'text', text }],
    source: { kind: 'ragflow-memory', form: 'notice', summary },
  })
}

export function sessionID(session) {
  return String(session?.id ?? session?.header?.id ?? session?.sessionId ?? '')
}

export function sessionMeta(session) {
  return session?.meta || session?.header?.meta || session?.header || {}
}

export function isSubagentSession(session) {
  return sessionMeta(session)?.origin === 'subagent'
}

export function parentSessionID(session) {
  const meta = sessionMeta(session)
  return String(meta?.parentSession ?? meta?.parent ?? '')
}

export function runHook(config, event, env = process.env) {
  if (!config || !config.cliPath) return ''
  const args = ['memory', 'hook', '--host', 'dsh']
  if (config.configPath) args.push('--config', config.configPath)
  const childEnv = { ...env }
  if (config.queueDir) childEnv.RAGFLOW_AGENT_MEMORY_STATE_DIR = config.queueDir
  const result = spawnSync(config.cliPath, args, {
    input: JSON.stringify(event),
    encoding: 'utf8',
    timeout: 4000,
    env: childEnv,
  })
  if (result.error || result.status !== 0) return ''
  const text = (result.stdout || '').trim()
  if (!text) return ''
  try {
    const parsed = JSON.parse(text)
    return parsed.additionalContext || parsed.hookSpecificOutput?.additionalContext || ''
  } catch {
    return ''
  }
}

// digestSessionEvent turns one native DSH session/event into zero or one
// normalized agent memory event. Turn/end carries the accumulated final
// assistant text; tool events carry turn_id and call ids.
export function digestSessionEvent(state, session, event) {
  const sessionId = sessionID(session)
  if (!sessionId || !event || !event.type) return null
  const data = event.data || {}
  switch (event.type) {
    case 'session/created':
      return buildEvent('dsh', sessionId, 'SessionStart', {
        source: data.source || 'startup',
        cwd: session?.meta?.cwd || session?.header?.cwd || '',
      })
    case 'user/message':
      // Human prompts are captured in agent/pre-step before the step enters,
      // which also lets the recall reminder join the same request.
      return null
    case 'assistant/message': {
      const text = contentText(data.message?.content)
      if (text) {
        const list = state.assistantEntries.get(sessionId) || []
        list.push(text)
        state.assistantEntries.set(sessionId, list)
      }
      return null
    }
    case 'tool/call':
      if (data.callId && state.toolCalls?.set) {
        state.toolCalls.set(String(data.callId), {
          name: data.name,
          arguments: toolArguments(data.arguments),
        })
      }
      return buildEvent('dsh', sessionId, 'PreToolUse', {
        turn_id: String(data.turn),
        tool_name: data.name,
        tool_use_id: data.callId,
        tool_input: toolArguments(data.arguments),
      })
    case 'tool/result': {
      const response = toolResultContent(data)
      const structuredError = data.message?.isError || data.message?.error || data.error
      const callId = data.callId || data.message?.source?.callId || data.message?.toolCallId
      const cached = callId && state.toolCalls?.get ? state.toolCalls.get(String(callId)) : undefined
      if (callId && state.toolCalls?.delete) state.toolCalls.delete(String(callId))
      return buildEvent('dsh', sessionId, 'PostToolUse', {
        turn_id: String(data.turn),
        tool_name: data.name || data.message?.name || cached?.name || undefined,
        tool_use_id: callId,
        tool_input: cached?.arguments,
        tool_response: data.error ? { error: data.error.reason || data.error.name || data.error.code || 'tool error' } : response,
        is_error: structuredError || undefined,
      })
    }
    case 'turn/end': {
      // DSH TurnEndReason is a tagged object ({ kind: 'completed' }), while
      // older/canonical payloads may carry a plain string.
      const reason = data.reason && typeof data.reason === 'object'
        ? String(data.reason.kind || 'completed')
        : String(data.reason || 'completed')
      const interrupted = !['completed', 'success', 'stop'].includes(reason)
      const entries = state.assistantEntries.get(sessionId) || []
      const response = entries.length ? entries[entries.length - 1] : (state.lastAssistant.get(sessionId) || '')
      const progress = entries.length > 1 ? entries.slice(0, -1) : []
      state.lastAssistant.delete(sessionId)
      state.assistantEntries.delete(sessionId)
      if (response) {
        if (!state.lastResponse) state.lastResponse = new Map()
        state.lastResponse.set(sessionId, response)
      }
      return buildEvent('dsh', sessionId, interrupted ? 'Interrupt' : 'Stop', {
        turn_id: String(data.turn),
        reason,
        last_assistant_message: response,
        progress: progress.length ? progress : undefined,
        interrupted: interrupted || undefined,
      })
    }
    case 'compaction/start':
      return buildEvent('dsh', sessionId, 'PreCompact', { turn_id: String(data.turn ?? ''), trigger: 'auto' })
    case 'compaction/end':
      return buildEvent('dsh', sessionId, 'PostCompact', { turn_id: String(data.turn ?? ''), trigger: 'auto' })
    default:
      return null
  }
}

// preStepPromptEvent extracts human prompt messages claimed for a step.
export function preStepPromptEvent(agent, payload) {
  const sessionId = String(agent?.id ?? '')
  if (!sessionId) return null
  const messages = Array.isArray(payload?.messages) ? payload.messages : []
  const texts = []
  const attachments = []
  for (const message of messages) {
    if (!isHumanMessage(message)) continue
    const text = contentText(message.content)
    if (text.trim()) texts.push(text)
    attachments.push(...contentAttachments(message.content))
  }
  if (texts.length === 0 && attachments.length === 0) return null
  return buildEvent('dsh', sessionId, 'UserPromptSubmit', {
    turn_id: payload.turn === undefined ? undefined : String(payload.turn),
    prompt: texts.join('\n'),
    attachments: attachments.length ? attachments : undefined,
    cwd: agent?.session?.meta?.cwd || agent?.session?.header?.cwd || '',
  })
}
