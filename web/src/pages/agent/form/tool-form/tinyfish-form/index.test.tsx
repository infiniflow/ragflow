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

import { TooltipProvider } from '@/components/ui/tooltip';
import { render } from '@testing-library/react';
import TinyFishToolForm from './index';

let mockValues: Record<string, any> = {};
let mockForm: any;

jest.mock('@/hooks/common-hooks', () => ({
  useTranslate: () => ({ t: (key: string) => key }),
}));
jest.mock('i18next', () => ({
  ...jest.requireActual('i18next'),
  t: (key: string) => key,
}));
jest.mock('react-i18next', () => ({
  ...jest.requireActual('react-i18next'),
  useTranslation: () => ({ t: (key: string) => key }),
}));
// The standalone node form shares this module and pulls in the app router,
// which needs browser globals jsdom lacks. The tool form never renders it.
jest.mock('../../components/query-variable', () => ({
  QueryVariable: () => null,
}));
jest.mock('../use-values', () => ({ useValues: () => mockValues }));
jest.mock('../use-watch-change', () => ({
  useWatchFormChange: (form: any) => {
    mockForm = form;
  },
}));

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}

function renderForm(values: Record<string, any>) {
  mockValues = values;
  render(
    <TooltipProvider>
      <TinyFishToolForm />
    </TooltipProvider>,
  );
}

describe('TinyFish tool form', () => {
  beforeAll(() => {
    global.ResizeObserver = ResizeObserverStub as any;
  });

  it('starts a tool saved without top_n at the default of 10', () => {
    renderForm({ api_key: 'key', domain_type: 'news' });
    expect(mockForm.getValues('top_n')).toBe(10);
    expect(mockForm.getValues('domain_type')).toBe('news');
  });

  it('keeps a supplied top_n when another field changes', () => {
    renderForm({ api_key: 'key', top_n: 3 });
    mockForm.setValue('language', 'en');
    expect(mockForm.getValues('top_n')).toBe(3);
    expect(mockForm.getValues('language')).toBe('en');
  });
});
