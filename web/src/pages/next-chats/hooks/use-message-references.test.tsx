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

import { MessageType } from '@/constants/chat';
import type { IMessage, IReference } from '@/interfaces/database/chat';
import { renderHook } from '@testing-library/react';
import { EmptyReference } from '../utils';
import { useMessageReferences } from './use-message-references';

it('resolves each answer reference independently of shared ids or answer order', () => {
  const reference: IReference = { chunks: [], doc_aggs: [], total: 1 };
  const messages: IMessage[] = [
    { id: 'turn', role: MessageType.User, content: 'question' },
    { id: 'turn', role: MessageType.Assistant, content: 'answer', reference },
    { id: 'next', role: MessageType.Assistant, content: '' },
  ];
  const { result, rerender } = renderHook(() => useMessageReferences(messages));

  expect(result.current.get(messages[0])).toBe(EmptyReference);
  expect(result.current.get(messages[1])).toBe(reference);
  expect(result.current.get(messages[2])).toBe(EmptyReference);
  const resolved = result.current;
  rerender();
  expect(result.current).toBe(resolved);
});

it('handles missing history', () => {
  const { result } = renderHook(() => useMessageReferences(undefined));
  expect(result.current.size).toBe(0);
});
