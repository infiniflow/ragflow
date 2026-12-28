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

import { render, screen } from '@testing-library/react';
import { FormProvider, useForm } from 'react-hook-form';

const mockGroupOptions = jest.fn();
jest.mock('@/hooks/use-compilation-template-group-request', () => ({
  useCompilationTemplateGroupOptions: () => mockGroupOptions(),
}));

const mockBuiltins = jest.fn();
jest.mock('@/hooks/use-compilation-template-request', () => ({
  useFetchBuiltinCompilationTemplates: () => mockBuiltins(),
}));

jest.mock('./create-compilation-template-group-dialog', () => ({
  CreateCompilationTemplateGroupDialog: () => null,
}));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

// The form item and the select are mocked: this test is about which options the
// field computes, not about Radix rendering. The select renders the option list
// as text so the assertion reads like the dropdown the user sees.
jest.mock('@/components/ragflow-form', () => ({
  RAGFlowFormItem: ({ children }: any) =>
    children({ value: '', onChange: jest.fn() }),
}));
jest.mock('./originui/select-with-search', () => ({
  SelectWithSearch: ({ options }: any) => (
    <div data-testid="options">
      {options.map((group: any) => (
        <div key={group.label}>
          <span>{group.label}</span>
          {group.options.map((option: any) => (
            <span key={option.value}>{option.label}</span>
          ))}
        </div>
      ))}
    </div>
  ),
}));

import { CompilationTemplateFormField } from './compilation-template-form-field';

function Harness() {
  const form = useForm({ defaultValues: { builtin_compiler_id: '' } });
  return (
    <FormProvider {...form}>
      <CompilationTemplateFormField builtinCompilerName="builtin_compiler_id" />
    </FormProvider>
  );
}

describe('CompilationTemplateFormField', () => {
  beforeEach(() => {
    mockGroupOptions.mockReturnValue({
      options: [],
      isFetched: true,
      isError: false,
    });
    mockBuiltins.mockReturnValue({
      data: [],
      memoryTemplates: [],
      loading: false,
    });
  });

  it('shows the builtin compilers even when the palette and the groups are empty', () => {
    render(<Harness />);
    // No group label (there are no groups), but the builtin group and its
    // entries must be there — the memory pipelines included.
    expect(
      screen.getByText('knowledgeConfiguration.builtinCompilers'),
    ).toBeTruthy();
    expect(
      screen.getByText('Memory Notes — How tasks are done (memory_notes)'),
    ).toBeTruthy();
    expect(
      screen.getByText(
        'Memory Facts — What the world is like and what the agent went through (memory_facts)',
      ),
    ).toBeTruthy();
    // Other compilation kinds are operators of a template group, not shipped
    // compilers selected directly here.
    expect(screen.queryByText(/\(tree\)$/)).toBeNull();
  });

  it('shows both groups when the tenant has template groups', () => {
    mockGroupOptions.mockReturnValue({
      options: [{ label: 'My group', value: 'group-1' }],
      isFetched: true,
      isError: false,
    });
    render(<Harness />);
    expect(
      screen.getByText('knowledgeConfiguration.templateGroups'),
    ).toBeTruthy();
    expect(screen.getByText('My group')).toBeTruthy();
    expect(
      screen.getByText('knowledgeConfiguration.builtinCompilers'),
    ).toBeTruthy();
  });
});
