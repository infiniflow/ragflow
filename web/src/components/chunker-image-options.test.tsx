import {
  mergePipelineOperatorForm,
  transformFormConfigToApi,
} from '@/utils/pipeline-operator';
import { withChunkerImageDefaults } from './chunker-image-schema';
import { Operator } from '@/constants/agent';
import { act, render, renderHook, screen } from '@testing-library/react';
import { FormProvider, useForm } from 'react-hook-form';
import { ChunkerImageOptions } from './chunker-image-options';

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
  expect(
    withChunkerImageDefaults(page, nodes, edges)?.data.form,
  ).not.toHaveProperty('image_strategy');
  expect(withChunkerImageDefaults(qa, nodes, edges)?.data.form).toMatchObject({
    image_strategy: 'standard',
  });
  for (const fileFormat of ['docx', 'html', 'markdown', 'slides']) {
    parser.data.form.setups = [{ fileFormat }];
    expect(withChunkerImageDefaults(qa, nodes, edges)?.data.form).toMatchObject(
      { image_strategy: 'standard' },
    );
  }
  parser.data.form.setups = [{ fileFormat: 'email' }];
  expect(
    withChunkerImageDefaults(qa, nodes, edges)?.data.form,
  ).not.toHaveProperty('image_strategy');
});
