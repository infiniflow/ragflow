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

import {
  IEventList,
  INodeEvent,
  MessageEventType,
} from '@/hooks/use-send-message';
import { get, isEmpty } from 'lodash';
import { useCallback, useMemo, useState } from 'react';
import { MessageWaitSuffix } from '../constant/chat';

export const ExcludeTypes = [
  MessageEventType.Message,
  MessageEventType.MessageEnd,
];

const resolveMessageId = (messageId: string) =>
  messageId?.replace(new RegExp(`${MessageWaitSuffix}$`), '');

export function useCacheChatLog() {
  const [messageIdPool, setMessageIdPool] = useState<
    Record<string, IEventList>
  >({});

  const [latestTaskId, setLatestTaskId] = useState('');

  const [currentMessageId, setCurrentMessageId] = useState('');

  const filterEventListByMessageId = useCallback(
    (messageId: string) => {
      const resolvedId = resolveMessageId(messageId);
      return messageIdPool[resolvedId]?.filter(
        (x) => x.message_id === resolvedId,
      );
    },
    [messageIdPool],
  );

  const filterEventListByEventType = useCallback(
    (eventType: string) => {
      const resolvedId = resolveMessageId(currentMessageId);
      return messageIdPool[resolvedId]?.filter((x) => x.event === eventType);
    },
    [messageIdPool, currentMessageId],
  );

  const clearEventList = useCallback(() => {
    setMessageIdPool({});
  }, []);

  const addEventList = useCallback((events: IEventList, message_id: string) => {
    if (!isEmpty(events)) {
      const taskId = get(events, '0.task_id');
      setLatestTaskId(taskId);

      setMessageIdPool((prev) => {
        const list = [...(prev[message_id] ?? [])];

        events.forEach((event) => {
          if (!list.some((y) => y === event)) {
            list.push(event);
          }
        });

        return { ...prev, [message_id]: list };
      });
    }
  }, []);

  const currentEventListWithoutMessage = useMemo(() => {
    const resolvedId = resolveMessageId(currentMessageId);
    const list = messageIdPool[resolvedId]?.filter(
      (x) =>
        x.message_id === resolvedId && ExcludeTypes.every((y) => y !== x.event),
    );
    return list as INodeEvent[];
  }, [currentMessageId, messageIdPool]);

  const currentEventListWithoutMessageById = useCallback(
    (messageId: string) => {
      const resolvedId = resolveMessageId(messageId);
      const list = messageIdPool[resolvedId]?.filter(
        (x) =>
          x.message_id === resolvedId &&
          ExcludeTypes.every((y) => y !== x.event),
      );
      return list as INodeEvent[];
    },
    [messageIdPool],
  );

  return {
    currentEventListWithoutMessage,
    currentEventListWithoutMessageById,
    clearEventList,
    addEventList,
    filterEventListByEventType,
    filterEventListByMessageId,
    setCurrentMessageId,
    currentMessageId,
    latestTaskId,
  };
}
