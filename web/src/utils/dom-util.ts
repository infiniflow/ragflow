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

import DOMPurify from 'dompurify';

export const scrollToBottom = (element: HTMLElement) => {
  element.scrollTo(0, element.scrollHeight);
};

/** A table chunk: the backend serializes its table as markup, so everything in
 * it is HTML rather than text. The table can share the chunk with surrounding
 * prose, so it is detected anywhere in the string, not only at the start, and
 * both the opening and closing tags must be present. */
export const TableChunkPattern = /<table(?=[\s>])[\s\S]*?<\/table\s*>/i;

/** The only markup a plain-text chunk carries: the <em> retrieval highlight. */
const PlainChunkRenderedTags = new Set(['em']);

/** Tags that can trigger external resource requests in table chunks. */
const ResourceLoadingTags = new Set([
  'img',
  'image',
  'picture',
  'source',
  'audio',
  'video',
  'track',
  'input',
]);

/**
 * Escape every tag-like `<...` whose name `isRendered` rejects, so
 * angle-bracket text (e.g. `<<RF-SPLIT>>`) stays visible instead of being
 * parsed as an element and dropped. This runs on the raw string because an
 * HTML parser lowercases tag names.
 */
const escapeUnrenderedTags = (
  text: string,
  isRendered: (name: string) => boolean,
): string =>
  text.replace(
    /<(\/?)([a-zA-Z][\w-]*)(?=[\s/>])/g,
    (tag, slash: string, name: string) =>
      isRendered(name.toLowerCase()) ? tag : `&lt;${slash}${name}`,
  );

/**
 * Turn chunk text into HTML that is safe for `dangerouslySetInnerHTML`.
 *
 * A table chunk is markup as a whole, so its tags are rendered; resource-loading
 * tags (such as <img> and <image>) are shown as literal text and resource-loading
 * attributes are stripped so external resources are never fetched. Any other
 * chunk is plain text: only the <em> highlight is rendered, and every other
 * tag-like sequence is shown as written. What is kept goes through DOMPurify.
 */
export const sanitizeChunkText = (text: string): string =>
  DOMPurify.sanitize(
    escapeUnrenderedTags(
      text,
      TableChunkPattern.test(text)
        ? (name) => !ResourceLoadingTags.has(name)
        : (name) => PlainChunkRenderedTags.has(name),
    ),
    { FORBID_ATTR: ['background', 'poster', 'src', 'srcset'] },
  );
