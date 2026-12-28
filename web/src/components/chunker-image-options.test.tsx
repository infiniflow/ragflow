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
  mergePipelineOperatorForm,
  transformFormConfigToApi,
} from '@/utils/pipeline-operator';
import { withChunkerImageDefaults } from './chunker-image-schema';
import { Operator } from '@/constants/agent';
import PipelineOperatorTabs from './pipeline-operator-tabs';
import {
  act,
  fireEvent,
  render,
  renderHook,
  screen,
} from '@testing-library/react';
import { FormProvider, useForm } from 'react-hook-form';
import { ChunkerImageForm, ChunkerImageOptions } from './chunker-image-options';

jest.mock('./pipeline-operator-tabs/pipeline-operator-form', () => ({
  __esModule: true,
  default: ({ onValuesChange }: any) => (
    <button
      onClick={() =>
        onValuesChange({
          setups: [{ fileFormat: 'spreadsheet' }],
        })
      }
    >
      Change parser
    </button>
  ),
}));

jest.mock('react-i18next', () => ({
  ...jest.requireActual('react-i18next'),
  useTranslation: () => ({ t: (key: string) => key }),
}));

it.each([32, 0])(
  'preserves the image window %d while keeping the table window active',
  (windowSize) => {
    const { result } = renderHook(() =>
      useForm({
        defaultValues: {
          image_strategy: 'standard',
          table_context_size: 128,
          image_context_size: windowSize,
        },
      }),
    );
    const form = result.current;
    render(
      <FormProvider {...form}>
        <ChunkerImageOptions>
          <input
            aria-label="Image context"
            {...form.register('image_context_size')}
          />
        </ChunkerImageOptions>
      </FormProvider>,
    );

    expect(screen.getByRole('combobox')).toHaveTextContent(
      'knowledgeConfiguration.imageStandard',
    );
    expect(screen.getByRole('status')).toHaveTextContent(
      'knowledgeConfiguration.imageStandardDescription',
    );
    expect(screen.getByLabelText('Image context')).toHaveValue(
      String(windowSize),
    );
    act(() => form.setValue('image_strategy', 'references'));
    expect(screen.getByRole('combobox')).toHaveTextContent(
      'knowledgeConfiguration.imageReferences',
    );
    expect(screen.getByRole('status')).toHaveTextContent(
      'knowledgeConfiguration.imageReferencesDescription',
    );
    expect(screen.queryByLabelText('Image context')).toBeNull();
    expect(form.getValues('table_context_size')).toBe(128);
    expect(form.getValues('image_context_size')).toBe(windowSize);
    act(() => form.setValue('image_strategy', 'standard'));
    expect(screen.getByLabelText('Image context')).toHaveValue(
      String(windowSize),
    );
  },
);

it('leaves the image window visible for templates without an image strategy', () => {
  const { result } = renderHook(() => useForm());
  render(
    <FormProvider {...result.current}>
      <ChunkerImageOptions>Image context</ChunkerImageOptions>
    </FormProvider>,
  );
  expect(screen.queryByRole('combobox')).toBeNull();
  expect(screen.queryByRole('status')).toBeNull();
  expect(screen.getByText('Image context')).toBeVisible();
});

it.each([
  'QAChunker',
  'OneChunker',
  'PageChunker',
  'TokenChunker',
  'TitleChunker',
  'ManualChunker',
  'TableChunker',
])(
  'retains the strategy for %s when opening old document settings',
  (operator) => {
    const form = mergePipelineOperatorForm(
      operator,
      { image_strategy: 'standard' },
      { chunk_token_size: 512 },
    );
    expect(form.image_strategy).toBe('standard');
    const saved = transformFormConfigToApi(operator, {
      ...form,
      image_strategy: 'references',
    });
    expect(saved.image_strategy).toBe('references');
  },
);

it('exposes the final chunker on supported canvases', () => {
  const parser = {
    id: 'p',
    data: { label: Operator.Parser, form: { setups: [{ fileFormat: 'pdf' }] } },
  } as any;
  const page = {
    id: 'page',
    data: { label: Operator.PageChunker, form: {} },
  } as any;
  const qa = { id: 'qa', data: { label: Operator.QAChunker, form: {} } } as any;
  const nodes = [parser, page, qa];
  const edges = [
    { source: 'p', target: 'page' },
    { source: 'page', target: 'qa' },
  ] as any;
  const qaForm = () => withChunkerImageDefaults(qa, nodes, edges)?.data.form;
  expect(
    withChunkerImageDefaults(page, nodes, edges)?.data.form,
  ).not.toHaveProperty('image_strategy');
  expect(qaForm()).toHaveProperty('image_strategy', 'standard');
  for (const fileFormat of ['docx', 'html', 'markdown', 'slides']) {
    parser.data.form.setups = [{ fileFormat }];
    expect(qaForm()).toHaveProperty('image_strategy', 'standard');
  }
  parser.data.form.setups = [{ fileFormat: 'email' }];
  expect(qaForm()).not.toHaveProperty('image_strategy');

  qa.data.form.image_strategy = 'references';
  for (const method of ['plain_text', 'Plain Text', '  PLAINtext ']) {
    parser.data.form.setups = [{ fileFormat: 'pdf', parse_method: method }];
    expect(qaForm()).not.toHaveProperty('image_strategy');
    parser.data.form.setups.push({ fileFormat: 'docx' });
    expect(qaForm()).toHaveProperty('image_strategy', 'references');
  }
});

it('offers row image references only to a TableChunker with spreadsheet input', () => {
  const parser = {
    id: 'p',
    data: {
      label: Operator.Parser,
      form: { setups: [{ fileFormat: 'spreadsheet' }] },
    },
  } as any;
  const table = {
    id: 't',
    data: { label: Operator.TableChunker, form: {} },
  } as any;
  const setup = () =>
    withChunkerImageDefaults(
      table,
      [parser, table],
      [{ id: 'pt', source: 'p', target: 't' }],
    )?.data.form;
  expect(setup()).toMatchObject({ image_strategy: 'standard' });
  table.data.form.image_strategy = 'references';
  expect(setup()).toHaveProperty('image_strategy', 'references');
  parser.data.form.setups = [{ fileFormat: 'pdf' }];
  expect(setup()).not.toHaveProperty('image_strategy');
});

it('preserves the other dataset settings in the standalone image form', () => {
  const onValuesChange = jest.fn();
  const form = { image_strategy: 'references', custom: true };
  const node = { id: 'q', data: { form, label: Operator.QAChunker } } as any;
  render(<ChunkerImageForm node={node} onValuesChange={onValuesChange} />);
  expect(screen.getByRole('combobox')).toHaveTextContent(
    'knowledgeConfiguration.imageReferences',
  );
  expect(onValuesChange).toHaveBeenCalledWith(form);
});

it('keeps the table image strategy for the built-in spreadsheet parser', () => {
  const nodes = [
    {
      id: '',
      data: {
        operatorId: 'Parser:p',
        label: Operator.Parser,
        form: {
          setups: [{ fileFormat: 'spreadsheet' }],
        },
      },
    },
    {
      id: '',
      data: {
        operatorId: 'TableChunker:t',
        label: Operator.TableChunker,
        form: { image_strategy: 'references', rows_per_chunk: 3 },
      },
    },
  ] as any;
  const save = jest.fn();
  render(
    <PipelineOperatorTabs
      nodes={nodes}
      activeTab="Parser:p"
      onTabChange={jest.fn()}
      onOperatorValuesChange={save}
    />,
  );
  fireEvent.click(screen.getByText('Change parser'));
  expect(save).toHaveBeenCalledTimes(1);
  expect(save).toHaveBeenCalledWith('Parser:p', {
    setups: [{ fileFormat: 'spreadsheet' }],
  });
  expect(withChunkerImageDefaults(nodes[1], nodes)?.data.form).toMatchObject({
    image_strategy: 'references',
    rows_per_chunk: 3,
  });
});
