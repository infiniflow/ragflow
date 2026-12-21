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

import remarkBreaks from 'remark-breaks';
import remarkGfm from 'remark-gfm';
import remarkMath from 'remark-math';
import type { Root } from 'mdast';
import type { PluggableList, Plugin } from 'unified';
import { visit } from 'unist-util-visit';

const currencyNote = /^[ \t]*\(([\p{L}\p{M}\p{N} \t.,%'’]+)\)/u;
const currencyNoteProse =
  /\p{Script=Han}|\p{L}{2}[. \t]+\p{L}{2}|\b(?:discount|excl|gross|incl|net|tax|vat)\b/iu;
const currencyPeriod =
  /^[ \t]*\/[ \t]*(?:annum|year|yr|month|mo|week|wk|day|hour|hr)(?=$|[\s,.;:!?，。；：、（])/i;

export const remarkCurrencyAmounts: Plugin<[], Root> = () => (tree, file) => {
  const source = String(file);
  visit(tree, 'inlineMath', (node, index, parent) => {
    const start = node.position?.start.offset;
    const end = node.position?.end.offset;
    if (start == null || end == null || index === undefined || !parent) return;

    // Only single-dollar pairs whose two delimiters start numeric amounts.
    const literal = source.slice(start, end);
    const amount = /^\$\d+(?:[.,]\d+)*/.exec(literal)?.[0];
    if (
      !amount ||
      literal.endsWith('$$') ||
      !/^\d/.test(source.slice(end, end + 1))
    ) {
      return;
    }
    const tail = node.value.slice(amount.length - 1);
    const magnitude = /^(?:[bm]n|mm|[kmbt])/i.exec(tail);
    const suffix = magnitude ? tail.slice(magnitude[0].length) : tail;
    const note = currencyNote.exec(suffix)?.[1] ?? '';
    // A unit, prose separator, or range delimiter distinguishes a pair of
    // amounts from arithmetic such as $2+2$ or a numeric formula like $100$.
    if (
      (magnitude &&
        /^[ \t]*[-–—~～/][ \t]*$|^[ \t]*[.,;:!?，。；：、（]|^\s+\p{L}/u.test(
          suffix,
        )) ||
      currencyNoteProse.test(note) ||
      currencyPeriod.test(suffix) ||
      /^[ \t]*[\p{Script=Han}，、：；（,;:%!?]/u.test(tail) ||
      /^\s+\p{L}{2}/u.test(tail) ||
      /^[ \t]+$|^[ \t]*[-–—~～/][ \t]*$/.test(tail)
    ) {
      parent.children[index] = { type: 'text', value: '$' + node.value + '$' };
    }
  });
};

/**
 * GFM + line breaks only (no TeX). For surfaces that do not wire rehype-katex
 * (e.g. uploaded document preview).
 */
export const MarkdownRemarkPluginsLite: PluggableList = [
  [remarkGfm, { singleTilde: false }],
  remarkBreaks,
];

/**
 * Shared Markdown pipeline for assistant-style content:
 * - remark-gfm: GFM tables, task lists, strikethrough, autolinks, etc.
 * - remark-math: TeX ($...$ / $$...$$); pair with rehype-katex on render.
 * - remark-breaks: treat single newlines as hard breaks (common in LLM chat).
 */
export const MarkdownRemarkPlugins: PluggableList = [
  [remarkGfm, { singleTilde: false }],
  remarkMath,
  remarkCurrencyAmounts,
  remarkBreaks,
];
