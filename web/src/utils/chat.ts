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

import {
  ChatVariableEnabledField,
  EmptyConversationId,
  MessageType,
} from '@/constants/chat';
import {
  IMessage,
  IReference,
  IReferenceObject,
  Message,
} from '@/interfaces/database/chat';
import type { CompletionChunk } from '@/services/chat-completion-stream';
import { v4 as uuid } from 'uuid';
import {
  buildCitationDisplayMap,
  citationMarkerReg,
  normalizeCitationDigits,
  parseCitationIndex,
  resolveCitationChunk,
} from './citation-utils';

export const isConversationIdExist = (conversationId: string) => {
  return conversationId !== EmptyConversationId && conversationId !== '';
};

export const buildMessageUuid = (message: Partial<Message | IMessage>) => {
  if ('id' in message && message.id) {
    return message.id;
  }
  return uuid();
};

export const buildMessageListWithUuid = (messages?: Message[]) => {
  return (
    messages?.map((message) => {
      const phase = message.phase ?? message.status;
      const storedLegacyAnswer =
        message.role === MessageType.Assistant &&
        !message.turn_view_version &&
        (!phase || phase === 'completed' || phase === 'interrupted');
      return {
        ...message,
        id: buildMessageUuid(message),
        content: storedLegacyAnswer
          ? restoreStoredThinkingBoundary(message.content)
          : message.content,
      };
    }) ?? []
  );
};

export const buildReferenceObject = (
  reference?: IReference,
): IReferenceObject => ({
  chunks: Object.fromEntries(
    (reference?.chunks ?? []).map((chunk, index) => [
      chunk.citation_id ?? String(index),
      chunk,
    ]),
  ),
  doc_aggs: Object.fromEntries(
    Object.values(reference?.doc_aggs ?? {}).map((document) => [
      document.doc_id,
      document,
    ]),
  ),
});

export const generateConversationId = () => {
  return uuid().replace(/-/g, '');
};

// When rendering each message, add a prefix to the id to ensure uniqueness.
export const buildMessageUuidWithRole = (
  message: Partial<Message | IMessage>,
) => {
  return `${message.role}_${message.id}`;
};

/** Merges streamed deltas, replacing the visible text with a final answer. */
export function mergeAnswerChunk(
  previousAnswer: string,
  chunk: CompletionChunk,
): string {
  const currentAnswer = chunk.answer || '';

  let nextAnswer: string;
  if (chunk.final && currentAnswer) {
    // Final answers can add or repair citations anywhere in the text.
    // Keep streamed thinking when the final payload only contains the answer.
    const thinkEnd = lastThinkingEnd(previousAnswer);
    const thinking =
      thinkEnd > 0 &&
      !currentAnswer.includes('<think>') &&
      !currentAnswer.includes('</think>')
        ? previousAnswer.slice(0, thinkEnd) + '\n\n'
        : '';
    nextAnswer = thinking + currentAnswer;
  } else if (previousAnswer && currentAnswer.startsWith(previousAnswer)) {
    nextAnswer = currentAnswer;
  } else {
    nextAnswer = previousAnswer + currentAnswer;
  }

  if (chunk.start_to_think === true) {
    nextAnswer = nextAnswer + '<think>';
  }

  if (chunk.end_to_think === true) {
    // Keep the answer's first Markdown heading on its own line.
    nextAnswer = closeStreamedThinking(nextAnswer) + '\n\n';
  }

  return nextAnswer;
}

// Preprocess LaTeX equations to be rendered by KaTeX
// ref: https://github.com/remarkjs/react-markdown/issues/785
//
// Delimiter matching: we only treat \] and \) as block/inline endings when they
// are not part of a LaTeX command (e.g. \right], \big), \left)). Use a negative
// lookbehind (?<![a-zA-Z]) so that \] or \) preceded by a letter (command name)
// is not considered the closing delimiter. Use greedy matching so we match up to
// the last valid delimiter and avoid cutting at the first \] or \) inside the
// equation (e.g. \frac{1}{|y|} or \right]).

const BLOCK_MATH_RE = /\\\[([\s\S]*?)(?<![a-zA-Z])\\\]/g;
const INLINE_MATH_RE = /\\\(([\s\S]*?)(?<![a-zA-Z])\\\)/g;

export const preprocessLaTeX = (content: string) => {
  const normalizedContent = content
    .replace(/\\\\\[/g, '\\[')
    .replace(/\\\\\(/g, '\\(')
    .replace(/\\\\\]/g, '\\]')
    .replace(/\\\\\)/g, '\\)')
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&amp;/g, '&');

  const blockProcessedContent = normalizedContent.replace(
    BLOCK_MATH_RE,
    (_, equation) => `$$${equation}$$`,
  );

  const inlineProcessedContent = blockProcessedContent.replace(
    INLINE_MATH_RE,
    (_, equation) => `$${equation}$`,
  );

  return inlineProcessedContent;
};

type MarkdownContainer = 'quote' | number;

const markdownQuotePrefix = /^ {0,3}>[ \t]?/;
const markdownListPrefix = /^ {0,3}(?:[-+*]|\d{1,9}[.)])[ \t]+/;
const markdownThematicBreak =
  /^ {0,3}(?:-(?:[ \t]*-){2,}|\*(?:[ \t]*\*){2,}|_(?:[ \t]*_){2,})[ \t]*$/;
const markdownFence = /^([ \t]*)(`{3,}|~{3,})(.*)$/;

type MarkdownFenceRange = {
  start: number;
  end: number;
  closingFence?: string;
};

function expandMarkdownTabs(line: string): string {
  if (!line.includes('\t')) return line;

  let added = 0;
  return line.replace(/\t/g, (_tab, offset: number) => {
    const spaces = 4 - ((offset + added) % 4);
    added += spaces - 1;
    return ' '.repeat(spaces);
  });
}

function continueMarkdownContainers(
  line: string,
  containers: MarkdownContainer[],
): string | undefined {
  for (const container of containers) {
    if (container === 'quote') {
      const quote = markdownQuotePrefix.exec(line);
      if (!quote) return undefined;
      line = line.slice(quote[0].length);
    } else {
      const indent = /^[ \t]*/.exec(line)![0].length;
      if (line.trim() && indent < container) return undefined;
      line = line.slice(container);
    }
  }
  return line;
}

/** Match fences in the order of their enclosing quotes and list items. */
function* markdownFenceRanges(text: string): Generator<MarkdownFenceRange> {
  if (!text.includes('```') && !text.includes('~~~')) return;

  let open:
    | { start: number; fence: string; containers: MarkdownContainer[] }
    | undefined;
  let inheritedContainers: MarkdownContainer[] = [];
  const lines = /([^\r\n]*)(?:\r\n|\r|\n|$)/g;
  // Legacy reasoning can start immediately after its wrapper. Scan its first
  // line from the content offset so fence positions still refer to the source.
  if (text.startsWith('<think>')) lines.lastIndex = '<think>'.length;
  for (const line of text.matchAll(lines)) {
    if (!line[0]) break;
    const whole = line[1];
    // Tab columns affect container indentation. Keep source offsets unexpanded.
    const expanded = expandMarkdownTabs(whole);

    if (open) {
      const continued = continueMarkdownContainers(expanded, open.containers);
      if (continued !== undefined) {
        const match = markdownFence.exec(continued);
        if (
          match &&
          match[1].length <= 3 &&
          match[2][0] === open.fence[0] &&
          match[2].length >= open.fence.length &&
          !match[3].trim()
        ) {
          yield { start: open.start, end: line.index + whole.length };
          open = undefined;
        }
        continue;
      }

      yield { start: open.start, end: line.index };
      open = undefined;
    }

    let content = continueMarkdownContainers(expanded, inheritedContainers);
    while (content === undefined) {
      inheritedContainers.pop();
      content = continueMarkdownContainers(expanded, inheritedContainers);
    }
    const containers = inheritedContainers.slice();
    while (content) {
      const quote = markdownQuotePrefix.exec(content);
      if (!quote && markdownThematicBreak.test(content)) break;
      const prefix = quote ?? markdownListPrefix.exec(content);
      if (!prefix) break;
      const width = prefix[0].length;
      containers.push(quote ? 'quote' : width);
      content = content.slice(width);
    }
    inheritedContainers = containers;
    const match = markdownFence.exec(content);
    if (!match) continue;
    const [, indent, fence, tail] = match;
    if (fence[0] === '`' && tail.includes('`')) continue;
    open = {
      start: line.index,
      fence,
      containers:
        indent.length > 3 ? [...containers, indent.length] : containers,
    };
  }
  if (open) {
    const prefix = open.containers
      .map((container) =>
        container === 'quote' ? '> ' : ' '.repeat(container),
      )
      .join('');
    yield {
      start: open.start,
      end: text.length,
      closingFence: prefix + open.fence,
    };
  }
}

/** Serialize the stream boundary on a line outside any reasoning fence. */
export function closeStreamedThinking(text: string) {
  const newline = /[\r\n]$/.test(text) ? '' : '\n';
  let lastFenceEnd: number | undefined;
  for (const { end, closingFence } of markdownFenceRanges(text)) {
    if (closingFence) {
      return text + newline + closingFence + '\n</think>';
    }
    lastFenceEnd = end;
  }
  if (lastFenceEnd !== undefined && !text.slice(lastFenceEnd).trim()) {
    return text + newline + '</think>';
  }
  return text + '</think>';
}

function restoreStoredThinkingBoundary(text: string) {
  if (!text?.startsWith('<think>')) return text;

  // Completed legacy history serialized the wrapper before Markdown parsing.
  // Only repair a unique closing tag in a fence that reaches the end. Multiple
  // closing tags may include literal examples, so the boundary is ambiguous.
  const tag = '</think>';
  const boundary = text.indexOf(tag);
  if (boundary < 0 || boundary !== text.lastIndexOf(tag)) return text;
  const answer = text.slice(boundary + tag.length);
  if (!answer.trim()) return text;

  for (const fence of markdownFenceRanges(text)) {
    if (fence.start > boundary) break;
    if (fence.closingFence && boundary < fence.end) {
      return closeStreamedThinking(text.slice(0, boundary)) + '\n\n' + answer;
    }
  }
  return text;
}

function* matchOutsideMarkdownFences(text: string, pattern: RegExp) {
  const fences = markdownFenceRanges(text);
  let fence = fences.next().value;
  for (const match of text.matchAll(pattern)) {
    while (fence && match.index >= fence.end) fence = fences.next().value;
    if (!fence || match.index < fence.start) yield match;
  }
}

function lastThinkingEnd(text: string) {
  if (!text.includes('<think>')) return 0;
  let thinking = false;
  let end = 0;
  for (const tag of matchOutsideMarkdownFences(text, /<\/?think>/g)) {
    if (tag[0] === '<think>') thinking = true;
    else if (thinking) {
      end = tag.index + tag[0].length;
      thinking = false;
    }
  }
  return end;
}

function transformThinkBlocks(
  text: string,
  render: (content: string) => string,
) {
  if (!text.includes('<think>')) return text;

  const sections: string[] = [];
  let cursor = 0;
  let start: number | undefined;
  for (const tag of matchOutsideMarkdownFences(text, /<\/?think>/g)) {
    if (tag[0] === '<think>') {
      start ??= tag.index;
    } else if (start !== undefined) {
      sections.push(
        text.slice(cursor, start),
        render(text.slice(start + '<think>'.length, tag.index)),
      );
      cursor = tag.index + tag[0].length;
      start = undefined;
    }
  }

  if (start === undefined) {
    sections.push(text.slice(cursor));
  } else {
    sections.push(
      text.slice(cursor, start),
      render(text.slice(start + '<think>'.length)),
    );
  }
  return sections.join('');
}

export function replaceThinkToSection(
  text: string = '',
  summary: string = 'Thinking...',
) {
  // An empty reasoning block does not need a disclosure row.
  return transformThinkBlocks(text, (content) =>
    content.trim().length === 0
      ? ''
      : `<details class="think"><summary>${summary}</summary>${content}</details>`,
  );
}

export function removeThinkSection(text: string = '') {
  return transformThinkBlocks(text, () => '').trim();
}

export function replaceRetrievingToSection(text: string = '') {
  const pattern = /<retrieving>([\s\S]*?)<\/retrieving>/g;

  const result = text.replace(
    pattern,
    '<details class="retrieving"><summary>Retrieving...</summary>$1</details>',
  );

  return result;
}

// Placeholder markers used internally to protect standalone < and > from
// DOMPurify stripping. These Unicode symbols (U+27E8/U+27E9) are extremely
// unlikely to appear in normal user input.
const LT_MARKER = '\u27E8LT\u27E9';
const GT_MARKER = '\u27E8GT\u27E9';

/**
 * Escape standalone < and > that are NOT part of a matched <...> pair,
 * so that DOMPurify won't strip them as HTML tags.
 * Only brackets inside text segments (outside complete tags) are escaped;
 * matched <...> tags are left intact for DOMPurify to handle.
 */
export function escapeUnmatchedAngleBrackets(content: string): string {
  if (!content.includes('<') && !content.includes('>')) return content;

  const segments: string[] = [];
  const tags: string[] = [];
  let lastIndex = 0;

  // A continued attribute needs an assignment to distinguish it from prose
  // after an unfinished opening tag in a streamed chunk.
  const regex =
    /<\/?[a-zA-Z][\w:-]*(?:(?:[ \t]+[\w:.-]+|[ \t]*(?:\r\n?|\n)[ \t]*[\w:.-]+(?=[ \t]*=))(?:[ \t]*=[ \t]*(?:"[^"<\r\n]*"|'[^'<\r\n]*'|[^\s"'=<>]+))?)*[ \t]*(?:(?:\r\n?|\n)[ \t]*)?\/?>/g;
  for (const match of matchOutsideMarkdownFences(content, regex)) {
    segments.push(content.slice(lastIndex, match.index));
    tags.push(match[0]);
    lastIndex = match.index + match[0].length;
  }
  segments.push(content.slice(lastIndex));

  const escapedSegments = segments.map((seg) =>
    seg.replace(/</g, LT_MARKER).replace(/>/g, GT_MARKER),
  );

  return escapedSegments
    .map((seg, i) => (i < tags.length ? seg + tags[i] : seg))
    .join('');
}

/**
 * Restore escaped angle bracket markers back to HTML entities (&lt;/&gt;).
 * Must be called *after* preprocessLaTeX (which would otherwise convert
 * &lt;/&gt; back to raw <, >).
 */
export function unescapeAngleBrackets(content: string): string {
  if (!content) return content;
  return content
    .replace(new RegExp(LT_MARKER, 'g'), '&lt;')
    .replace(new RegExp(GT_MARKER, 'g'), '&gt;');
}

/**
 * Decode the &lt;/&gt; entities restored by unescapeAngleBrackets.
 * react-markdown decodes character references in prose, but code blocks and
 * inline code are literal, so the entities would render as-is there. Code
 * renderers call this to show the original < and > the model emitted.
 */
export function decodeAngleBracketEntities(content: string): string {
  if (!content) return content;
  return content.replace(/&lt;/g, '<').replace(/&gt;/g, '>');
}

export function setInitialChatVariableEnabledFieldValue(
  field: ChatVariableEnabledField,
) {
  return field !== ChatVariableEnabledField.MaxTokensEnabled;
}

const ShowImageFields = ['image', 'table'];

export function showImage(filed?: string) {
  return ShowImageFields.some((x) => x === filed);
}

export function setChatVariableEnabledFieldValuePage() {
  const variableCheckBoxFieldMap = Object.values(
    ChatVariableEnabledField,
  ).reduce<Record<string, boolean>>((pre, cur) => {
    pre[cur] = cur !== ChatVariableEnabledField.MaxTokensEnabled;
    return pre;
  }, {});

  return variableCheckBoxFieldMap;
}

const oldReg = /(#{2}[0-9\u0660-\u0669\u06F0-\u06F9]+\${2})/g;
export const currentReg = citationMarkerReg;
export {
  buildCitationDisplayMap,
  normalizeCitationDigits,
  parseCitationIndex,
  resolveCitationChunk,
};
export type { CitationKey } from './citation-utils';

// To be compatible with the old index matching mode
export const replaceTextByOldReg = (text: string) => {
  return text?.replace(oldReg, (substring: string) => {
    return `[ID:${substring.slice(2, -2)}]`;
  });
};
