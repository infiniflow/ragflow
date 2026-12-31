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

import { render, waitFor } from '@testing-library/react';
import { PptPreviewer } from './index';

const mockRequest = jest.fn();
const mockPreview = jest.fn();
const mockInit = jest.fn();

jest.mock('@/utils/request', () => ({
  __esModule: true,
  default: (...args: unknown[]) => mockRequest(...args),
}));

jest.mock('pptx-preview', () => ({
  init: (...args: unknown[]) => mockInit(...args),
}));

let mockObservedWidth = 600;
jest.mock('ahooks', () => ({
  ...jest.requireActual('ahooks'),
  useSize: () => ({ width: mockObservedWidth, height: 800 }),
}));

let mockContainerWidth = 600;

describe('PptPreviewer', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockObservedWidth = 600;
    mockContainerWidth = 600;

    Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
      configurable: true,
      get() {
        return this.classList?.contains('ppt-previewer')
          ? mockContainerWidth
          : 0;
      },
    });

    mockRequest.mockResolvedValue({
      data: { arrayBuffer: () => Promise.resolve(new ArrayBuffer(16)) },
    });
    mockInit.mockImplementation((container: HTMLElement) => {
      const wrapper = document.createElement('div');
      wrapper.className = 'pptx-preview-wrapper';
      container.appendChild(wrapper);
      return {
        preview: mockPreview.mockImplementation(() => {
          const slide = document.createElement('div');
          slide.className = 'pptx-preview-slide-wrapper';
          slide.style.width = '600px';
          slide.style.height = '300px';

          const background = document.createElement('div');
          background.className = 'slide-background';
          background.style.backgroundSize = '600px 300px';
          background.style.backgroundPosition = '10px 20px';
          slide.appendChild(background);

          const layer = document.createElement('div');
          layer.className = 'slide-wrapper';
          layer.style.transform = 'scale(0.5)';
          slide.appendChild(layer);

          wrapper.appendChild(slide);
          return Promise.resolve();
        }),
        destroy: jest.fn(),
      };
    });
  });

  afterEach(() => {
    delete (HTMLElement.prototype as { clientWidth?: number }).clientWidth;
  });

  it('rescales slides in place on container resize without re-parsing or blanking', async () => {
    const { container, rerender } = render(
      <PptPreviewer url="/preview/pptx/1" className="h-full w-full" />,
    );

    await waitFor(() => {
      expect(
        container.querySelectorAll('.pptx-preview-slide-wrapper'),
      ).toHaveLength(1);
    });
    expect(mockInit).toHaveBeenCalledTimes(1);
    expect(mockInit.mock.calls[0][1]).toEqual({ width: 600, mode: 'list' });

    const slideNode = container.querySelector('.pptx-preview-slide-wrapper');
    const scrollContainer = container.querySelector(
      '.ppt-previewer',
    ) as HTMLDivElement;
    scrollContainer.scrollTop = 200;

    mockContainerWidth = 450;
    mockObservedWidth = 450;
    rerender(<PptPreviewer url="/preview/pptx/1" className="h-full w-full" />);
    mockContainerWidth = 300;
    mockObservedWidth = 300;
    rerender(<PptPreviewer url="/preview/pptx/1" className="h-full w-full" />);

    // Original DOM node stays mounted the whole time; no re-init or refetch.
    expect(container.querySelector('.pptx-preview-slide-wrapper')).toBe(
      slideNode,
    );
    expect(mockInit).toHaveBeenCalledTimes(1);
    expect(mockPreview).toHaveBeenCalledTimes(1);
    expect(mockRequest).toHaveBeenCalledTimes(1);

    expect(slideNode?.getAttribute('style')).toContain('width: 300px');
    expect(slideNode?.getAttribute('style')).toContain('height: 150px');
    const layer = slideNode?.querySelector('.slide-wrapper') as HTMLElement;
    expect(layer.style.transform).toBe('scale(0.25)');
    const background = slideNode?.querySelector(
      '.slide-background',
    ) as HTMLElement;
    expect(background.style.backgroundSize).toBe('300px 150px');
    expect(background.style.backgroundPosition).toBe('5px 10px');
    expect(scrollContainer.scrollTop).toBe(100);
  });
});
