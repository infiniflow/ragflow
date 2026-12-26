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
import { render, renderHook, screen } from '@testing-library/react';
import { z } from 'zod';
import SerpWizForm, {
  useSerpWizFormPartialSchema,
  withSerpWizTopNDefault,
} from './index';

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
// The real selector pulls in the app router, which needs browser globals
// jsdom lacks (`Request is not defined`). Query binding is not under test.
jest.mock('../components/query-variable', () => ({
  QueryVariable: () => null,
}));
jest.mock('../../hooks/use-watch-form-change', () => ({
  useWatchFormChange: (_id: string, form: any) => {
    mockForm = form;
  },
}));

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}

describe('SerpWizForm', () => {
  beforeAll(() => {
    global.ResizeObserver = ResizeObserverStub as any;
  });

  it.each(['serpWizTimePeriod', 'country', 'language'])(
    'labels the %s selector',
    (label) => {
      const node = { id: 'SerpWizSearch:0', data: { form: {} } };
      render(
        <TooltipProvider>
          <SerpWizForm node={node as any} />
        </TooltipProvider>,
      );

      const trigger = screen.getByRole('combobox', { name: label });
      expect(trigger.id).not.toBe('');
      expect(screen.getByText(label).closest('label')).toHaveAttribute(
        'for',
        trigger.id,
      );
    },
  );

  it('requires an API key', () => {
    const { result } = renderHook(() => useSerpWizFormPartialSchema());
    const schema = z.object(result.current);

    for (const apiKey of ['', '   ']) {
      const blank = schema.safeParse({ api_key: apiKey, top_n: 10 });
      expect(blank.success).toBe(false);
      expect(blank.error?.issues[0]).toMatchObject({
        path: ['api_key'],
        message: 'apiKeyRequired',
      });
    }
    expect(
      schema.safeParse({
        api_key: 'sw_live_key',
        time_period: 'last_week',
        country: 'us',
        language: 'en',
        top_n: 10,
      }).success,
    ).toBe(true);
  });

  it('marks the API key input as required', () => {
    const node = { id: 'SerpWizSearch:0', data: { form: {} } };
    render(
      <TooltipProvider>
        <SerpWizForm node={node as any} />
      </TooltipProvider>,
    );

    expect(screen.getByPlaceholderText('serpWizApiKeyTip')).toHaveAttribute(
      'aria-required',
      'true',
    );
  });

  it('starts a node saved without top_n at the default of 10', () => {
    const node = {
      id: 'SerpWizSearch:0',
      data: { form: { api_key: 'key', query: 'sys.query' } },
    };
    render(
      <TooltipProvider>
        <SerpWizForm node={node as any} />
      </TooltipProvider>,
    );

    expect(mockForm.getValues('top_n')).toBe(10);
  });

  it('keeps a supplied top_n', () => {
    const node = {
      id: 'SerpWizSearch:0',
      data: { form: { api_key: 'key', query: 'sys.query', top_n: 3 } },
    };
    render(
      <TooltipProvider>
        <SerpWizForm node={node as any} />
      </TooltipProvider>,
    );
    expect(mockForm.getValues('top_n')).toBe(3);

    expect(withSerpWizTopNDefault({ api_key: 'key', top_n: 3 })).toEqual({
      api_key: 'key',
      top_n: 3,
    });
    expect(withSerpWizTopNDefault({ api_key: 'key' })).toEqual({
      api_key: 'key',
      top_n: 10,
    });
  });
});
