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
import { ReferenceImageList } from './reference-image-list';

let mockContainerWidth = 1080;
let mockCanScrollPrev = false;
let mockCanScrollNext = false;

jest.mock('@/components/image', () => ({
  __esModule: true,
  default: ({ id }: { id: string }) => <img alt={id} />,
  useDocumentImageUrl: () => '',
}));

jest.mock('@/components/file-icon', () => ({
  __esModule: true,
  default: () => null,
}));

jest.mock('@/components/pdf-drawer', () => ({
  __esModule: true,
  default: () => null,
}));

jest.mock('ahooks/lib/useSize', () => ({
  __esModule: true,
  default: () => ({ width: mockContainerWidth, height: 200 }),
}));

jest.mock('@/components/chunk-images', () => ({
  ChunkReferenceImages: () => null,
}));

jest.mock('@/hooks/common-hooks', () => ({
  useSetModalState: () => ({
    visible: false,
    showModal: jest.fn(),
    hideModal: jest.fn(),
  }),
}));

jest.mock('react-photo-view', () => ({
  PhotoProvider: ({ children }: { children?: React.ReactNode }) => (
    <div>{children}</div>
  ),
  PhotoView: ({ children }: { children?: React.ReactNode }) => (
    <div>{children}</div>
  ),
}));

jest.mock('@/components/ui/carousel', () => {
  const ReactLib = require('react');
  const fakeApi = {
    on: jest.fn(),
    off: jest.fn(),
    canScrollPrev: () => mockCanScrollPrev,
    canScrollNext: () => mockCanScrollNext,
  };
  return {
    Carousel: ({
      children,
      setApi,
    }: {
      children?: React.ReactNode;
      setApi?: (api: unknown) => void;
    }) => {
      ReactLib.useEffect(() => {
        setApi?.(fakeApi);
      }, [setApi]);
      return <div>{children}</div>;
    },
    CarouselContent: ({ children }: { children?: React.ReactNode }) => (
      <div>{children}</div>
    ),
    CarouselItem: ({
      children,
      style,
    }: {
      children?: React.ReactNode;
      style?: React.CSSProperties;
    }) => (
      <div data-testid="carousel-item" style={style}>
        {children}
      </div>
    ),
    CarouselPrevious: ({ className }: { className?: string }) => (
      <button data-testid="carousel-previous" className={className} />
    ),
    CarouselNext: ({ className }: { className?: string }) => (
      <button data-testid="carousel-next" className={className} />
    ),
  };
});

function renderImages(count: number) {
  const referenceChunks = Array.from({ length: count }, (_, i) => ({
    id: `c-${i}`,
    image_id: `img-${i}`,
    document_id: 'doc-1',
    document_name: 'doc.pdf',
  })) as never;
  const messageContent = Array.from({ length: count }, (_, i) => `[${i}]`).join(
    ' ',
  );
  return render(
    <ReferenceImageList
      referenceChunks={referenceChunks}
      messageContent={messageContent}
    />,
  );
}

describe('ReferenceImageList carousel', () => {
  beforeEach(() => {
    mockContainerWidth = 1080;
    mockCanScrollPrev = false;
    mockCanScrollNext = false;
  });

  it('hides arrows and doubles card width up to basis-1/3 when few images fit in a wide container', () => {
    renderImages(2);
    const items = screen.getAllByTestId('carousel-item');
    expect(items).toHaveLength(2);
    expect(parseFloat(items[0].style.flexBasis)).toBeCloseTo(100 / 3, 4);
    expect(screen.queryByTestId('carousel-previous')).toBeNull();
    expect(screen.queryByTestId('carousel-next')).toBeNull();
  });

  it('shares row width up to fitting size when count exceeds 2x capacity', () => {
    renderImages(5);
    const items = screen.getAllByTestId('carousel-item');
    expect(parseFloat(items[0].style.flexBasis)).toBeCloseTo(20, 4);
    expect(screen.queryByTestId('carousel-next')).toBeNull();
  });

  it('keeps default card width and shows reachable arrows when images overflow', () => {
    mockCanScrollNext = true;
    renderImages(8);
    const items = screen.getAllByTestId('carousel-item');
    expect(parseFloat(items[0].style.flexBasis)).toBeCloseTo(100 / 6, 4);
    const prev = screen.getByTestId('carousel-previous');
    const next = screen.getByTestId('carousel-next');
    expect(prev.className).toContain('-left-3');
    expect(next.className).toContain('-right-3');
    expect(next.className).not.toContain('-right-12');
  });

  it('uses full width with visible arrows on narrow containers', () => {
    mockContainerWidth = 340;
    mockCanScrollNext = true;
    renderImages(2);
    const items = screen.getAllByTestId('carousel-item');
    expect(parseFloat(items[0].style.flexBasis)).toBeCloseTo(100, 4);
    expect(screen.getByTestId('carousel-next').className).toContain('-right-3');
  });
});
