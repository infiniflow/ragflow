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

import { Form } from '@/components/ui/form';
import { useBuildSwitchOperatorOptions } from '@/hooks/logic-hooks/use-build-operator-options';
import {
  useFetchKnowledgeMetadata,
  useFetchKnowledgeMetadataFieldTypes,
} from '@/hooks/use-knowledge-request';
import { render, screen } from '@testing-library/react';
import { useForm } from 'react-hook-form';
import { MetadataFilterConditions } from './metadata-filter-conditions';

jest.mock('@/hooks/logic-hooks/use-build-operator-options', () => ({
  useBuildSwitchOperatorOptions: jest.fn(),
}));

jest.mock('@/hooks/use-knowledge-request', () => ({
  useFetchKnowledgeMetadata: jest.fn(),
  useFetchKnowledgeMetadataFieldTypes: jest.fn(),
}));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

const mockUseBuildSwitchOperatorOptions =
  useBuildSwitchOperatorOptions as jest.Mock;
const mockUseFetchKnowledgeMetadata = useFetchKnowledgeMetadata as jest.Mock;
const mockUseFetchKnowledgeMetadataFieldTypes =
  useFetchKnowledgeMetadataFieldTypes as jest.Mock;

function Harness({
  withCondition = false,
  fieldKey = 'title',
  op = 'equals',
  formRef,
}: {
  withCondition?: boolean;
  fieldKey?: string;
  op?: string;
  formRef?: (form: { getValues: (name: string) => any }) => void;
}) {
  const form = useForm({
    defaultValues: {
      meta_data_filter: {
        manual: withCondition ? [{ key: fieldKey, value: 'example', op }] : [],
        logic: 'and',
      },
    },
  });
  formRef?.(form);

  return (
    <Form {...form}>
      <MetadataFilterConditions kbIds={[]} />
    </Form>
  );
}

describe('MetadataFilterConditions', () => {
  beforeEach(() => {
    mockUseBuildSwitchOperatorOptions.mockReturnValue([
      { label: 'Equals', value: 'equals' },
    ]);
    mockUseFetchKnowledgeMetadata.mockReturnValue({
      data: { title: { example: 1 } },
    });
    mockUseFetchKnowledgeMetadataFieldTypes.mockReturnValue({
      data: {},
    });
  });

  it('uses the add button as the dropdown trigger without nesting buttons', () => {
    render(<Harness />);

    const buttons = screen.getAllByRole('button');
    expect(buttons).toHaveLength(1);
    expect(buttons[0]).toHaveAttribute('type', 'button');
  });

  it('keeps the remove action from submitting the surrounding form', () => {
    const { container } = render(<Harness withCondition />);

    const removeIcon = container.querySelector('svg.lucide-x');
    expect(removeIcon).not.toBeNull();
    expect(removeIcon?.closest('button')).toHaveAttribute('type', 'button');
  });

  it('offers only the operators the field type supports', () => {
    mockUseFetchKnowledgeMetadataFieldTypes.mockReturnValue({
      data: { tags: 'list' },
    });
    render(<Harness withCondition fieldKey="tags" />);

    const subsets = mockUseBuildSwitchOperatorOptions.mock.calls.map(
      ([subset]) => subset,
    );
    const listOperators = subsets.at(-1) as string[];
    expect(listOperators).toContain('contains');
    expect(listOperators).not.toContain('=');
    expect(listOperators).not.toContain('≠');
  });

  it('keeps a saved operator the field type cannot express', () => {
    // "start with" and "contains" are different queries: a field typed as a
    // list after the condition was saved must keep the prefix match, not have
    // it silently rewritten into a substring match.
    mockUseFetchKnowledgeMetadataFieldTypes.mockReturnValue({
      data: { tags: 'list' },
    });
    render(<Harness withCondition fieldKey="tags" op="start with" />);

    const subsets = mockUseBuildSwitchOperatorOptions.mock.calls.map(
      ([subset]) => subset,
    );
    expect(subsets.at(-1)).toContain('start with');
  });

  it('rewrites a saved equality on a list field into exact membership', () => {
    // "=" on a collection means membership; "contains" is the substring match,
    // which would let "red" hit a list that holds "redwood".
    mockUseFetchKnowledgeMetadataFieldTypes.mockReturnValue({
      data: { tags: 'list' },
    });
    let form: any;
    render(
      <Harness
        withCondition
        fieldKey="tags"
        op="="
        formRef={(instance) => {
          form = instance;
        }}
      />,
    );

    expect(form.getValues('meta_data_filter.manual.0.op')).toBe('in');
    expect(form.getValues('meta_data_filter.manual.0.value')).toEqual([
      'example',
    ]);
  });

  it('leaves a saved operator with no equivalent alone', () => {
    mockUseFetchKnowledgeMetadataFieldTypes.mockReturnValue({
      data: { tags: 'list' },
    });
    let form: any;
    render(
      <Harness
        withCondition
        fieldKey="tags"
        op="start with"
        formRef={(instance) => {
          form = instance;
        }}
      />,
    );

    expect(form.getValues('meta_data_filter.manual.0.op')).toBe('start with');
    expect(form.getValues('meta_data_filter.manual.0.value')).toBe('example');
  });

  it('normalizes an operator the picker cannot label', () => {
    // An API client may write a legacy spelling: it has no option to render, so
    // the condition falls back to the type's first operator.
    mockUseFetchKnowledgeMetadataFieldTypes.mockReturnValue({
      data: { tags: 'list' },
    });
    let form: any;
    render(
      <Harness
        withCondition
        fieldKey="tags"
        op="is"
        formRef={(instance) => {
          form = instance;
        }}
      />,
    );

    expect(form.getValues('meta_data_filter.manual.0.op')).toBe('contains');
  });

  it('does not offer an operator the picker cannot label', () => {
    // A legacy spelling written by an API client has no option to render, so it
    // is not added to the list; the condition is normalized to an offered one.
    mockUseFetchKnowledgeMetadataFieldTypes.mockReturnValue({
      data: { tags: 'list' },
    });
    render(<Harness withCondition fieldKey="tags" op="is" />);

    const subsets = mockUseBuildSwitchOperatorOptions.mock.calls.map(
      ([subset]) => subset,
    );
    expect(subsets.at(-1)).not.toContain('is');
  });

  it('keeps every operator for a field without a known type', () => {
    render(<Harness withCondition />);

    const subsets = mockUseBuildSwitchOperatorOptions.mock.calls.map(
      ([subset]) => subset,
    );
    const unknownOperators = subsets.at(-1) as string[];
    expect(unknownOperators).toContain('=');
    expect(unknownOperators).toContain('≠');
  });
});
