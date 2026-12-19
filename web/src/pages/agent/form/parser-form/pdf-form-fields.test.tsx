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
import { FileType } from '@/constants/file';
import { PdfFormFields } from './pdf-form-fields';

jest.mock('@/components/layout-recognize-form-field', () => ({
  ParseDocumentType: {
    DeepDOC: 'DeepDOC',
    PlainText: 'Plain Text',
    TCADPParser: 'TCADP Parser',
  },
}));

jest.mock('./common-form-fields', () => ({
  TwoColumnCheckFormField: () => <span>multi column</span>,
  RmdirFormField: () => <span>remove toc</span>,
  RemoveHeaderFooterFormField: () => <span>remove header footer</span>,
  ParserMethodFormField: () => <span>parser method</span>,
  LanguageFormField: () => <span>language</span>,
  TcadpFormFields: () => null,
}));

jest.mock('./use-set-initial-language', () => ({
  useSetInitialLanguage: () => {},
}));

jest.mock('./dynamic-page-range', () => ({ DynamicPageRange: () => null }));

function Fixture({ parseMethod }: { parseMethod?: string }) {
  const form = useForm({
    defaultValues: {
      setups: [{ fileFormat: FileType.PDF, parse_method: parseMethod }],
    },
  });
  return (
    <FormProvider {...form}>
      <PdfFormFields prefix="setups.0" />
    </FormProvider>
  );
}

describe('PdfFormFields language control', () => {
  it('hides the language field for the canonical DeepDoc method', () => {
    render(<Fixture parseMethod="deepdoc" />);
    expect(screen.queryByText('language')).not.toBeInTheDocument();
  });

  it('keeps the language field for other parsers', () => {
    render(<Fixture parseMethod="Docling" />);
    expect(screen.getByText('language')).toBeInTheDocument();
  });
});

describe('PdfFormFields DeepDoc-only controls', () => {
  it.each([['deepdoc'], ['DeepDOC'], [''], [undefined]])(
    'offers multi-column, TOC and header/footer switches for DeepDoc (%p)',
    (parseMethod) => {
      render(<Fixture parseMethod={parseMethod} />);
      expect(screen.getByText('multi column')).toBeInTheDocument();
      expect(screen.getByText('remove toc')).toBeInTheDocument();
      expect(screen.getByText('remove header footer')).toBeInTheDocument();
    },
  );

  it.each([
    ['Plain Text'],
    ['mineru'],
    ['Docling'],
    ['OpenDataLoader'],
    ['somark'],
    ['TCADP Parser'],
    ['MonkeyOCRv2'],
    ['some-vlm@OpenAI'],
  ])('hides the no-op switches for %p', (parseMethod) => {
    render(<Fixture parseMethod={parseMethod} />);
    expect(screen.queryByText('multi column')).not.toBeInTheDocument();
    expect(screen.queryByText('remove toc')).not.toBeInTheDocument();
    expect(screen.queryByText('remove header footer')).not.toBeInTheDocument();
  });
});
