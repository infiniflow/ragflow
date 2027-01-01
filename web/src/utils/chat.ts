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
// Prefer clientKey when present so optimistic→server ID updates keep the
// virtualizer key and DOM element stable across the first SSE frame.
export const buildMessageUuidWithRole = (
  message: Partial<Message | IMessage>,
) => {
  const key =
    'clientKey' in message && message.clientKey
      ? message.clientKey
      : message.id;
  return `${message.role}_${key}`;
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

// A fenced code block, closed or still streaming, optionally in a list or quote.
const FENCED_CODE_RE =
  /^[ \t]*(?:(?:>|[-*+][ \t]|\d+[.)][ \t])[ \t]*)*(?<fence>`{3,}(?!`)(?!.*`)|~{3,})[\s\S]*?(?:^[ \t>]*\k<fence>[`~]*[ \t]*$|$(?![\s\S]))/;

// An inline code span. It ends at a blank line or where a new block starts.
const INLINE_CODE_RE =
  /(?<!`)(?<!(?<!\\)(?:\\\\)*\\)(?<ticks>`+)(?!`)(?:(?!\n[ \t]*(?:\n|#{1,6}[ \t]|[-*+][ \t]|\d+[.)][ \t]|[>|]|`{3}|~{3}))[\s\S])+?(?<!`)\k<ticks>(?!`)/;

const CODE_MARKER_RE = /\u27E8CODE(\d+)\u27E9/g;

// Markers that are already in the text are masked too, so they come back as is.
const CODE_RE = new RegExp(
  `${FENCED_CODE_RE.source}|${INLINE_CODE_RE.source}|${CODE_MARKER_RE.source}`,
  'gm',
);

const convertMathDelimiters = (content: string) => {
  const normalizedContent = content
    .replace(/\\\\\[/g, '\\[')
    .replace(/\\\\\(/g, '\\(')
    .replace(/\\\\\]/g, '\\]')
    .replace(/\\\\\)/g, '\\)');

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

export const preprocessLaTeX = (content: string) => {
  const decodedContent = content
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&amp;/g, '&');

  // Convert around the code, so that an equation can still contain backticks.
  const codes: string[] = [];
  const maskedContent = decodedContent.replace(
    CODE_RE,
    (code) => `\u27E8CODE${codes.push(code) - 1}\u27E9`,
  );

  return convertMathDelimiters(maskedContent).replace(
    CODE_MARKER_RE,
    (_, index) => codes[index],
  );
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
export function removeThinkSection(text: string = '') {
  return text
    .replace(/<think>[\s\S]*?<\/think>/g, '')
    .replace(/<think>[\s\S]*$/, '')
    .trim();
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
// Brackets of a Markdown autolink (<https://...>); restored as raw < and >.
const AUTOLINK_LT_MARKER = '\u27E8AL\u27E9';
const AUTOLINK_GT_MARKER = '\u27E8AG\u27E9';

// Tags an answer may contain on purpose: the wrappers of the chat pipeline,
// the HTML the assistant renderers allow (see markdown-rehype-plugins.ts),
// and the rest of DOMPurify's default allowed HTML elements. DOMPurify keeps
// those elements, so escaping them here would show the tags as literal text
// instead of the output they had before this helper started filtering tags.
const RenderedTagNames = new Set(
  (
    'think retrieving section details summary ' +
    'a abbr b bdi bdo blockquote br caption cite code col colgroup dd del dfn ' +
    'div dl dt em figcaption figure h1 h2 h3 h4 h5 h6 hr i img input ins kbd ' +
    'li mark ol p picture pre q rp rt ruby s samp small source span strike ' +
    'strong sub sup table tbody td tfoot th thead time tr tt u ul var wbr ' +
    'acronym address area article aside audio big blink body button canvas ' +
    'center content data datalist decorator dialog dir element fieldset font ' +
    'footer form head header hgroup html label legend main map marquee menu ' +
    'menuitem meter nav nobr optgroup option output progress search select ' +
    'shadow slot spacer style template textarea track video'
  ).split(' '),
);

// One-letter names are just as likely variables (`a<b && c>d`), so they only
// count as tags when an opening and a closing tag pair up.
const PairedTagNames = new Set(['a', 'b', 'i', 'q', 's', 'u']);

// A comment, an autolink, or a tag-shaped run: `<name` or `</name`, then
// attributes whose quoted values may hold anything, and no `<` outside quotes.
const MarkupPattern =
  /<!--[\s\S]*?-->|<(https?:\/\/[^\s<>]+)>|<(\/?)([a-zA-Z][a-zA-Z0-9]*)(?=[\s/>])(?:[^<>"']|"[^"]*"|'[^']*')*>/g;

/**
 * Escape the < and > that are text, so that DOMPurify won't parse them as
 * markup and drop the text after them.
 * Rendered tags (see RenderedTagNames) and comments are left intact for
 * DOMPurify to handle. A < is escaped when an HTML or Markdown parser could
 * read it as the start of markup (it is followed by a letter, /, ! or ?); any
 * other < is left as is, so `$a < b$` still reaches KaTeX. A > is escaped at
 * the start of a line, where Markdown would read it as a blockquote.
 */
export function escapeUnmatchedAngleBrackets(content: string): string {
  if (!content) return content;

  const matches = Array.from(content.matchAll(MarkupPattern));
  const kept: (string | undefined)[] = matches.map(([markup, url, , name]) => {
    if (url) return AUTOLINK_LT_MARKER + url + AUTOLINK_GT_MARKER;
    if (name === undefined) return markup;
    return RenderedTagNames.has(name.toLowerCase()) ? markup : undefined;
  });

  const openTags = new Map<string, number[]>();
  matches.forEach(([, , closing, name], i) => {
    const lowerName = name?.toLowerCase();
    if (!lowerName || !PairedTagNames.has(lowerName)) return;
    const opened = openTags.get(lowerName) ?? [];
    openTags.set(lowerName, opened);
    if (!closing) {
      opened.push(i);
      kept[i] = undefined;
      return;
    }
    const opener = opened.pop();
    if (opener === undefined) {
      kept[i] = undefined;
    } else {
      kept[opener] = matches[opener][0];
    }
  });

  // Carry the current line start across text segments and retained markup.
  // Looking backward from each segment rescans earlier content, which is
  // quadratic when many retained tags split the text.
  let lineStart = 0;
  const noteNewlines = (from: number, to: number) => {
    for (let i = to - 1; i >= from; i--) {
      if (content[i] === '\n') {
        lineStart = i + 1;
        return;
      }
    }
  };
  const escapeText = (start: number, end: number) => {
    let escaped = '';
    for (let i = start; i < end; i++) {
      const ch = content[i];
      if (ch === '\n') {
        escaped += ch;
        lineStart = i + 1;
        continue;
      }
      if (ch === '<' && /[a-zA-Z/!?]/.test(content[i + 1] ?? '')) {
        escaped += LT_MARKER;
        continue;
      }
      if (ch === '>' && /^[ \t]*$/.test(content.slice(lineStart, i))) {
        escaped += GT_MARKER;
        continue;
      }
      escaped += ch;
    }
    return escaped;
  };

  let result = '';
  let lastIndex = 0;
  matches.forEach((match, i) => {
    const markup = kept[i];
    if (markup === undefined) return;
    result += escapeText(lastIndex, match.index) + markup;
    const markupEnd = match.index + match[0].length;
    noteNewlines(match.index, markupEnd);
    lastIndex = markupEnd;
  });
  return result + escapeText(lastIndex, content.length);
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
    .replace(new RegExp(GT_MARKER, 'g'), '&gt;')
    .replace(new RegExp(AUTOLINK_LT_MARKER, 'g'), '<')
    .replace(new RegExp(AUTOLINK_GT_MARKER, 'g'), '>');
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
  // Repetition penalty is opt-in: many providers reject the parameter.
  return (
    field !== ChatVariableEnabledField.MaxTokensEnabled &&
    field !== ChatVariableEnabledField.RepetitionPenaltyEnabled
  );
}

const ShowImageFields = ['image', 'table'];

export function showImage(filed?: string) {
  return ShowImageFields.some((x) => x === filed);
}

export function setChatVariableEnabledFieldValuePage() {
  // Picking a preset must not change the opt-in repetition penalty switch.
  const variableCheckBoxFieldMap = Object.values(ChatVariableEnabledField)
    .filter((x) => x !== ChatVariableEnabledField.RepetitionPenaltyEnabled)
    .reduce<Record<string, boolean>>((pre, cur) => {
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
