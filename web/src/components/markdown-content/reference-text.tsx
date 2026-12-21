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

import { createContext, memo, useContext, type ReactNode } from 'react';
import Markdown from 'react-markdown';

export const MarkdownReferenceRenderer = createContext<
  (text: string) => ReactNode
>((text) => text);

export const MarkdownReferenceText = ({ children }: { children: string }) =>
  useContext(MarkdownReferenceRenderer)(children);

export const MemoMarkdown = memo(Markdown);

/** Radix mounts this child when the citation preview actually opens. */
export function MarkdownReferencePreview({
  render,
}: {
  render: () => ReactNode;
}) {
  return render();
}
