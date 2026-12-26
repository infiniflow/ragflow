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
import { EXIT, SKIP, visitParents } from 'unist-util-visit-parents';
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

// A streaming reply can stop in a fenced block. Only a top-level fence
// can absorb an unindented list following a blank line.
function closingFence(text: string, tree: MarkdownTree) {
  const last = tree.children.at(-1);
  if (last?.type !== 'code' && last?.type !== 'math') return '';
  const start = last.position?.start.offset;
  if (start === undefined) return '';
  const block = text.slice(start);
  const opener = /^(`{3,}|~{3,}|\${2,})/.exec(block)?.[1];
  if (!opener) return ''; // Indented code.
  const end = /[\r\n] {0,3}(`+|~+|\$+)[ \t]*$/.exec(block)?.[1];
  return end?.startsWith(opener) ? '' : '\n' + opener;
}

// Raw HTML can swallow the list even inside a wrapper. Check the actual
// Markdown output without synthesizing closing tags for untrusted HTML.
function rendersSourceList(markdown: string, offset: number) {
  const tree = copyMarkdown.runSync(copyMarkdown.parse(markdown));
  let found = false;
  visitParents(tree, 'element', (node) => {
    if (node.tagName === 'code' || node.tagName === 'pre') return SKIP;
    if (node.tagName === 'li' && node.position?.start.offset === offset) {
      found = true;
      return EXIT;
    }
  });
  return found;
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

  // Fence offsets must refer to the original text, before marker and
  // LaTeX normalization. Reuse the parsed tree whenever possible.
  const fence = /^ {0,3}(?:`{3}|~{3}|\${2})/m.test(text)
    ? closingFence(
        text,
        normalized === text ? parsed : copyMarkdown.parse(text),
      )
    : '';
  const sources = links.join('\n');
  const prefix = `${text}${fence}\n\n`;
  const result = prefix + sources;
  return text.includes('<') && !rendersSourceList(result, prefix.length)
    ? `${sources}\n\n${text}`
    : result;
}
