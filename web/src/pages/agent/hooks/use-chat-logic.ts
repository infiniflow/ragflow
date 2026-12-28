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
import { IMessage, Message } from '@/interfaces/database/chat';
import { get } from 'lodash';
import { useCallback, useMemo } from 'react';
import { BeginQuery } from '../interface';
import { buildBeginQueryWithObject } from '../utils';
type IAwaitCompentData = {
  derivedMessages: IMessage[];
  sendFormMessage: (params: { inputs: Record<string, BeginQuery> }) => void;
};
const useAwaitComponentData = (props: IAwaitCompentData) => {
  const { derivedMessages, sendFormMessage } = props;

  const getInputs = useCallback((message: Message) => {
    return get(message, 'data.inputs', {}) as Record<string, BeginQuery>;
  }, []);

  const buildInputList = useCallback(
    (message: Message) => {
      return Object.entries(getInputs(message)).map(([key, val]) => {
        return {
          ...val,
          key,
        };
      });
    },
    [getInputs],
  );

  const handleOk = useCallback(
    (message: Message) => (values: BeginQuery[]) => {
      const inputs = getInputs(message);
      const nextInputs = buildBeginQueryWithObject(inputs, values);
      sendFormMessage({
        inputs: nextInputs,
      });
    },
    [getInputs, sendFormMessage],
  );

  const isWaiting = useMemo(() => {
    const temp = derivedMessages?.some((message, i) => {
      const hasInputs = Object.keys(getInputs(message)).length > 0;
      const flag =
        message.role === MessageType.Assistant &&
        derivedMessages.length - 1 === i &&
        hasInputs;
      return flag;
    });
    return temp;
  }, [derivedMessages, getInputs]);
  return { getInputs, buildInputList, handleOk, isWaiting };
};

export { useAwaitComponentData };
