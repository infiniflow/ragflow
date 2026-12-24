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

import type { AgenticRagOverride } from '@/interfaces/database/chat';

/**
 * Maps the form's agentic_rag value to the PUT payload. The backend treats
 * `agentic_rag: null` as "reset to the shipped template", so blank content and
 * content identical to the server default both collapse to null — this keeps
 * chats on the shipped default following server-side template updates instead
 * of freezing a redundant copy. A stored tools override is preserved on every
 * path: the full-replace PUT must not silently drop it.
 */
export function resolveAgenticRagSubmitValue(
  value: AgenticRagOverride | null | undefined,
  defaultContent: string | undefined,
): AgenticRagOverride | null {
  const content = value?.content;
  const tools = value?.tools?.length ? value.tools : undefined;

  if (!content?.trim()) {
    return tools ? { tools } : null;
  }
  if (defaultContent !== undefined && content === defaultContent) {
    return tools ? { tools } : null;
  }
  return tools ? { content, tools } : { content };
}
