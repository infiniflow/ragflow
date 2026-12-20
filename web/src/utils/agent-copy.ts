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

import { MarkdownSanitizeSchema } from '@/constants/markdown-rehype-plugins';
import { MarkdownRemarkPlugins } from '@/constants/markdown-remark-plugins';
import type { IReference, IReferenceObject } from '@/interfaces/database/chat';
import rehypeRaw from 'rehype-raw';
import rehypeSanitize from 'rehype-sanitize';
import remarkParse from 'remark-parse';
import remarkRehype from 'remark-rehype';
import { unified } from 'unified';
import { SKIP, visitParents } from 'unist-util-visit-parents';
import { preprocessLaTeX, replaceTextByOldReg, stripThinkBlocks } from './chat';
import {
  citationMarkerReg,
  parseCitationIndex,
  resolveCitationChunk,
} from './citation-utils';

// Use the assistant's Markdown pipeline up to the sanitized tree. Math is
// still represented by code nodes here, before KaTeX typesets it.
const copyMarkdown = unified()
  .use(remarkParse)
  .use(MarkdownRemarkPlugins)
  .use(remarkRehype, { allowDangerousHtml: true })
  .use(rehypeRaw)
  .use(rehypeSanitize, {
    ...MarkdownSanitizeSchema,
    // Discard non-prose subtrees instead of unwrapping them into text.
    strip: [
      ...(MarkdownSanitizeSchema.strip ?? []),
      'style',
      'iframe',
      'title',
      'template',
      'textarea',
    ],
  })
  .freeze();

type MarkdownTree = ReturnType<typeof copyMarkdown.parse>;

// CommonMark HTML block types 1-5 require explicit terminators. Other
// block tags, such as div and details, already stop at the blank line.
function htmlBlockEnd(value: string) {
  const html = value.trimStart();
  const raw = /^<(pre|script|style|textarea)(?=[\t\n\r >]|$)/i.exec(html);
  if (raw) {
    const end = `</${raw[1].toLowerCase()}>`;
    return html.toLowerCase().includes(end) ? '' : '\n' + end;
  }
  if (html.startsWith('<!--')) return html.includes('-->') ? '' : '\n-->';
  if (html.startsWith('<?')) return html.includes('?>') ? '' : '\n?>';
  if (html.startsWith('<![CDATA[')) return html.includes(']]>') ? '' : '\n]]>';
  return /^<![a-z]/i.test(html) && !html.includes('>') ? '\n>' : '';
}

// Only an unfinished top-level block can absorb the unindented source list.
function blockTerminator(text: string, tree: MarkdownTree) {
  const last = tree.children.at(-1);
  if (last?.type === 'html') return htmlBlockEnd(last.value);
  if (last?.type !== 'code' && last?.type !== 'math') return '';
  const start = last.position?.start.offset;
  if (start === undefined) return '';
  const block = text.slice(start);
  const opener = /^(`{3,}|~{3,}|\${2,})/.exec(block)?.[1];
  if (!opener) return ''; // Indented code.
  const end = /[\r\n] {0,3}(`+|~+|\$+)[ \t]*$/.exec(block)?.[1];
  return end?.startsWith(opener) ? '' : '\n' + opener;
}

function collectCitationMarkers(markdown: MarkdownTree) {
  const tree = copyMarkdown.runSync(markdown);
  const markers = new Set<string>();
  visitParents(tree, (node) => {
    if (
      node.type === 'element' &&
      ['a', 'code', 'pre'].includes(node.tagName)
    ) {
      return SKIP;
    }
    if (node.type === 'text') {
      for (const marker of node.value.match(citationMarkerReg) ?? []) {
        markers.add(marker);
      }
    }
  });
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
  const chunks = Object.values(reference.chunks);
  if (!chunks.length) return text;
  const docs = Object.values(reference.doc_aggs);
  if (!docs.some((doc) => doc?.url)) return text;
  const normalized = preprocessLaTeX(markdown);
  const parsed = copyMarkdown.parse(normalized);
  const markers = collectCitationMarkers(parsed);
  if (!markers.size) return text;

  const urls = new Map(docs.map((doc) => [doc?.doc_id, doc?.url]));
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
  if (!links.length) return text;

  // Block offsets must refer to the original text, before marker and
  // LaTeX normalization. Reuse the parsed tree whenever possible.
  const boundary = /^ {0,3}(?:`{3}|~{3}|\${2}|<)/m.test(text)
    ? blockTerminator(
        text,
        normalized === text ? parsed : copyMarkdown.parse(text),
      )
    : '';
  return `${text}${boundary}\n\n${links.join('\n')}`;
}
