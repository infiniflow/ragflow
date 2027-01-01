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

import { act, fireEvent, screen } from '@testing-library/react';
import i18n from 'i18next';
import { initReactI18next } from 'react-i18next';
import { Modal } from './ui/modal/modal';
import { RadioGroup, RadioGroupItem } from './ui/radio-group';
import { Select, SelectTrigger, SelectValue } from './ui/select';

function Controls() {
  return (
    <>
      <RadioGroup>
        <RadioGroupItem value="one" aria-label="One" />
        <RadioGroupItem value="two" aria-label="Two" />
      </RadioGroup>
      <Select>
        <SelectTrigger aria-label="Choice">
          <SelectValue />
        </SelectTrigger>
      </Select>
    </>
  );
}

function expectDirection(dir: 'rtl' | 'ltr') {
  expect(screen.getByRole('radiogroup')).toHaveAttribute('dir', dir);
  expect(screen.getByRole('combobox')).toHaveAttribute('dir', dir);
}

beforeAll(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'fa',
    fallbackLng: 'en',
    resources: {
      en: { translation: { hello: 'Hello' } },
      fa: { translation: { hello: 'سلام' } },
    },
  });
});

beforeEach(async () => {
  await i18n.changeLanguage('fa');
});

afterEach(() => {
  act(() => Modal.hide());
});

test('Modal.show passes resolved direction to its independent React root', async () => {
  await act(async () => {
    Modal.show({
      visible: true,
      onVisibleChange: jest.fn(),
      title: 'Portal modal',
      children: <Controls />,
    });
  });
  expectDirection('rtl');
  await act(async () => {
    await i18n.changeLanguage('en');
  });
  expectDirection('ltr');
});

test.each(['warning', 'info', 'success', 'error', 'confirm'] as const)(
  'Modal.%s resolves direction and responds to locale changes',
  async (variant) => {
    await act(async () => {
      Modal[variant]({
        title: 'Static modal',
        content: <Controls />,
        cancelText: 'Cancel',
      });
    });
    try {
      expectDirection('rtl');
      await act(async () => {
        await i18n.changeLanguage('en');
      });
      expectDirection('ltr');
    } finally {
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    }
  },
);
