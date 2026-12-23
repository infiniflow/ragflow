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
import { fireEvent, render, screen } from '@testing-library/react';
import ExaForm from './index';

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
const mockWatchFormChange = jest.fn();
jest.mock('../../hooks/use-watch-form-change', () => ({
  useWatchFormChange: (_id: string, form: unknown) => mockWatchFormChange(form),
}));

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}

function renderForm(form: Record<string, unknown> = {}) {
  const node = { id: 'ExaSearch:0', data: { form } };
  return render(
    <TooltipProvider>
      <ExaForm node={node as any} />
    </TooltipProvider>,
  );
}

function latestFormValues() {
  const form = mockWatchFormChange.mock.calls.at(-1)?.[0];
  return form.getValues();
}

describe('ExaForm', () => {
  beforeAll(() => {
    global.ResizeObserver = ResizeObserverStub as any;
  });

  beforeEach(() => {
    mockWatchFormChange.mockClear();
  });

  it('labels the search type selector', () => {
    renderForm();

    const label = 'flow.exaSearchType';
    const trigger = screen.getByRole('combobox', { name: label });
    expect(trigger.id).not.toBe('');
    expect(screen.getByText(label).closest('label')).toHaveAttribute(
      'for',
      trigger.id,
    );
  });

  it.each(['flow.exaIncludeDomains', 'flow.exaExcludeDomains'])(
    'labels the add button and input for %s',
    (name) => {
      renderForm();
      fireEvent.click(screen.getByRole('button', { name }));
      expect(screen.getByRole('textbox', { name })).toHaveFocus();
    },
  );

  it('has no category setting', () => {
    renderForm();

    expect(screen.getAllByRole('combobox')).toHaveLength(1);
    expect(latestFormValues()).not.toHaveProperty('category');
  });

  it('stores domains as a trimmed, de-duplicated string array', () => {
    renderForm({ include_domains: ['ragflow.io'], exclude_domains: [] });
    expect(latestFormValues().include_domains).toEqual(['ragflow.io']);

    fireEvent.click(screen.getByTestId('exa-include_domains-add'));
    const input = screen.getByTestId('exa-include_domains-input');
    fireEvent.change(input, {
      target: { value: ' github.com/infiniflow ; ragflow.io;; *.exa.ai ' },
    });
    fireEvent.keyDown(input, { key: 'Enter' });

    expect(latestFormValues().include_domains).toEqual([
      'ragflow.io',
      'github.com/infiniflow',
      '*.exa.ai',
    ]);
    expect(latestFormValues().exclude_domains).toEqual([]);
  });
});
