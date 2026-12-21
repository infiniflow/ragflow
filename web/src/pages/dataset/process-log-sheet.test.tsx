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

import { fireEvent, render, screen } from '@testing-library/react';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/hooks/common-hooks', () => ({
  useTranslate: () => ({ t: (key: string) => key }),
}));

jest.mock('./ingestion-progress', () => ({
  useIngestionProgress: () => ({
    data: null,
    error: false,
    idle: false,
    loading: false,
  }),
  IngestionProgressSummary: () => null,
}));

import { TooltipProvider } from '@/components/ui/tooltip';
import { ProcessLogSheet } from './process-log-sheet';

const mockHandleClose = jest.fn();

describe('ProcessLogSheet', () => {
  beforeAll(() => {
    global.ResizeObserver = class {
      observe() {}
      unobserve() {}
      disconnect() {}
    };
  });

  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('shows the existing log content in a container-aligned sheet', async () => {
    const host = document.createElement('div');
    host.getBoundingClientRect = () =>
      ({
        top: 86,
        right: 1000,
        bottom: 700,
      }) as DOMRect;
    document.body.appendChild(host);

    render(
      <TooltipProvider>
        <ProcessLogSheet
          open
          onClose={mockHandleClose}
          container={host}
          title="File logs"
          logInfo={{
            fileName: 'doc.pdf',
            task: 'Parse',
            details: 'Parser completed',
          }}
        />
      </TooltipProvider>,
    );

    const dialog = await screen.findByRole('dialog', { name: 'File logs' });
    expect(dialog).toHaveStyle({ top: '86px', right: '0px' });
    expect(screen.getByText('doc.pdf')).toBeInTheDocument();
    expect(screen.getByText('Parse')).toBeInTheDocument();
    expect(screen.getByText('Parser completed')).toBeInTheDocument();
    expect(
      document.querySelector('.process-log-modal'),
    ).not.toBeInTheDocument();
    expect(document.querySelector('.fixed.inset-0')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(mockHandleClose).toHaveBeenCalledTimes(1);

    host.remove();
  });
});
