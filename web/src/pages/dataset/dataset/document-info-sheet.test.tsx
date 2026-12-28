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

const mockFormatFileSize = jest.fn();
const mockFormatDate = jest.fn();
const mockHandleClose = jest.fn();

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/utils/common-util', () => ({
  formatFileSize: (...args: unknown[]) => mockFormatFileSize(...args),
}));

jest.mock('@/utils/date', () => ({
  formatDate: (...args: unknown[]) => mockFormatDate(...args),
}));

import { DocumentInfoSheet } from './document-info-sheet';

const documentRecord = {
  id: 'doc-1',
  dataset_id: 'dataset-1',
  name: 'doc.pdf',
  type: 'document',
  status: '1',
  size: 100,
  create_time: 1000,
  update_time: 2000,
};

describe('DocumentInfoSheet', () => {
  beforeAll(() => {
    global.ResizeObserver = class {
      observe() {}
      unobserve() {}
      disconnect() {}
    };
  });

  beforeEach(() => {
    jest.clearAllMocks();
    mockFormatFileSize.mockReturnValue('100 B');
    mockFormatDate.mockImplementation((value) => `formatted date: ${value}`);
  });

  it('aligns document details to the table container without an overlay', async () => {
    const host = document.createElement('div');
    host.getBoundingClientRect = () =>
      ({
        top: 86,
        right: 1000,
        bottom: 700,
      }) as DOMRect;
    document.body.appendChild(host);

    render(
      <DocumentInfoSheet
        document={documentRecord as any}
        container={host}
        onClose={mockHandleClose}
      />,
    );

    const dialog = await screen.findByRole('dialog');
    expect(host).not.toContainElement(dialog);
    expect(dialog).toHaveClass('fixed', 'right-0', 'h-auto');
    expect(dialog).toHaveStyle({
      top: '86px',
      right: '0px',
      bottom: `${window.innerHeight - 700}px`,
    });
    expect(document.querySelector('.fixed.inset-0')).not.toBeInTheDocument();
    expect(screen.getByText('knowledgeDetails.info')).toBeInTheDocument();
    expect(screen.getByText('doc.pdf')).toBeInTheDocument();
    expect(screen.getByText('100 B')).toBeInTheDocument();
    expect(screen.getByText('document')).toBeInTheDocument();
    expect(screen.getByText('formatted date: 1000')).toBeInTheDocument();
    expect(screen.getByText('formatted date: 2000')).toBeInTheDocument();

    fireEvent.pointerDown(document.body);
    fireEvent.focusIn(document.body);
    expect(mockHandleClose).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(mockHandleClose).toHaveBeenCalledTimes(1);

    host.remove();
  });
});
