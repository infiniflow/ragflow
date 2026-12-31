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
 * Editor module public API.
 */

export { default as theme } from './editor-theme';
export { default as LexicalEditor } from './lexical-editor';
export { default as nodes } from './nodes';
export { default as RawMarkdownEditor } from './raw-markdown-editor';

export {
  $convertFromEnhancedMarkdownString,
  $convertToEnhancedMarkdownString,
  CORE_TRANSFORMERS,
} from './markdown';

export {
  $createMermaidNode,
  $isMermaidNode,
  MermaidNode,
} from './mermaid-node';
export type { MermaidPayload } from './mermaid-node';

export { MERMAID_TRANSFORMER } from './mermaid-transformer';
