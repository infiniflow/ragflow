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
 * Public API for the markdown pipeline.
 */

import { CORE_TRANSFORMERS } from './markdown-transformers';

import type { LexicalTransformer } from './enhanced-markdown-export';

export { $convertFromEnhancedMarkdownString } from './enhanced-markdown-import';
export type { EnhancedImportOptions } from './enhanced-markdown-import';

export {
  $convertNodeToEnhancedMarkdownString,
  $convertToEnhancedMarkdownString,
} from './enhanced-markdown-export';
export type {
  EnhancedExportOptions,
  LexicalTransformer,
} from './enhanced-markdown-export';

export {
  BOLD_ITALIC_STAR,
  BOLD_ITALIC_UNDERSCORE,
  BOLD_STAR,
  BOLD_UNDERSCORE,
  CHECK_LIST,
  CODE,
  CORE_TRANSFORMERS,
  ELEMENT_TRANSFORMERS,
  getListConfig,
  getMarkdownConfig,
  HEADING,
  HIGHLIGHT,
  INLINE_CODE,
  ITALIC_STAR,
  ITALIC_UNDERSCORE,
  LINK,
  MERMAID_TRANSFORMER,
  MULTILINE_ELEMENT_TRANSFORMERS,
  ORDERED_LIST,
  QUOTE,
  setListConfig,
  setMarkdownConfig,
  STRIKETHROUGH,
  TABLE_TRANSFORMER,
  TEXT_FORMAT_TRANSFORMERS,
  TEXT_MATCH_TRANSFORMERS,
  UNORDERED_LIST,
} from './markdown-transformers';
export type { ListConfig, MarkdownConfig } from './markdown-transformers';

// Re-export types from @lexical/markdown
export type {
  ElementTransformer,
  MultilineElementTransformer,
  TextFormatTransformer,
  TextMatchTransformer,
  Transformer,
} from '@lexical/markdown';

export {
  $createHorizontalRuleNode,
  $isHorizontalRuleNode,
  HorizontalRuleNode,
} from './horizontal-rule-node';
export type { SerializedHorizontalRuleNode } from './horizontal-rule-node';

/**
 * Returns the core set of transformers used for markdown import/export.
 * This function is used by plugins (e.g., TableTransformer) that need to
 * perform markdown conversion inside their own logic.
 */
export function getEditorTransformers(): LexicalTransformer[] {
  return CORE_TRANSFORMERS as LexicalTransformer[];
}
