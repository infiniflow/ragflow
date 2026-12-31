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
  currentForm,
  renderNodeForm,
  renderToolForm,
} from '../form-test-harness';
import { renderHook, screen } from '@testing-library/react';
import { z } from 'zod';
import SerpWizToolForm from '../tool-form/serpwiz-form';
import SerpWizForm, {
  useSerpWizFormPartialSchema,
  withSerpWizTopNDefault,
} from './index';

describe('SerpWiz node and tool forms', () => {
  it('wires accessible labels and marks API key required on the node form', () => {
    renderNodeForm(SerpWizForm);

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
    renderNodeForm(SerpWizForm, { api_key: 'k', query: 'sys.query' });
    expect(currentForm().getValues('top_n')).toBe(10);

    renderNodeForm(SerpWizForm, { api_key: 'k', top_n: 4 });
    expect(currentForm().getValues('top_n')).toBe(4);
    expect(withSerpWizTopNDefault({ api_key: 'k' })).toEqual({
      api_key: 'k',
      top_n: 10,
    });
    expect(withSerpWizTopNDefault({ api_key: 'k', top_n: 3 })).toEqual({
      api_key: 'k',
      top_n: 3,
    });

    renderToolForm(SerpWizToolForm, { api_key: 'k', time_period: 'last_week' });
    expect(currentForm().getValues('top_n')).toBe(10);
    expect(currentForm().getValues('time_period')).toBe('last_week');

    renderToolForm(SerpWizToolForm, { api_key: 'k', top_n: 3 });
    expect(currentForm().getValues('top_n')).toBe(3);
  });
});
