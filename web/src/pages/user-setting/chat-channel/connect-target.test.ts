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

import { toChatChannelBinding } from './connect-target';

describe('chat channel assistant binding', () => {
  it('binds an agent while clearing the ordinary chat assistant', () => {
    expect(toChatChannelBinding('agent:agent-1')).toEqual({
      chat_id: null,
      agent_id: 'agent-1',
    });
  });

  it('binds an ordinary chat assistant while clearing the agent', () => {
    expect(toChatChannelBinding('chat:chat-1')).toEqual({
      chat_id: 'chat-1',
      agent_id: null,
    });
  });

  it('clears both targets when the selection is removed', () => {
    expect(toChatChannelBinding(undefined)).toEqual({
      chat_id: null,
      agent_id: null,
    });
  });
});
