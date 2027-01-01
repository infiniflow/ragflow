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

import { persianDirection } from '@/utils/persian-direction';
import { useTranslation } from 'react-i18next';
import { BannerCarousel } from './banner-carousel';

export function NextBanner() {
  const { t, i18n } = useTranslation();
  const direction = persianDirection(i18n.resolvedLanguage);

  return (
    <div className="space-y-6">
      <h1
        className={`text-5xl leading-normal ${direction === 'rtl' ? 'text-start' : 'text-left'}`}
        dir={i18n.language?.startsWith('ar') ? 'rtl' : direction}
      >
        <span className="font-normal text-text-primary">
          {t('header.welcome')}{' '}
        </span>
        <span className="bg-accent-gradient bg-clip-text font-bold text-transparent">
          RAGFlow
        </span>
      </h1>
      <BannerCarousel />
    </div>
  );
}
