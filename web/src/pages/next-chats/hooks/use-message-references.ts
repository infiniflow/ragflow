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

import { IMessage, IReference } from '@/interfaces/database/chat';
import { useMemo } from 'react';
import { EmptyReference } from '../utils';

// Key by object because a question and its answer share the same message id.
export function useMessageReferences(messages: IMessage[] | undefined) {
  return useMemo(() => {
    const resolved = new Map<IMessage, IReference>();
    (messages ?? []).forEach((message) => {
      resolved.set(message, message.reference ?? EmptyReference);
    });
    return resolved;
  }, [messages]);
}
