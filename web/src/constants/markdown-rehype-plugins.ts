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

import { defaultSchema } from 'hast-util-sanitize';
import rehypeKatex from 'rehype-katex';
import rehypeSanitize from 'rehype-sanitize';
import type { PluggableList } from 'unified';

/**
 * Allow-list for assistant-rendered markdown.
 *
 * The renderers run `rehype-raw`, so raw HTML inside a message becomes real
 * nodes. Sanitizing the markdown *string* before that cannot hold:
 * `preprocessLaTeX()` decodes `&lt;`/`&gt;`/`&amp;` back into markup afterwards,
 * so an entity-encoded payload is inert while the allow-list inspects it and
 * live again by the time rehype-raw parses it. Sanitizing the tree closes that
 * gap, and it leaves text nodes alone -- which a string-level pass cannot do,
 * because escaping `<` breaks `$a < b$` for KaTeX and drops `Array<number>`
 * inside code fences.
 */
export const MarkdownSanitizeSchema = {
  ...defaultSchema,
  tagNames: [
    ...(defaultSchema.tagNames ?? []),
    // wrappers injected by replaceThinkToSection / replaceRetrievingToSection
    'think',
    'retrieving',
    'section',
    'details',
    'summary',
  ],
  attributes: {
    ...defaultSchema.attributes,
    '*': [...(defaultSchema.attributes?.['*'] ?? []), 'className'],
  },
  protocols: {
    ...defaultSchema.protocols,
    // Assistant answers legitimately embed inline images as `data:` URLs
    // (base64 charts, screenshots). `img` is the only src-bearing tag left in
    // the allow-list -- script/iframe/object/embed are not in `tagNames` -- and
    // a `data:` payload loaded through <img> cannot execute script, so this
    // re-enables inline images without re-opening a script sink.
    src: [...(defaultSchema.protocols?.src ?? []), 'data'],
  },
};

/**
 * Apply the allow-list to the parsed tree. Keep this after `rehype-raw` and
 * before `rehype-katex`: KaTeX emits markup the allow-list does not cover.
 */
export const RehypeSanitizeAssistantMarkdown: PluggableList[number] = [
  rehypeSanitize,
  MarkdownSanitizeSchema,
];

// rehype-katex handles parse errors internally with a non-throwing fallback.
export const RehypeKatex: PluggableList[number] = [
  rehypeKatex,
  { strict: 'ignore' },
];
