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

import en from '@/locales/en';
import zh from '@/locales/zh';
import { act, render, screen } from '@testing-library/react';
import i18n from 'i18next';
import { initReactI18next } from 'react-i18next';
import ToolTimelineItem from './tool-timeline-item';
jest.mock('@/components/originui/timeline', () => {
  const Item = ({ children }: any) => <div>{children}</div>;
  return Object.fromEntries(
    [
      'TimelineContent',
      'TimelineHeader',
      'TimelineIndicator',
      'TimelineItem',
      'TimelineSeparator',
    ].map((name) => [name, Item]),
  );
});
jest.mock('@/components/ui/accordion', () => {
  const Item = ({ children }: any) => <div>{children}</div>;
  return Object.fromEntries(
    ['Accordion', 'AccordionContent', 'AccordionItem', 'AccordionTrigger'].map(
      (name) => [name, Item],
    ),
  );
});
jest.mock('@/components/operator-icon', () => ({
  __esModule: true,
  default: () => null,
  SVGIconMap: {},
}));
jest.mock('../form/components/json-viewer', () => ({ JsonViewer: () => null }));
jest.mock('./workflow-timeline', () => ({
  typeMap: {},
  toLowerCaseStringAndDeleteChar: (value: string) => value,
}));
beforeAll(async () => {
  await i18n.use(initReactI18next).init({ lng: 'en', resources: { en, zh } });
});

it('renders shared AnySearch vertical and batch arguments as text', () => {
  render(
    <ToolTimelineItem
      isShare
      sendLoading={false}
      tools={[
        {
          tool_name: 'anysearch_search',
          arguments: {
            params: { library: 'react' },
            queries: [{ query: 'RAGFlow' }],
          },
          status: 'success',
        },
      ]}
    />,
  );
  expect(screen.getByText('{"library":"react"}')).toBeInTheDocument();
  expect(screen.getByText('[{"query":"RAGFlow"}]')).toBeInTheDocument();
});

it('translates the shared Context.dev tool label', async () => {
  await i18n.changeLanguage('zh');
  render(
    <ToolTimelineItem
      isShare
      sendLoading={false}
      tools={[{ tool_name: 'contextdev_extract' }]}
    />,
  );
  expect(
    screen.getByText(zh.translation.flow.logTimeline.contextDevExtract),
  ).toBeInTheDocument();
  await act(async () => {
    await i18n.changeLanguage('en');
  });
  expect(
    screen.getByText(en.translation.flow.logTimeline.contextDevExtract),
  ).toBeInTheDocument();
});
