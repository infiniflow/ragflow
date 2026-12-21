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
import { TooltipProvider } from '@/components/ui/tooltip';
import English from '@/locales/en';
import Portuguese from '@/locales/pt-br';
import { LanguageFormField } from '@/pages/agent/form/parser-form/common-form-fields';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { createInstance } from 'i18next';
import { useForm } from 'react-hook-form';
import { I18nextProvider } from 'react-i18next';
import { CrossLanguageFormField } from './cross-language-form-field';

jest.mock('@/pages/agent/context', () => ({
  useOwnerTenantId: () => 'tenant-1',
}));

beforeAll(() => {
  global.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  Element.prototype.scrollIntoView = () => {};
});

/**
 * Creates an isolated i18n instance for the requested locale so tests do not
 * share language state, using English as the fallback for untranslated labels.
 */
async function createWrapper(language: string) {
  const i18n = createInstance();
  await i18n.init({
    lng: language,
    fallbackLng: 'en',
    resources: { en: English, 'pt-BR': Portuguese },
    interpolation: { escapeValue: false },
  });
  /** Supplies the translation and tooltip contexts required by the field. */
  function Wrapper({ children }: { children?: import('react').ReactNode }) {
    return (
      <I18nextProvider i18n={i18n}>
        <TooltipProvider>{children}</TooltipProvider>
      </I18nextProvider>
    );
  }
  return Wrapper;
}

/**
 * Exposes live form values for either the nested prompt field or an explicit
 * top-level field, starting with English selected to check selection retention.
 */
function Harness({ name }: { name?: string }) {
  const form = useForm({
    defaultValues: {
      cross_languages: ['English'],
      prompt_config: { cross_languages: ['English'] },
    },
  });
  const values = form.watch(
    name ? 'cross_languages' : 'prompt_config.cross_languages',
  );
  return (
    <Form {...form}>
      <CrossLanguageFormField name={name} />
      <output data-testid="languages">{JSON.stringify(values)}</output>
    </Form>
  );
}

/** Renders the same language field used in the PDF parser settings. */
function ParserHarness() {
  const form = useForm({ defaultValues: { setups: [{ lang: 'English' }] } });
  const language = form.watch('setups.0.lang');
  return (
    <Form {...form}>
      <LanguageFormField prefix="setups.0" />
      <output data-testid="ocr-language">{language}</output>
    </Form>
  );
}

describe('cross-language Portuguese support', () => {
  it('keeps Portuguese out of the PDF OCR picker without changing saved language values', async () => {
    const wrapper = await createWrapper('en');
    render(<ParserHarness />, { wrapper });

    fireEvent.click(screen.getByRole('combobox'));
    expect(
      screen.queryByRole('option', { name: 'Portuguese' }),
    ).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('option', { name: 'Chinese' }));
    expect(screen.getByTestId('ocr-language')).toHaveTextContent('Chinese');
  });

  it('preserves Slovak and Czech alongside Portuguese after merging upstream', async () => {
    const wrapper = await createWrapper('en');
    render(<Harness />, { wrapper });
    fireEvent.click(screen.getByRole('button', { name: 'English' }));
    for (const name of ['Slovak', 'Czech', 'Portuguese']) {
      expect(
        screen.getByRole('option', { name, exact: true }),
      ).toBeInTheDocument();
    }
  });

  it('selects the English Portuguese label without changing the submitted value', async () => {
    const wrapper = await createWrapper('en');
    render(<Harness />, { wrapper });
    fireEvent.click(screen.getByRole('button', { name: 'English' }));
    fireEvent.click(screen.getByRole('option', { name: 'Portuguese' }));
    expect(screen.getByTestId('languages')).toHaveTextContent(
      '["English","Portuguese"]',
    );
  });

  it.each([undefined, 'cross_languages'])(
    'selects and deselects Portuguese without changing English for field %s',
    async (name) => {
      const wrapper = await createWrapper('pt-BR');
      render(<Harness name={name} />, { wrapper });
      const trigger = screen.getByRole('button', { name: 'Inglês' });
      fireEvent.click(trigger);
      fireEvent.click(screen.getByRole('option', { name: 'Português' }));
      expect(screen.getByTestId('languages')).toHaveTextContent(
        '["English","Portuguese"]',
      );
      expect(within(trigger).getByText('Português')).toBeInTheDocument();
      fireEvent.click(screen.getByRole('option', { name: 'Português' }));
      expect(screen.getByTestId('languages')).toHaveTextContent('["English"]');
    },
  );
});
