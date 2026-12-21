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

import { fireEvent, render, screen } from '@testing-library/react';
import { FormProvider, useForm } from 'react-hook-form';
import message from '@/components/ui/message';
import { FileType } from '@/constants/file';
import { VisionEnhancementFormFields } from './vision-form-fields';

jest.mock('@/hooks/use-llm-request', () => ({
  useFetchDefaultModelDictionary: () => ({ img2txt_id: 'model-A' }),
}));

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { warning: jest.fn() },
}));

jest.mock('../../context', () => ({ useResourceTenantId: () => 'tenant-1' }));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/components/ragflow-form', () => ({
  RAGFlowFormItem: ({ name, children }: any) => {
    const {
      Controller,
      useFormContext,
    }: typeof import('react-hook-form') = require('react-hook-form');
    const { control } = useFormContext();
    return (
      <Controller
        name={name}
        control={control}
        render={({ field }) =>
          typeof children === 'function' ? children(field) : children
        }
      />
    );
  },
}));

jest.mock('@/components/model-tree-select', () => ({
  ModelTypeMap: { img2txt_id: ['image2text'] },
  ModelTreeSelectFormField: ({ name }: any) => {
    const {
      Controller,
      useFormContext,
    }: typeof import('react-hook-form') = require('react-hook-form');
    const { control } = useFormContext();
    return (
      <Controller
        name={name}
        control={control}
        render={({ field }) => (
          <select aria-label="Vision model" {...field}>
            <option value="">Default</option>
            <option value="model-A">A</option>
            <option value="model-B">B</option>
          </select>
        )}
      />
    );
  },
}));

jest.mock('@/components/originui/select-with-search', () => ({
  SelectWithSearch: ({ value, onChange, options, placeholder }: any) => (
    <select
      aria-label="Description language"
      value={value ?? ''}
      onChange={(event) => onChange?.(event.target.value)}
    >
      <option value="">{placeholder}</option>
      {options.map((option: any) => (
        <option key={option.value} value={option.value}>
          {option.label}
        </option>
      ))}
    </select>
  ),
}));

function ParserVisionForm({ model = '' }: { model?: string }) {
  const form = useForm({
    defaultValues: {
      enable_vision_enhancement: false,
      vlm: { llm_id: model, system_prompt: '' },
    },
  });
  return (
    <FormProvider {...form}>
      <VisionEnhancementFormFields />
    </FormProvider>
  );
}

describe('global vision model selection', () => {
  it('offers the shared language and prompt only while enhancement is on', () => {
    render(<ParserVisionForm />);
    expect(
      screen.queryByPlaceholderText('flow.systemPromptPlaceholder'),
    ).toBeNull();
    expect(screen.queryByLabelText('Description language')).toBeNull();

    fireEvent.click(screen.getByRole('switch'));

    expect(
      screen.getByPlaceholderText('flow.systemPromptPlaceholder'),
    ).toBeInTheDocument();
    // Empty means follow the knowledge base language; the user can override it
    // when they want captions in a different language.
    expect(screen.getByLabelText('Description language')).toHaveValue('');
  });

  it('stores an explicit description language', () => {
    render(<ParserVisionForm />);
    fireEvent.click(screen.getByRole('switch'));

    const language = screen.getByLabelText('Description language');
    fireEvent.change(language, { target: { value: 'Japanese' } });

    expect(language).toHaveValue('Japanese');
  });

  it('selects default A on first enable and preserves user-selected B across toggles', () => {
    render(<ParserVisionForm />);
    fireEvent.click(screen.getByRole('switch'));
    expect(screen.getByLabelText('Vision model')).toHaveValue('model-A');

    fireEvent.change(screen.getByLabelText('Vision model'), {
      target: { value: 'model-B' },
    });
    fireEvent.click(screen.getByRole('switch'));
    expect(screen.queryByLabelText('Vision model')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('switch'));
    expect(screen.getByLabelText('Vision model')).toHaveValue('model-B');
  });

  it('keeps saved model B when enhancement is enabled again', () => {
    render(<ParserVisionForm model="model-B" />);
    fireEvent.click(screen.getByRole('switch'));
    expect(screen.getByLabelText('Vision model')).toHaveValue('model-B');
  });
});

const visionWarningMock = message.warning as jest.Mock;

function ParserVisionFormWithImage({
  ocrEnabled = false,
}: {
  ocrEnabled?: boolean;
}) {
  const form = useForm({
    defaultValues: {
      enable_vision_enhancement: true,
      vlm: { llm_id: 'model-B', system_prompt: '' },
      setups: [{ fileFormat: FileType.Image, ocr_enabled: ocrEnabled }],
    },
  });
  return (
    <FormProvider {...form}>
      <VisionEnhancementFormFields />
    </FormProvider>
  );
}

describe('vision enhancement switch guard', () => {
  beforeEach(() => {
    visionWarningMock.mockClear();
  });

  it('blocks turning enhancement off while image OCR is off', () => {
    render(<ParserVisionFormWithImage ocrEnabled={false} />);

    fireEvent.click(screen.getByRole('switch'));

    expect(visionWarningMock).toHaveBeenCalledWith(
      'flow.imageTextSourceRequired',
    );
    // Still on: the model and prompt fields stay visible.
    expect(screen.getByLabelText('Vision model')).toBeInTheDocument();
  });

  it('allows turning enhancement off while image OCR is on', () => {
    render(<ParserVisionFormWithImage ocrEnabled={true} />);

    fireEvent.click(screen.getByRole('switch'));

    expect(visionWarningMock).not.toHaveBeenCalled();
    expect(screen.queryByLabelText('Vision model')).not.toBeInTheDocument();
  });
});
