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

export type BannerLocalizedText = {
  zh: string;
  en: string;
};

export type HomeBannerSlide = {
  id: string;
  image?: string;
  title: BannerLocalizedText;
  description: BannerLocalizedText;
};

const HomeBannerBaseUrl = import.meta.env.BASE_URL || '/';

export function buildHomeBannerAssetUrl(assetPath: string) {
  return `${HomeBannerBaseUrl}${assetPath.replace(/^\/+/, '')}`;
}

function isLocalizedText(value: unknown): value is BannerLocalizedText {
  if (!value || typeof value !== 'object') return false;

  const text = value as Record<string, unknown>;
  return typeof text.zh === 'string' && typeof text.en === 'string';
}

export function parseHomeBannerSlides(payload: unknown): HomeBannerSlide[] {
  if (!payload || typeof payload !== 'object') return [];

  const slides = (payload as { slides?: unknown }).slides;
  if (!Array.isArray(slides)) return [];

  return slides.filter((slide): slide is HomeBannerSlide => {
    if (!slide || typeof slide !== 'object') return false;

    const candidate = slide as Record<string, unknown>;
    return (
      typeof candidate.id === 'string' &&
      candidate.id.length > 0 &&
      (candidate.image === undefined ||
        (typeof candidate.image === 'string' && candidate.image.length > 0)) &&
      isLocalizedText(candidate.title) &&
      isLocalizedText(candidate.description)
    );
  });
}
