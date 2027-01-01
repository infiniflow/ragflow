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
import { createInstance } from 'i18next';
import { I18nextProvider } from 'react-i18next';
import { NextBanner } from './banner';

jest.mock('./banner-carousel', () => ({ BannerCarousel: () => null }));

test.each([
  ['fa', 'rtl', 'text-start'],
  ['en', 'ltr', 'text-left'],
  ['ar', 'rtl', 'text-left'],
  ['fa-IR', 'rtl', 'text-start'],
] as const)(
  'sets the welcome heading direction for %s',
  async (language, direction, alignment) => {
    const i18n = createInstance();
    await i18n.init({
      lng: language,
      fallbackLng: 'en',
      resources: {
        fa: { translation: { header: { welcome: 'خوش آمدید به' } } },
        en: { translation: { header: { welcome: 'Welcome to' } } },
        ar: { translation: { header: { welcome: 'مرحبًا بك في' } } },
      },
    });
    render(
      <I18nextProvider i18n={i18n}>
        <NextBanner />
      </I18nextProvider>,
    );
    const heading = screen.getByRole('heading', { level: 1 });
    expect(heading).toHaveAttribute('dir', direction);
    expect(heading).toHaveClass(alignment);
  },
);
