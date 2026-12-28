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
  ChatChannelFormDefaultValues,
  ChatChannelKey,
  getChatChannelFields,
  mergeChatChannelFormValues,
} from './index';

jest.mock('@/components/dynamic-form', () => ({
  FormFieldType: { Select: 'select' },
}));
jest.mock('@/components/svg-icon', () => () => null);

describe('WeCom RAG mode', () => {
  it('offers a chat mode only for WeCom', () => {
    const [wecom, telegram] = [
      ChatChannelKey.WECOM,
      ChatChannelKey.TELEGRAM,
    ].map((key) =>
      getChatChannelFields(key).find(
        (field) => field.name === 'config.rag_mode',
      ),
    );
    expect(wecom).toMatchObject({
      tooltip: expect.stringContaining('knowledge layer overrides Naive RAG'),
      defaultValue: 'default',
      options: [{ value: 'default' }, { value: 'naive' }, { value: 'agentic' }],
    });
    expect(wecom?.tooltip).toContain('Agentic RAG falls back to regular chat');
    expect(telegram).toBeUndefined();
  });

  it('keeps the assistant default for old records and restores saved modes', () => {
    const defaults = ChatChannelFormDefaultValues[ChatChannelKey.WECOM];
    for (const connection_type of ['webhook', 'websocket']) {
      const legacy = { config: { credential: { connection_type } } };
      expect(mergeChatChannelFormValues(defaults, legacy).config.rag_mode).toBe(
        'default',
      );
      const saved = { config: { rag_mode: 'agentic' } };
      expect(
        mergeChatChannelFormValues(defaults, legacy, saved).config,
      ).toMatchObject({
        credential: { connection_type },
        rag_mode: 'agentic',
      });
    }
  });
});
