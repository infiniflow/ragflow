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
} from '@/constants/chat';
import {
  IMessage,
  IReference,
  IReferenceObject,
  Message,
} from '@/interfaces/database/chat';
import type { CompletionChunk } from '@/services/chat-completion-stream';
import DOMPurify from 'dompurify';
import { Marked } from 'marked';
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
    messages?.map((x: Message | IMessage) => ({
      ...x,
      id: buildMessageUuid(x),
    })) ?? []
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
    const thinkEnd = previousAnswer.lastIndexOf('</think>');
    const thinking =
      thinkEnd >= 0 &&
      !currentAnswer.includes('<think>') &&
      !currentAnswer.includes('</think>')
        ? previousAnswer.slice(0, thinkEnd + '</think>'.length) + '\n\n'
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
    nextAnswer = nextAnswer + '</think>\n\n';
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

export function replaceThinkToSection(
  text: string = '',
  summary: string = 'Thinking...',
) {
  const pattern = /<think>([\s\S]*?)<\/think>/g;

  // An empty think section (the model replied without reasoning) must not
  // render as a bare "Thinking..." strip above the answer.
  const result = text.replace(pattern, (_match, thinkContent: string) =>
    thinkContent.trim().length === 0
      ? ''
      : `<details class="think"><summary>${summary}</summary>${thinkContent}</details>`,
  );

  return result;
}

// Strip <think> reasoning blocks so only the answer text remains.
// The second replace handles a streaming message whose block is still unclosed.
function stripThinkBlocks(text: string) {
  return text
    .replace(/<think>[\s\S]*?<\/think>/g, '')
    .replace(/<think>[\s\S]*$/, '');
}

export function removeThinkSection(text: string = '') {
  return stripThinkBlocks(text).trim();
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
  if (!content) return content;

  const segments: string[] = [];
  const tags: string[] = [];
  let lastIndex = 0;

  const regex = /<[^>]*>/g;
  let match: RegExpExecArray | null;

  while ((match = regex.exec(content)) !== null) {
    segments.push(content.slice(lastIndex, match.index));
    tags.push(match[0]);
    lastIndex = regex.lastIndex;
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

// Match the renderer's math spans and fences without typesetting them.
// Tokenize in Markdown context so escaped dollars and code stay literal.
const copyMarkdown = new Marked({
  extensions: [
    {
      name: 'mathBlock',
      level: 'block',
      start(src) {
        // A fence can interrupt a paragraph. Stop looking at the first blank
        // line to avoid rescanning the rest of the answer for each paragraph.
        const next = /\n( {0,3}\$\$|\n)/.exec(src);
        if (next && next[1] !== '\n') return next.index + 1;
      },
      tokenizer(src) {
        const fence = /^ {0,3}(\${2,})[^$\n]*(?:\n|$)/.exec(src);
        if (!fence) return;
        const end = /^ {0,3}(\${2,})[ \t]*$/gm;
        end.lastIndex = fence[0].length;
        for (let match; (match = end.exec(src));) {
          if (match[1].length >= fence[1].length) {
            return { type: 'mathBlock', raw: src.slice(0, end.lastIndex) };
          }
        }
        return { type: 'mathBlock', raw: src };
      },
      renderer: () => '<pre></pre>',
    },
    {
      name: 'mathSpan',
      level: 'inline',
      start: (src) => src.indexOf('$'),
      tokenizer(src) {
        const opener = /^\$+/.exec(src)?.[0];
        if (!opener) return;
        const runs = /\$+/g;
        runs.lastIndex = opener.length;
        for (let close; (close = runs.exec(src));) {
          if (close[0] === opener) {
            return { type: 'mathSpan', raw: src.slice(0, runs.lastIndex) };
          }
        }
        // Consume the whole run so Marked cannot retry a shorter delimiter.
        return { type: 'text', raw: opener, text: opener };
      },
      renderer: () => '<code></code>',
    },
  ],
});

function collectCitationMarkers(markdown: string) {
  // Scan rendered text so Markdown escapes and HTML blocks work alike.
  // Keep the fragment detached and skip entire code and link subtrees.
  const html = copyMarkdown.parse(preprocessLaTeX(markdown), { async: false });
  const fragment = DOMPurify.sanitize(html, { RETURN_DOM_FRAGMENT: true });
  const excluded = 'a, code, pre, style, template, textarea';
  const walker = document.createTreeWalker(
    fragment,
    NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT,
    (node) => {
      if (node.nodeType === Node.TEXT_NODE) return NodeFilter.FILTER_ACCEPT;
      return (node as Element).matches(excluded)
        ? NodeFilter.FILTER_REJECT
        : NodeFilter.FILTER_SKIP;
    },
  );
  const markers = new Set<string>();
  while (walker.nextNode()) {
    const text = walker.currentNode.nodeValue ?? '';
    for (const marker of text.match(citationMarkerReg) ?? []) {
      markers.add(marker);
    }
  }
  return markers;
}

export function getAgentCopyText(
  content: string = '',
  reference?: IReference | IReferenceObject,
) {
  const answer = stripThinkBlocks(content);
  const text = answer.trim();
  if (!reference?.doc_aggs || !reference.chunks) return text;

  // Normalize markers only for lookup. Leading spaces can start a code block.
  const markdown = replaceTextByOldReg(answer);
  // The opening bracket may be an HTML character reference such as &#91;.
  if (!markdown.includes('[') && !markdown.includes('&')) return text;
  const markers = collectCitationMarkers(markdown);
  if (!markers.size) return text;

  const chunks = Object.values(reference.chunks);
  const urls = new Map(
    Object.values(reference.doc_aggs).map((doc) => [doc?.doc_id, doc?.url]),
  );
  const links: string[] = [];
  for (const marker of markers) {
    const chunk = resolveCitationChunk(chunks, parseCitationIndex(marker));
    if (!chunk) continue;
    const source = urls.get(chunk.document_id ?? chunk.doc_id);
    if (typeof source !== 'string') continue;
    const url = source.trim();
    if (!/^https?:\/\/[^\s<>]+$/i.test(url)) continue;
    try {
      const { username, password } = new URL(url);
      if (!username && !password) links.push(`- ${marker} <${url}>`);
    } catch {
      // A malformed source must not prevent copying the answer.
    }
  }
  return links.length ? `${text}\n\n${links.join('\n')}` : text;
}
