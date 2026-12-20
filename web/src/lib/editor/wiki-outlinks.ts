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

import { parseWikiLinkHref } from '@/utils/wiki-link-util';
import { LinkNode } from '@lexical/link';
import { $nodesOfType, createEditor } from 'lexical';
import {
  $convertFromEnhancedMarkdownString,
  CORE_TRANSFORMERS,
} from './markdown';
import nodes from './nodes';

// Read the saved Markdown, including edits made in source mode. Use the same
// transformers as the editor so examples inside code blocks stay examples.
export function collectWikiOutlinks(
  markdown: string,
  previous: readonly string[],
) {
  const links = new Set<string>();
  const editor = createEditor({
    nodes,
    onError(error) {
      throw error;
    },
  });
  editor.update(
    () => {
      $convertFromEnhancedMarkdownString(markdown, CORE_TRANSFORMERS);
      for (const node of $nodesOfType(LinkNode)) {
        const page = parseWikiLinkHref(node.getURL(), previous);
        if (page) links.add(page.pageType + '/' + page.slug);
      }
    },
    { discrete: true },
  );
  return [...links];
}
