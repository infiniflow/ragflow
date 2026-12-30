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

import { act, render, screen } from '@testing-library/react';
import { createInstance } from 'i18next';
import { useEffect } from 'react';
import { I18nextProvider } from 'react-i18next';
import { PersianDirectionProvider } from './persian-direction-provider';
import { RadioGroup, RadioGroupItem } from './ui/radio-group';
import { Select, SelectTrigger, SelectValue } from './ui/select';
import { Tabs, TabsList, TabsTrigger } from './ui/tabs';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from './ui/dropdown-menu';

function Controls({ dir }: { dir?: 'rtl' | 'ltr' }) {
  return (
    <>
      <Tabs defaultValue="one" data-testid="tabs-root" dir={dir}>
        <TabsList>
          <TabsTrigger value="one">One</TabsTrigger>
          <TabsTrigger value="two">Two</TabsTrigger>
        </TabsList>
      </Tabs>
      <RadioGroup dir={dir}>
        <RadioGroupItem value="a" aria-label="A" />
      </RadioGroup>
      <Select dir={dir}>
        <SelectTrigger aria-label="Choice">
          <SelectValue />
        </SelectTrigger>
      </Select>
    </>
  );
}

async function instance() {
  const i18n = createInstance();
  await i18n.init({
    lng: 'en',
    fallbackLng: 'en',
    resources: { en: { translation: { hello: 'Hello' } } },
  });
  return i18n;
}

function expectDirection(dir: 'rtl' | 'ltr') {
  expect(screen.getByTestId('tabs-root')).toHaveAttribute('dir', dir);
  expect(screen.getByRole('radiogroup')).toHaveAttribute('dir', dir);
  expect(screen.getByRole('combobox')).toHaveAttribute('dir', dir);
}

describe('Persian direction provider', () => {
  test('propagates resolved direction, fallback and switching back', async () => {
    const i18n = await instance();
    render(
      <I18nextProvider i18n={i18n}>
        <PersianDirectionProvider>
          <Controls />
        </PersianDirectionProvider>
      </I18nextProvider>,
    );
    expectDirection('ltr');
    await act(async () => {
      await i18n.changeLanguage('fa');
    });
    expect(i18n.resolvedLanguage).toBe('en');
    expectDirection('ltr');

    i18n.addResourceBundle('fa', 'translation', { hello: 'سلام' });
    await act(async () => {
      await i18n.changeLanguage('fa');
    });
    expectDirection('rtl');

    await act(async () => {
      await i18n.changeLanguage('en');
    });
    expectDirection('ltr');
  });

  test('reconciles direction after a child changes locale on mount', async () => {
    const i18n = await instance();
    i18n.addResourceBundle('fa', 'translation', { hello: 'سلام' });
    await i18n.changeLanguage('fa');

    function SwitchOnMount() {
      useEffect(() => {
        void i18n.changeLanguage('en');
      }, []);

      return <Controls />;
    }

    render(
      <I18nextProvider i18n={i18n}>
        <PersianDirectionProvider>
          <SwitchOnMount />
        </PersianDirectionProvider>
      </I18nextProvider>,
    );

    expect(i18n.resolvedLanguage).toBe('en');
    expectDirection('ltr');
  });

  test('keeps explicit LTR overrides within Persian pages', async () => {
    const i18n = await instance();
    i18n.addResourceBundle('fa', 'translation', { hello: 'سلام' });
    await i18n.changeLanguage('fa');
    render(
      <I18nextProvider i18n={i18n}>
        <PersianDirectionProvider>
          <Controls dir="ltr" />
        </PersianDirectionProvider>
      </I18nextProvider>,
    );
    expectDirection('ltr');
  });

  test.each([undefined, 'ltr'] as const)(
    'propagates direction to portalled menus with override %s',
    async (dir) => {
      const i18n = await instance();
      i18n.addResourceBundle('fa', 'translation', { hello: 'سلام' });
      await i18n.changeLanguage('fa');
      render(
        <I18nextProvider i18n={i18n}>
          <PersianDirectionProvider>
            <DropdownMenu open modal={false} dir={dir}>
              <DropdownMenuTrigger>Menu</DropdownMenuTrigger>
              <DropdownMenuContent>
                <DropdownMenuItem>Item</DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </PersianDirectionProvider>
        </I18nextProvider>,
      );
      expect(await screen.findByRole('menu')).toHaveAttribute(
        'dir',
        dir ?? 'rtl',
      );
    },
  );
});
