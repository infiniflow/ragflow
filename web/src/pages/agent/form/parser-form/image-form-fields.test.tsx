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
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react';
import { FormProvider, useForm } from 'react-hook-form';
import { FileType } from '@/constants/file';
import message from '@/components/ui/message';
import { useFetchAllAddedModels } from '@/hooks/use-llm-request';
import { ImageFormFields } from './image-form-fields';

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { warning: jest.fn() },
}));

jest.mock('react-i18next', () => ({
  ...jest.requireActual('react-i18next'),
  useTranslation: () => ({
    t: (key: string) => key,
  }),
}));

jest.mock('@/hooks/use-llm-request', () => ({
  useFetchProviderInstances: jest.fn(() => ({ data: [] })),
  useFetchAllAddedModels: jest.fn(() => ({
    data: [],
    isFetched: true,
    isError: false,
  })),
}));

jest.mock('@/hooks/use-user-setting-request', () => ({
  useFetchTenantInfo: () => ({ data: {} }),
  useFetchUserInfo: () => ({ data: { id: 'canvas-owner' } }),
}));

jest.mock('../../context', () => ({
  useResourceTenantId: () => 'canvas-owner',
}));

jest.mock('@/components/model-tree-select', () => {
  const actual = jest.requireActual('@/components/model-tree-select');
  return {
    ...actual,
    // A silent mock would hide the per-image vision path; use a real
    // controller-bound input so writes are observable.
    ModelTreeSelectFormField: ({ name }: { name: string }) => {
      const { Controller, useFormContext } = require('react-hook-form');
      const { control } = useFormContext();
      return (
        <Controller
          name={name}
          control={control}
          render={({ field }: any) => (
            <input
              data-testid={`field-${name}`}
              value={field.value ?? ''}
              onChange={(event) => field.onChange(event.target.value)}
            />
          )}
        />
      );
    },
    ModelTypeMap: { img2txt_id: ['image2text'] },
  };
});

jest.mock('@/components/llm-select/llm-label', () => ({
  __esModule: true,
  default: () => null,
  MissingModelLabel: ({ value }: { value: string }) => (
    <span>Missing: {value}</span>
  ),
}));

jest.mock('@/components/ragflow-form', () => ({
  RAGFlowFormItem: ({ name, children, description }: any) => {
    const {
      Controller,
      useFormContext,
    }: typeof import('react-hook-form') = require('react-hook-form');
    const { control } = useFormContext();
    return (
      <>
        <span data-testid={`form-item-${name}`} />
        <Controller
          name={name}
          control={control}
          render={({ field }) =>
            typeof children === 'function' ? children(field) : children
          }
        />
        {description}
      </>
    );
  },
}));

const warningMock = message.warning as jest.Mock;

function addedModel(overrides: Record<string, unknown>) {
  return {
    model_id: '',
    name: 'model',
    provider_id: 'provider-id',
    provider_name: 'Provider',
    instance_id: 'instance-id',
    instance_name: 'instance',
    model_type: ['ocr'],
    ...overrides,
  };
}

const ocrModels = [
  addedModel({
    model_id: 'local-b',
    name: 'PP-OCRv6',
    provider_name: 'PaddleOCR.local',
    instance_id: 'inst-local-b',
    instance_name: 'Local B',
  }),
  addedModel({
    model_id: 'cloud-b',
    name: 'PaddleOCR-VL-1.5',
    provider_name: 'PaddleOCR',
    instance_id: 'inst-cloud-b',
    instance_name: 'Cloud B',
  }),
  addedModel({
    model_id: 'deepdoc-model',
    name: 'DeepDoc OCR',
    provider_name: 'DeepDoc',
    instance_id: 'inst-deepdoc',
    instance_name: 'DeepDoc Built-in',
  }),
  // Provider whose driver has no real OCRFile implementation: must be hidden.
  addedModel({
    model_id: 'silicon-ocr',
    name: 'Unsupported OCR',
    provider_name: 'SILICONFLOW',
    instance_name: 'Other',
  }),
  // Wrong model type must be hidden even under a supported provider.
  addedModel({
    model_id: 'vision',
    name: 'Not an OCR model',
    provider_name: 'PaddleOCR',
    instance_name: 'Vision',
    model_type: ['vlm'],
  }),
];

function ParserImageForm({
  visionEnabled = false,
  ocrEnabled = true,
  engine = 'deepdoc',
  modelRef = '',
  parseMethodError,
}: {
  visionEnabled?: boolean;
  ocrEnabled?: boolean;
  engine?: string;
  modelRef?: string;
  parseMethodError?: string;
}) {
  const form = useForm({
    defaultValues: {
      enable_vision_enhancement: visionEnabled,
      vlm: { llm_id: '', system_prompt: '' },
      setups: [
        {
          fileFormat: FileType.Image,
          ocr_enabled: ocrEnabled,
          parse_method: engine,
          layout_recognizer: modelRef,
        },
      ],
    },
    resolver: parseMethodError
      ? async (values) =>
          ({
            values,
            errors: {
              setups: {
                0: {
                  parse_method: { type: 'validate', message: parseMethodError },
                },
              },
            },
          }) as never
      : undefined,
    mode: 'onChange',
  });
  return (
    <FormProvider {...form}>
      <ImageFormFields prefix="setups.0" />
      <button
        type="button"
        data-testid="validate"
        onClick={() => void form.trigger()}
      >
        validate
      </button>
      <pre data-testid="saved-values">{JSON.stringify(form.watch())}</pre>
    </FormProvider>
  );
}

function setModels(data: unknown[], isFetched = true, isError = false) {
  (useFetchAllAddedModels as jest.Mock).mockReturnValue({
    data,
    isFetched,
    isError,
  });
}

beforeEach(() => {
  warningMock.mockClear();
  setModels([]);
});

describe('image OCR model tree', () => {
  it('renders one provider -> instance tree and no engine radio', () => {
    setModels(ocrModels);
    render(<ParserImageForm />);

    expect(screen.queryByRole('radio')).not.toBeInTheDocument();
    expect(screen.getByTestId('image-ocr-model')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('image-ocr-model'));
    expect(screen.getByText('PaddleOCR.local')).toBeInTheDocument();
    expect(screen.getByText('PaddleOCR')).toBeInTheDocument();
    expect(screen.getByText('DeepDoc')).toBeInTheDocument();
    expect(screen.getByText('Local B')).toBeInTheDocument();
    // A single-model instance is collapsed to its instance name.
    expect(screen.queryByText('PP-OCRv6')).not.toBeInTheDocument();
    // Adversarial: unsupported provider and wrong model type are excluded.
    expect(screen.queryByText('Unsupported OCR')).not.toBeInTheDocument();
    expect(screen.queryByText('Not an OCR model')).not.toBeInTheDocument();
    expect(screen.queryByText('SILICONFLOW')).not.toBeInTheDocument();
  });

  it.each([
    ['Cloud B', 'cloud-b'],
    ['Ovis Local', 'ovis-uuid'],
  ])('derives paddleocr + model id for %s', async (instance, id) => {
    setModels([
      ...ocrModels,
      addedModel({
        provider_name: 'OvisOCR3',
        instance_name: 'Ovis Local',
        model_id: 'ovis-uuid',
      }),
    ]);
    render(<ParserImageForm />);

    fireEvent.click(screen.getByTestId('image-ocr-model'));
    await act(async () => {
      fireEvent.click(screen.getByText(instance));
    });

    expect(screen.getByTestId('saved-values')).toHaveTextContent(
      `"parse_method":"paddleocr","layout_recognizer":"${id}"`,
    );
  });

  it('derives paddleocr + model id for selected Lingee-OCR', async () => {
    setModels([
      ...ocrModels,
      addedModel({
        model_id: 'lingee-uuid',
        name: 'Lingee-OCR',
        provider_name: 'Lingee-OCR',
        instance_id: 'inst-lingee',
        instance_name: 'Lingee Local',
      }),
    ]);
    render(<ParserImageForm />);

    fireEvent.click(screen.getByTestId('image-ocr-model'));
    await act(async () => {
      fireEvent.click(screen.getByText('Lingee Local'));
    });

    expect(screen.getByTestId('saved-values')).toHaveTextContent(
      '"parse_method":"paddleocr","layout_recognizer":"lingee-uuid"',
    );
  });

  it('derives deepdoc + instance id, never the model id', () => {
    setModels(ocrModels);
    render(<ParserImageForm engine="paddleocr" modelRef="cloud-b" />);

    fireEvent.click(screen.getByTestId('image-ocr-model'));
    fireEvent.click(screen.getByText('DeepDoc Built-in'));

    expect(screen.getByTestId('saved-values')).toHaveTextContent(
      '"parse_method":"deepdoc","layout_recognizer":"inst-deepdoc"',
    );
    expect(screen.getByTestId('saved-values')).not.toHaveTextContent(
      '"layout_recognizer":"deepdoc-model"',
    );
  });

  it('maps a stored DeepDoc instance id back to its tree node', () => {
    setModels(ocrModels);
    render(<ParserImageForm engine="deepdoc" modelRef="inst-deepdoc" />);

    expect(screen.getByTestId('image-ocr-model')).toHaveTextContent(
      'DeepDoc Built-in',
    );
  });

  it('keeps a deleted external model visible instead of switching engines', () => {
    setModels(ocrModels);
    render(<ParserImageForm engine="paddleocr" modelRef="deleted-model" />);

    expect(screen.getByTestId('image-ocr-model')).toHaveTextContent(
      'Missing: deleted-model',
    );
    expect(screen.getByTestId('saved-values')).toHaveTextContent(
      '"parse_method":"paddleocr","layout_recognizer":"deleted-model"',
    );
  });

  it('preserves the choice while OCR is off and restores the tree', () => {
    setModels(ocrModels);
    render(
      <ParserImageForm visionEnabled engine="paddleocr" modelRef="cloud-b" />,
    );

    fireEvent.click(screen.getByRole('switch'));
    expect(screen.queryByTestId('image-ocr-model')).not.toBeInTheDocument();
    expect(screen.getByTestId('saved-values')).toHaveTextContent(
      '"parse_method":"paddleocr","layout_recognizer":"cloud-b"',
    );

    fireEvent.click(screen.getByRole('switch'));
    expect(screen.getByTestId('image-ocr-model')).toHaveTextContent('Cloud B');
  });

  it('activates the focused model with Enter and persists the selection', () => {
    setModels(ocrModels);
    render(<ParserImageForm engine="paddleocr" modelRef="cloud-b" />);

    fireEvent.click(screen.getByTestId('image-ocr-model'));
    const selected = document.activeElement as HTMLElement;
    expect(selected.getAttribute('role')).toBe('treeitem');
    // Walk to an adjacent leaf (DeepDoc Built-in). Branch rows are also
    // treeitems, so move twice to skip the expanded DeepDoc provider row.
    fireEvent.keyDown(selected, { key: 'ArrowDown' });
    fireEvent.keyDown(document.activeElement as HTMLElement, {
      key: 'ArrowDown',
    });
    const moved = document.activeElement as HTMLElement;
    expect(moved).not.toBe(selected);
    expect(moved.getAttribute('role')).toBe('treeitem');
    expect(moved).toHaveTextContent('DeepDoc Built-in');

    // Enter must write the focused model through onChange -> form state.
    fireEvent.keyDown(moved, { key: 'Enter' });
    expect(screen.getByTestId('saved-values')).toHaveTextContent(
      '"parse_method":"deepdoc","layout_recognizer":"inst-deepdoc"',
    );
  });

  it('binds the tree to layout_recognizer so its validation error has a form item', () => {
    setModels(ocrModels);
    render(<ParserImageForm engine="paddleocr" modelRef="" />);

    expect(
      screen.getByTestId('form-item-setups.0.layout_recognizer'),
    ).toBeInTheDocument();
  });

  it('distinguishes an empty model list from a failed request', () => {
    render(<ParserImageForm />);
    expect(screen.getByRole('status')).toHaveTextContent(
      'flow.imageOcrNoModels',
    );
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('shows a request failure while keeping a cached selection', () => {
    setModels(ocrModels, true, true);
    render(<ParserImageForm engine="paddleocr" modelRef="cloud-b" />);

    expect(screen.getByRole('alert')).toHaveTextContent(
      'flow.imageOcrModelsError',
    );
    expect(screen.getByTestId('image-ocr-model')).toHaveTextContent('Cloud B');
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });

  it('keeps a built-in DeepDoc choice while the model request fails', () => {
    setModels([], true, true);
    render(<ParserImageForm engine="paddleocr" modelRef="deleted-model" />);

    // The stored external reference is preserved, not silently replaced.
    expect(screen.getByTestId('image-ocr-model')).toHaveTextContent(
      'Missing: deleted-model',
    );
    expect(screen.getByRole('alert')).toHaveTextContent(
      'flow.imageOcrModelsError',
    );

    fireEvent.click(screen.getByTestId('image-ocr-model'));
    fireEvent.click(screen.getByText('flow.imageOcrBuiltInEngine'));

    expect(screen.getByTestId('saved-values')).toHaveTextContent(
      '"parse_method":"deepdoc","layout_recognizer":""',
    );
  });

  it('does not inject a second DeepDoc node when one already exists', () => {
    setModels([
      ...ocrModels,
      addedModel({
        model_id: 'enrolled-deepdoc-token',
        name: 'Enrolled Built In',
        provider_name: 'DeepDoc',
        instance_name: 'Enrolled Built In',
      }),
    ]);
    render(<ParserImageForm />);
    fireEvent.click(screen.getByTestId('image-ocr-model'));

    expect(
      screen.queryByText('flow.imageOcrBuiltInEngine'),
    ).not.toBeInTheDocument();
    expect(screen.getAllByText('Enrolled Built In').length).toBeGreaterThan(0);
  });

  it('shows the parse_method validation error next to the OCR selector', async () => {
    setModels(ocrModels);
    render(
      <ParserImageForm
        engine="invalid"
        parseMethodError="Invalid image parsing engine"
      />,
    );

    fireEvent.click(screen.getByTestId('validate'));
    await waitFor(() =>
      expect(screen.getByRole('alert')).toHaveTextContent(
        'Invalid image parsing engine',
      ),
    );
  });

  it('shows the placeholder when no node is selected', () => {
    render(<ParserImageForm engine="paddleocr" modelRef="" />);
    expect(screen.getByTestId('image-ocr-model')).toHaveTextContent(
      'flow.imageOcrModelPlaceholder',
    );
  });

  it('shows the stored Mistral OCR provider under the standard name and keeps it searchable', () => {
    setModels([
      ...ocrModels,
      addedModel({
        model_id: 'mistral-legacy',
        name: 'legacy-model',
        provider_name: 'Mistral OCR',
        instance_name: 'Legacy',
      }),
    ]);
    render(<ParserImageForm />);
    fireEvent.click(screen.getByTestId('image-ocr-model'));

    expect(screen.getByText('Mistral')).toBeInTheDocument();
    expect(screen.queryByText('Mistral OCR')).not.toBeInTheDocument();

    fireEvent.change(screen.getByPlaceholderText('common.search'), {
      target: { value: 'Mistral OCR' },
    });
    expect(screen.getByText('Mistral')).toBeInTheDocument();
  });
});

describe('image OCR switch guard', () => {
  it('blocks turning OCR off while vision enhancement is off', () => {
    render(<ParserImageForm visionEnabled={false} ocrEnabled={true} />);

    fireEvent.click(screen.getByRole('switch'));

    expect(warningMock).toHaveBeenCalledWith('flow.imageTextSourceRequired');
    expect(screen.getByRole('switch')).toHaveAttribute('aria-checked', 'true');
  });

  it('allows turning OCR off while vision enhancement is on', () => {
    render(<ParserImageForm visionEnabled={true} ocrEnabled={true} />);

    fireEvent.click(screen.getByRole('switch'));

    expect(warningMock).not.toHaveBeenCalled();
    expect(screen.getByRole('switch')).toHaveAttribute('aria-checked', 'false');
  });

  it('always allows turning OCR on', () => {
    render(<ParserImageForm visionEnabled={false} ocrEnabled={false} />);

    fireEvent.click(screen.getByRole('switch'));

    expect(warningMock).not.toHaveBeenCalled();
    expect(screen.getByRole('switch')).toHaveAttribute('aria-checked', 'true');
  });
});

describe('per-image vision model control', () => {
  const fieldTestId = 'field-setups.0.image_vision_model_id';

  it('is hidden while OCR is on', () => {
    render(<ParserImageForm ocrEnabled={true} visionEnabled={true} />);
    expect(screen.queryByTestId(fieldTestId)).not.toBeInTheDocument();
  });

  it('appears when OCR is off and writes the model into the image setup', () => {
    render(<ParserImageForm ocrEnabled={false} visionEnabled={true} />);
    const input = screen.getByTestId(fieldTestId) as HTMLInputElement;
    expect(input).toBeInTheDocument();
    fireEvent.change(input, { target: { value: 'per-image@Provider' } });
    expect(screen.getByTestId('saved-values')).toHaveTextContent(
      '"image_vision_model_id":"per-image@Provider"',
    );
  });
});
