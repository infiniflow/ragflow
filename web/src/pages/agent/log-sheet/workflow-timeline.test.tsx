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

import { MessageEventType } from '@/hooks/use-send-message';
import en from '@/locales/en';
import zh from '@/locales/zh';
import { render, screen } from '@testing-library/react';
import i18n from 'i18next';
import { initReactI18next } from 'react-i18next';
import { WorkFlowTimeline } from './workflow-timeline';

jest.mock('@/hooks/use-send-message', () => ({
  MessageEventType: {
    NodeStarted: 'node_started',
    NodeFinished: 'node_finished',
    WorkflowFinished: 'workflow_finished',
  },
}));
jest.mock('@/hooks/use-agent-request', () => ({
  useFetchMessageTrace: () => ({
    setMessageId: jest.fn(),
    setISStopFetchTrace: jest.fn(),
  }),
}));
jest.mock('@/components/highlight-markdown', () => ({
  __esModule: true,
  default: () => null,
}));
jest.mock('@/components/operator-icon', () => ({
  __esModule: true,
  default: () => null,
  SVGIconMap: {},
}));
jest.mock('../form/components/json-viewer', () => ({ JsonViewer: () => null }));

it('translates the Context.dev node label in the shared workflow timeline', async () => {
  await i18n.use(initReactI18next).init({ lng: 'zh', resources: { en, zh } });
  render(
    <WorkFlowTimeline
      isShare
      sendLoading={false}
      currentMessageId=""
      currentEventListWithoutMessage={[
        {
          event: MessageEventType.NodeStarted,
          message_id: 'fixture-message',
          session_id: 'fixture-session',
          created_at: 0,
          task_id: 'fixture-task',
          data: {
            component_id: 'ContextDevExtract:1',
            component_name: 'Context.dev extract',
            component_type: 'ContextDevExtract',
            inputs: {},
            outputs: {},
            error: null,
            elapsed_time: 0,
            created_at: 0,
            thoughts: '',
          },
        },
      ]}
    />,
  );
  expect(
    screen.getByText(zh.translation.flow.logTimeline.contextDevExtract),
  ).toBeInTheDocument();
});
