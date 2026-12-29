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

import { installResizeObserverStub } from '../form-test-mocks';
import { TooltipProvider } from '@/components/ui/tooltip';
import { render, renderHook, screen } from '@testing-library/react';
import { z } from 'zod';
import AutomatioToolForm from '../tool-form/automatio-form';
import AutomatioForm, { useAutomatioFormPartialSchema } from './index';

let mockNodeForm: any;
let mockToolForm: any;
let mockPersistedToolValues: Record<string, any> = {};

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

describe('Automatio node and tool forms', () => {
  beforeAll(installResizeObserverStub);

  it('marks the API key as required', () => {
    mountForm(
      <AutomatioForm
        node={{ id: 'AutomatioSearch:0', data: { form: {} } } as any}
      />,
    );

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
    mountForm(
      <AutomatioForm
        node={
          {
            id: 'AutomatioSearch:1',
            data: { form: { api_key: 'k' } },
          } as any
        }
      />,
    );
    expect(mockNodeForm.getValues('top_n')).toBe(10);

    mockPersistedToolValues = { api_key: 'k', top_n: 3, country: 'de' };
    mountForm(<AutomatioToolForm />);
    expect(mockToolForm.getValues('top_n')).toBe(3);
    expect(mockToolForm.getValues('country')).toBe('de');
  });
});
