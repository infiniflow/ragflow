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
import { fireEvent, render, screen } from '@testing-library/react';
import { ChunkDetailEntry } from './chunk-detail-entry';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string) => key,
  }),
}));

const ChunkId = '0123456789abcdef0123456789abcdef';

const chunk = {
  available_int: 1,
  chunk_id: ChunkId,
  content_with_weight: 'chunk content',
  doc_id: 'doc-1',
  doc_name: 'doc.pdf',
  image_id: '',
  positions: [],
};

function renderEntry() {
  return render(
    <TooltipProvider>
      <ChunkDetailEntry chunk={chunk} />
    </TooltipProvider>,
  );
}

describe('ChunkDetailEntry', () => {
  it('renders the chunk id so it can be matched against retrieval results', () => {
    renderEntry();

    expect(screen.getByText(ChunkId)).toHaveAttribute('title', ChunkId);
  });

  it('copies the chunk id to the clipboard', () => {
    const execCommand = jest.fn().mockReturnValue(true);
    Object.defineProperty(document, 'execCommand', {
      configurable: true,
      value: execCommand,
    });

    renderEntry();

    fireEvent.click(screen.getByLabelText('chunk.copyChunkId'));

    expect(execCommand).toHaveBeenCalledWith('copy');
  });
});
