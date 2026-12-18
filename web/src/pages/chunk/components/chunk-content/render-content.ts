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

import { sanitizeChunkText } from '@/utils/dom-util';
import katex from 'katex';

const MaxFormulaLength = 4096;
const MaxFormulaCount = 256;
const MaxMathLength = 32768;
const MaxContentLength = 2_000_000;
const OpaqueElements = new Set(['script', 'style', 'textarea', 'title']);
const LiteralElements = new Set(['code', 'pre', 'noscript', ...OpaqueElements]);

type Formula = {
  source: string;
  expression: string;
  display: boolean;
  literal?: boolean;
};
type HtmlToken = {
  end: number;
  name: string;
  closing: boolean;
};

// A small lexical boundary reader, not an HTML sanitizer. Quoted attributes and
// comments stay opaque. DOMPurify is the only authority for untrusted HTML.
function htmlToken(source: string, start: number): HtmlToken | undefined {
  if (source[start] !== '<') return;
  if (source.startsWith('<!--', start)) {
    const end = source.indexOf('-->', start + 4);
    return {
      end: end < 0 ? source.length : end + 3,
      name: '',
      closing: false,
    };
  }
  const head = /^<\/?([a-z][a-z0-9:-]*)(?=[\s/>])/i.exec(source.slice(start));
  if (!head) return;
  let quote = '';
  for (let i = start + head[0].length; i < source.length; i++) {
    if (i - start > 8192) throw new Error('HTML token limit');
    const ch = source[i];
    if (quote) {
      if (ch === quote) quote = '';
    } else if (ch === '"' || ch === "'") {
      quote = ch;
    } else if (ch === '>') {
      return {
        end: i + 1,
        name: head[1].toLowerCase(),
        closing: source[start + 1] === '/',
      };
    }
  }
}

function escaped(source: string, index: number) {
  let count = 0;
  while (index > 0 && source[--index] === '\\') count++;
  return count % 2 === 1;
}

function decodeMathEntities(expression: string) {
  // Decode individual entities once, never HTML or the complete source string.
  const decoder = document.createElement('textarea');
  return expression.replace(
    /&(?:#[xX][\da-fA-F]+|#\d+|[a-zA-Z]+);/g,
    (entity) => {
      decoder.innerHTML = entity;
      return decoder.value;
    },
  );
}

export function renderChunkContent(source: string, failureLabel: string) {
  if (source.length > MaxContentLength) throw new Error('Content limit');
  // Input cannot manufacture these markers, even by encoding their characters.
  // Only exact text-node matches from this invocation are replaced below.
  let prefix: string;
  do {
    const nonce = crypto.getRandomValues(new Uint32Array(4));
    prefix = `RAGMATH${Array.from(nonce, (n) => n.toString(16).padStart(8, '0')).join('')}Z`;
  } while (source.includes(prefix));
  const formulas: Formula[] = [];
  const literalStack: string[] = [];
  let protectedHtml = '';
  let failures = 0;
  let totalMathLength = 0;
  let precedingBackslashes = 0;

  for (let i = 0; i < source.length;) {
    const literal = literalStack.at(-1);
    if (literal && OpaqueElements.has(literal)) {
      // Raw-text/RCDATA bodies contain text, not nested tags or comments.
      // Only their own closing tag can end this literal scope.
      const closing = new RegExp(`</${literal}(?=[\\s/>])`, 'ig');
      closing.lastIndex = i;
      const match = closing.exec(source);
      if (!match) {
        protectedHtml += source.slice(i);
        break;
      }
      protectedHtml += source.slice(i, match.index);
      i = match.index;
    }
    const tag = htmlToken(source, i);
    if (tag) {
      protectedHtml += source.slice(i, tag.end);
      if (LiteralElements.has(tag.name)) {
        if (tag.closing) {
          if (literalStack.at(-1) === tag.name) literalStack.pop();
        } else {
          // HTML ignores a self-closing slash on these non-void elements.
          literalStack.push(tag.name);
        }
      }
      i = tag.end;
      precedingBackslashes = 0;
      continue;
    }
    const opener =
      !literalStack.length && precedingBackslashes % 2 === 0
        ? ['$$', '\\(', '\\[', '$'].find((d) => source.startsWith(d, i))
        : undefined;
    if (!opener) {
      precedingBackslashes = source[i] === '\\' ? precedingBackslashes + 1 : 0;
      protectedHtml += source[i++];
      continue;
    }
    const closer = opener === '\\(' ? '\\)' : opener === '\\[' ? '\\]' : opener;
    let end = i + opener.length;
    while (end < source.length) {
      if (end - i > MaxFormulaLength + opener.length)
        throw new Error('Math scan limit');
      if (source.startsWith(closer, end) && !escaped(source, end)) break;
      if (htmlToken(source, end)) {
        // A tag-shaped comparison is indistinguishable from real structure at
        // this boundary. Do not parse, discard, or join either interpretation.
        // Return the complete escaped source with a visible failure status.
        const original = document.createElement('div');
        original.textContent = source;
        return { html: original.innerHTML, failures: 1 };
      }
      if (opener === '$' && source[end] === '\n') break;
      end++;
    }
    const closed = source.startsWith(closer, end) && !escaped(source, end);
    if (!closed) {
      // A solitary currency prefix is ordinary text; explicit math is reported.
      const currency =
        opener === '$' && /^\d[\d.,]*(?:\s|$)/.test(source.slice(i + 1, end));
      // Do not rescan nested openers in a failed segment (quadratic work).
      const original = source.slice(i, end);
      const index = formulas.length;
      formulas.push({
        source: original,
        expression: '',
        display: false,
        literal: currency,
      });
      protectedHtml += `${prefix}${index}END`;
      i = end;
      precedingBackslashes = 0;
      continue;
    }
    const expression = source.slice(i + opener.length, end);
    const original = source.slice(i, end + closer.length);
    // Single dollars with whitespace at an edge, or only a numeric amount, are
    // ambiguous currency/prose. Keep them literally; never join later dollars.
    const ambiguous =
      opener === '$' &&
      (/^\s|\s$/.test(expression) ||
        /^\d[\d.,\s]*$/.test(expression) ||
        (/^\d[\d.,]*\s*[-–—]\s*$/.test(expression) &&
          /^\d/.test(source.slice(end + closer.length))));
    if (ambiguous) {
      // Even an incomplete tag-shaped '<y' can be consumed by HTML parsing.
      // Literal candidates need the same protection as renderable math.
      const index = formulas.length;
      formulas.push({
        source: original,
        expression: '',
        display: false,
        literal: true,
      });
      protectedHtml += `${prefix}${index}END`;
    } else {
      const index = formulas.length;
      formulas.push({
        source: original,
        expression,
        display: opener === '$$' || opener === '\\[',
      });
      protectedHtml += `${prefix}${index}END`;
    }
    i = end + closer.length;
    precedingBackslashes = 0;
  }

  const root = document.createElement('div');
  // Preserve main's plain-text tag escaping and table-chunk policy. Math was
  // protected first so HTML parsing cannot consume its comparison signs.
  root.innerHTML = sanitizeChunkText(protectedHtml);
  // Keep the existing image-as-text policy, and do not allow other content to
  // fetch resources, apply styles, or open executable/remote nested documents.
  root
    .querySelectorAll(
      'style,link,iframe,object,embed,video,audio,source,svg,math',
    )
    .forEach((el) => el.remove());
  root.querySelectorAll('*').forEach((el) => {
    el.removeAttribute('style');
    el.removeAttribute('background');
    el.removeAttribute('src');
    el.removeAttribute('srcset');
    el.removeAttribute('poster');
  });
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  const textNodes: Text[] = [];
  while (walker.nextNode()) textNodes.push(walker.currentNode as Text);
  const marker = new RegExp(`${prefix}(\\d+)END`, 'g');
  for (const textNode of textNodes) {
    const value = textNode.data;
    let cursor = 0;
    const fragment = document.createDocumentFragment();
    for (const match of value.matchAll(marker)) {
      const formula = formulas[Number(match[1])];
      if (!formula) continue;
      fragment.append(
        document.createTextNode(value.slice(cursor, match.index)),
      );
      const element = document.createElement('span');
      if (
        formula.literal ||
        textNode.parentElement?.closest(Array.from(LiteralElements).join(','))
      ) {
        element.textContent = formula.source;
        fragment.append(element);
        cursor = match.index! + match[0].length;
        continue;
      }
      try {
        totalMathLength += formula.expression.length;
        if (
          !formula.expression ||
          Number(match[1]) >= MaxFormulaCount ||
          formula.expression.length > MaxFormulaLength ||
          totalMathLength > MaxMathLength
        )
          throw new Error('Math limit');
        const expression = decodeMathEntities(formula.expression);
        if (/\\(?:href|url|includegraphics|html\w*)\b/.test(expression))
          throw new Error('Untrusted command');
        // A new macro dictionary per expression prevents cross-formula state.
        katex.render(expression, element, {
          displayMode: formula.display,
          trust: false,
          throwOnError: true,
          strict: 'error',
          maxExpand: 1000,
          maxSize: 10,
          macros: {},
        });
        element.dataset.chunkMath = formula.display ? 'display' : 'inline';
      } catch {
        failures++;
        element.textContent = formula.source;
        element.dataset.chunkMath = 'failed';
        element.title = failureLabel;
      }
      fragment.append(element);
      cursor = match.index! + match[0].length;
    }
    if (cursor) {
      fragment.append(document.createTextNode(value.slice(cursor)));
      textNode.replaceWith(fragment);
    }
  }
  return { html: root.innerHTML, failures };
}
