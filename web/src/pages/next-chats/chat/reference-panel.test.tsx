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

import { TooltipProvider } from '@/components/ui/tooltip';
import {
  fireEvent,
  render,
  screen,
  waitForElementToBeRemoved,
} from '@testing-library/react';
import { AnimatePresence } from 'motion/react';
import { useRef, useState } from 'react';
import { ResizablePanel, ResizablePanelGroup } from '@/components/ui/resizable';
import { ChatReferencePanel, ResizableReferencePanel } from './reference-panel';

const mockSetWidthAndHeight = jest.fn();
const mockHighlights = [{ page: 1, rects: [[0, 0, 10, 10]] }];

jest.mock('@/hooks/use-document-request', () => ({
  useGetDocumentUrl: () => (id: string) => `https://docs.local/${id}`,
  useGetChunkHighlights: () => ({
    highlights: mockHighlights,
    setWidthAndHeight: mockSetWidthAndHeight,
  }),
}));

jest.mock('@/components/document-preview', () => {
  function MockDocumentPreview(props: {
    url?: string;
    fileType?: string;
    pdfScaleValue?: string;
    highlights?: unknown[];
    positions?: number[][];
  }) {
    return (
      <div
        data-testid="mock-document-preview"
        data-url={props.url}
        data-file-type={props.fileType}
        data-scale={props.pdfScaleValue}
        data-highlight-count={props.highlights?.length ?? 0}
        data-positions-count={props.positions?.length ?? 0}
      />
    );
  }
  return MockDocumentPreview;
});

const reference = {
  documentId: 'doc-123',
  chunk: {
    id: 'chunk-1',
    document_id: 'doc-123',
    document_name: '白皮书.pdf',
    positions: [[1, 2, 3, 4]],
  } as unknown as import('@/interfaces/database/chat').IReferenceChunk,
};

describe('ChatReferencePanel', () => {
  it('renders file preview with PDF highlight props and closes on button click', () => {
    const onClose = jest.fn();
    render(
      <TooltipProvider>
        <ChatReferencePanel reference={reference} onClose={onClose} />
      </TooltipProvider>,
    );

    expect(screen.getByTestId('chat-reference-panel')).toHaveClass(
      'min-w-[400px]',
    );
    expect(screen.getByText('白皮书.pdf')).toBeInTheDocument();
    const preview = screen.getByTestId('mock-document-preview');
    expect(preview).toHaveAttribute('data-url', 'https://docs.local/doc-123');
    expect(preview).toHaveAttribute('data-file-type', 'pdf');
    expect(preview).toHaveAttribute('data-scale', 'page-width');
    expect(preview).toHaveAttribute('data-highlight-count', '1');
    expect(preview).toHaveAttribute('data-positions-count', '1');

    fireEvent.click(screen.getByTestId('chat-reference-panel-close'));
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});

function SplitHarness() {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const [isOpen, setIsOpen] = useState(true);
  return (
    <TooltipProvider>
      <button type="button" onClick={() => setIsOpen(false)}>
        Hide panel
      </button>
      <div ref={containerRef} className="flex w-[1000px]">
        <ResizablePanelGroup direction="horizontal">
          <ResizablePanel>
            <div data-testid="chat-side">chat</div>
          </ResizablePanel>
          <AnimatePresence initial={false}>
            {isOpen ? (
              <ResizableReferencePanel
                key="reference-panel"
                reference={reference}
                defaultSize={33}
                minSize={33}
                maxSize={66}
                containerRef={containerRef}
                onClose={() => setIsOpen(false)}
              />
            ) : null}
          </AnimatePresence>
        </ResizablePanelGroup>
      </div>
    </TooltipProvider>
  );
}

describe('ResizableReferencePanel', () => {
  it('keeps the panel mounted while closing and removes it after exit animation', async () => {
    render(<SplitHarness />);

    expect(screen.getByTestId('chat-reference-panel')).toBeInTheDocument();

    fireEvent.click(screen.getByText('Hide panel'));

    expect(screen.getByTestId('chat-reference-panel')).toBeInTheDocument();
    await waitForElementToBeRemoved(() =>
      screen.queryByTestId('chat-reference-panel'),
    );
    expect(screen.getByTestId('chat-side')).toBeInTheDocument();
    expect(screen.queryByRole('separator')).not.toBeInTheDocument();
  });
});
