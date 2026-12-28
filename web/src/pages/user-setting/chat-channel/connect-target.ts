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

export enum ChatChannelTargetType {
  Chat = 'chat',
  Agent = 'agent',
}

export interface ChatChannelBinding {
  chat_id: string | null;
  agent_id: string | null;
}

export const toChatChannelTargetValue = (
  targetType?: ChatChannelTargetType,
  targetId?: string | null,
) => (targetType && targetId ? `${targetType}:${targetId}` : undefined);

export const toChatChannelBinding = (value?: string): ChatChannelBinding => {
  if (!value) {
    return { chat_id: null, agent_id: null };
  }

  const separator = value.indexOf(':');
  const type = value.slice(0, separator);
  const id = separator >= 0 ? value.slice(separator + 1) : '';
  if (type === ChatChannelTargetType.Agent && id) {
    return { chat_id: null, agent_id: id };
  }
  if (type === ChatChannelTargetType.Chat && id) {
    return { chat_id: id, agent_id: null };
  }
  return { chat_id: null, agent_id: null };
};
