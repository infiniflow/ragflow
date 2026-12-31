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

import floor from 'lodash/floor';

const PixelPairPattern = /^(-?[\d.]+)px (-?[\d.]+)px$/;

export function getPptContentWidth(container: HTMLElement) {
  const style = getComputedStyle(container);
  const horizontalPadding =
    (parseFloat(style.paddingLeft) || 0) +
    (parseFloat(style.paddingRight) || 0);
  return floor(container.clientWidth - horizontalPadding);
}

function scalePixelPair(value: string, ratio: number) {
  const match = value.match(PixelPairPattern);
  if (!match) return value;
  return `${parseFloat(match[1]) * ratio}px ${parseFloat(match[2]) * ratio}px`;
}

/**
 * pptx-preview lays out every slide in native slide units inside layers scaled by
 * a single CSS transform. Rescaling those layers and the slide boxes produces the
 * same layout as re-parsing the file at a new width, with zero blank frames.
 */
export function rescalePptSlides(container: HTMLElement, targetWidth: number) {
  const wrapper = container.querySelector<HTMLElement>('.pptx-preview-wrapper');
  const firstSlide = container.querySelector<HTMLElement>(
    '.pptx-preview-slide-wrapper',
  );
  if (!wrapper || !firstSlide || targetWidth <= 0) return;

  const currentWidth = parseFloat(firstSlide.style.width);
  if (!currentWidth || currentWidth === targetWidth) return;
  const ratio = targetWidth / currentWidth;

  const previousScrollTop = container.scrollTop;
  wrapper.style.width = `${targetWidth}px`;

  for (const slide of container.querySelectorAll<HTMLElement>(
    '.pptx-preview-slide-wrapper',
  )) {
    slide.style.width = `${targetWidth}px`;
    slide.style.height = `${parseFloat(slide.style.height) * ratio}px`;

    const background = slide.querySelector<HTMLElement>('.slide-background');
    if (background) {
      background.style.backgroundSize = scalePixelPair(
        background.style.backgroundSize,
        ratio,
      );
      background.style.backgroundPosition = scalePixelPair(
        background.style.backgroundPosition,
        ratio,
      );
    }

    for (const layer of slide.querySelectorAll<HTMLElement>(
      '.slide-master-wrapper, .slide-layout-wrapper, .slide-wrapper',
    )) {
      const scaleMatch = layer.style.transform.match(/^scale\((.+)\)$/);
      if (scaleMatch) {
        layer.style.transform = `scale(${parseFloat(scaleMatch[1]) * ratio})`;
      }
    }
  }

  // Keep the same slide region in view as slide heights scale proportionally.
  container.scrollTop = previousScrollTop * ratio;
}
