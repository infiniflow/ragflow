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

import { useCallback } from 'react';
import { useParams } from 'react-router';
import { useChatUrlParams } from './use-chat-url';
import { useSetConversation } from './use-set-conversation';

export const useCreateConversationBeforeUploadDocument = () => {
  const { setConversation } = useSetConversation();
  const { id: dialogId } = useParams();
  const { getIsNew } = useChatUrlParams();

  const createConversationBeforeUploadDocument = useCallback(
    async (message: string) => {
      const isNew = getIsNew();
      if (isNew === 'true') {
        const data = await setConversation(message);

        return data;
      }
    },
    [setConversation, getIsNew],
  );

  return {
    createConversationBeforeUploadDocument,
    dialogId,
  };
};
