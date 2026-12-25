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

/**
 * MermaidTransformer - handles ```mermaid code blocks.
 * Ported from Nimbalyst. Creates MermaidNode instead of CodeNode.
 */

/* oxlint-disable no-console */

import type { MultilineElementTransformer } from '@lexical/markdown';
import {
  $createMermaidNode,
  $isMermaidNode,
  MermaidNode,
} from './mermaid-node';

const MERMAID_START_REGEX = /^[ \t]*```mermaid/;
const MERMAID_END_REGEX = /[ \t]*```$/;

export const MERMAID_TRANSFORMER: MultilineElementTransformer = {
  dependencies: [MermaidNode],
  export: (node) => {
    if (!$isMermaidNode(node)) return null;
    return '```mermaid\n' + node.getContent() + '\n```';
  },
  regExpStart: MERMAID_START_REGEX,
  regExpEnd: { optional: true, regExp: MERMAID_END_REGEX },
  replace: (rootNode, _children, _startMatch, _endMatch, linesInBetween) => {
    const content = linesInBetween ? linesInBetween.join('\n').trim() : '';
    console.log(
      '[MermaidTransformer] Creating MermaidNode, content length:',
      content.length,
      'lines:',
      linesInBetween?.length,
    );
    const mermaidNode = $createMermaidNode({ content });
    rootNode.append(mermaidNode);
  },
  type: 'multiline-element',
};
