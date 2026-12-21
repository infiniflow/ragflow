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
import { act, render, screen } from '@testing-library/react';
import AnySearchExtractForm from './index';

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
jest.mock('../../hooks/use-watch-form-change', () => ({
  useWatchFormChange: (_id: string | undefined, form: any) => {
    mockForm = form;
  },
}));
// The variable menu needs the Canvas store; keep the editor and its real
// Lexical contenteditable so form accessibility is tested at the DOM boundary.
jest.mock('../components/prompt-editor/variable-picker-plugin', () => ({
  __esModule: true,
  default: () => null,
}));

beforeAll(() => {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

it('associates the real URL editor with its label and validation message', async () => {
  const { container } = render(
    <TooltipProvider>
      <AnySearchExtractForm
        node={{ id: 'AnySearchExtract:0', data: { form: {} } } as any}
      />
    </TooltipProvider>,
  );
  const editor = container.querySelector('[contenteditable="true"]');
  expect(editor).toHaveAccessibleName('flow.anySearchExtractUrl');
  expect(editor).toHaveAttribute(
    'id',
    screen.getByText('flow.anySearchExtractUrl').closest('label')?.htmlFor,
  );
  expect(editor).toHaveAttribute('aria-invalid', 'false');

  await act(async () => {
    mockForm.setError('url', { message: 'URL required' });
  });
  expect(editor).toHaveAttribute('aria-invalid', 'true');
  expect(editor?.getAttribute('aria-describedby')?.split(' ')).toContain(
    screen.getByText('URL required').id,
  );
});
