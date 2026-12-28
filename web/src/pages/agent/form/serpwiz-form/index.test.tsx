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
import SerpWizToolForm from '../tool-form/serpwiz-form';
import SerpWizForm, {
  useSerpWizFormPartialSchema,
  withSerpWizTopNDefault,
} from './index';

let mockNodeForm: any;
let mockToolForm: any;
let mockPersistedToolValues: Record<string, any> = {};

function mockTranslate(key: string) {
  return key;
}

jest.mock('@/hooks/common-hooks', () => ({
  useTranslate: () => ({ t: mockTranslate }),
}));
jest.mock('i18next', () => ({
  ...jest.requireActual('i18next'),
  t: mockTranslate,
}));
jest.mock('react-i18next', () => ({
  ...jest.requireActual('react-i18next'),
  useTranslation: () => ({ t: mockTranslate }),
}));
jest.mock('../components/query-variable', () => ({
  QueryVariable: () => null,
}));
jest.mock('../../hooks/use-watch-form-change', () => ({
  useWatchFormChange: (_id: string, form: any) => {
    mockNodeForm = form;
  },
}));
jest.mock('../tool-form/use-values', () => ({
  useValues: () => mockPersistedToolValues,
}));
jest.mock('../tool-form/use-watch-change', () => ({
  useWatchFormChange: (form: any) => {
    mockToolForm = form;
  },
}));

function mountForm(ui: JSX.Element) {
  return render(<TooltipProvider>{ui}</TooltipProvider>);
}

describe('SerpWiz node and tool forms', () => {
  beforeAll(() => {
    global.ResizeObserver = class {
      observe = jest.fn();
      unobserve = jest.fn();
      disconnect = jest.fn();
    } as any;
  });

  it('wires accessible labels and marks API key required on the node form', () => {
    mountForm(
      <SerpWizForm
        node={{ id: 'SerpWizSearch:0', data: { form: {} } } as any}
      />,
    );

    for (const labelKey of ['serpWizTimePeriod', 'country', 'language']) {
      const combobox = screen.getByRole('combobox', { name: labelKey });
      expect(combobox.id).toBeTruthy();
      expect(screen.getByText(labelKey).closest('label')).toHaveAttribute(
        'for',
        combobox.id,
      );
    }
    expect(screen.getByPlaceholderText('serpWizApiKeyTip')).toHaveAttribute(
      'aria-required',
      'true',
    );
  });

  it('validates non-blank API key in the partial schema', () => {
    const { result } = renderHook(() => useSerpWizFormPartialSchema());
    const schema = z.object(result.current);

    expect(schema.safeParse({ api_key: '', top_n: 10 }).success).toBe(false);
    expect(schema.safeParse({ api_key: '   ', top_n: 10 }).success).toBe(false);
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

  it('defaults omitted top_n to 10 and preserves explicit top_n for node and tool forms', () => {
    mountForm(
      <SerpWizForm
        node={
          {
            id: 'SerpWizSearch:1',
            data: { form: { api_key: 'k', query: 'sys.query' } },
          } as any
        }
      />,
    );
    expect(mockNodeForm.getValues('top_n')).toBe(10);

    mountForm(
      <SerpWizForm
        node={
          {
            id: 'SerpWizSearch:2',
            data: { form: { api_key: 'k', top_n: 4 } },
          } as any
        }
      />,
    );
    expect(mockNodeForm.getValues('top_n')).toBe(4);
    expect(withSerpWizTopNDefault({ api_key: 'k' }).top_n).toBe(10);
    expect(withSerpWizTopNDefault({ api_key: 'k', top_n: 3 }).top_n).toBe(3);

    mockPersistedToolValues = { api_key: 'k', time_period: 'last_week' };
    mountForm(<SerpWizToolForm />);
    expect(mockToolForm.getValues('top_n')).toBe(10);
    expect(mockToolForm.getValues('time_period')).toBe('last_week');

    mockPersistedToolValues = { api_key: 'k', top_n: 3 };
    mountForm(<SerpWizToolForm />);
    expect(mockToolForm.getValues('top_n')).toBe(3);
  });
});
