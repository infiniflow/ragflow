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
import AutomatioToolForm from '../tool-form/automatio-form';
import AutomatioForm, { useAutomatioFormPartialSchema } from './index';

describe('Automatio node and tool forms', () => {
  it('marks the API key as required', () => {
    renderNodeForm(AutomatioForm);

    expect(screen.getByPlaceholderText('automatioApiKeyTip')).toHaveAttribute(
      'aria-required',
      'true',
    );
  });

  it('rejects a blank API key and leaves country and language optional', () => {
    const { result } = renderHook(() => useAutomatioFormPartialSchema());
    const schema = z.object(result.current);

    expect(schema.safeParse({ api_key: '   ', top_n: 10 }).success).toBe(false);
    expect(schema.safeParse({ api_key: 'key', top_n: 10 }).success).toBe(true);
  });

  it('defaults an omitted top_n to 10 and keeps an explicit one', () => {
    renderNodeForm(AutomatioForm, { api_key: 'k' });
    expect(currentForm().getValues('top_n')).toBe(10);

    renderToolForm(AutomatioToolForm, {
      api_key: 'k',
      top_n: 3,
      country: 'de',
    });
    expect(currentForm().getValues('top_n')).toBe(3);
    expect(currentForm().getValues('country')).toBe('de');
  });
});
