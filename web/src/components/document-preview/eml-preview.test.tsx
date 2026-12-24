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
import { EmlPreviewer } from './eml-preview';

const mockUsePreviewFile = jest.fn();
const mockTranslate = (key: string, options?: { count?: number }) =>
  options?.count === undefined ? key : `${key}:${options.count}`;

jest.mock('./use-preview-file', () => ({
  usePreviewFile: () => mockUsePreviewFile(),
}));

jest.mock('@/utils/file-util', () => ({
  decodeBlobText: jest.fn(),
  formatBytes: (bytes: number) => `${bytes} bytes`,
}));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: mockTranslate }),
}));

function emailBuffer(content: string): ArrayBuffer {
  return new TextEncoder().encode(content).buffer as ArrayBuffer;
}

describe('EmlPreviewer', () => {
  beforeEach(() => {
    mockUsePreviewFile.mockReset();
  });

  it('renders parsed headers, plain text and attachment metadata', async () => {
    mockUsePreviewFile.mockReturnValue({
      data: emailBuffer(
        [
          'From: "Sender" <sender@example.com>',
          'To: review@example.invalid',
          'Subject: Approval request',
          'Date: Wed, 01 Jan 2025 00:00:00 +0000',
          'MIME-Version: 1.0',
          'Content-Type: multipart/mixed; boundary="mail-boundary"',
          '',
          '--mail-boundary',
          'Content-Type: text/plain; charset="UTF-8"',
          '',
          'Please review this request.',
          '--mail-boundary',
          'Content-Type: application/pdf; name="report.pdf"',
          'Content-Disposition: attachment; filename="report.pdf"',
          'Content-Transfer-Encoding: base64',
          '',
          'JVBERi0xLjc=',
          '--mail-boundary--',
        ].join('\r\n'),
      ),
      loading: false,
      error: '',
    });

    render(<EmlPreviewer url="/documents/mail/preview" />);

    expect(await screen.findByText('Approval request')).toBeInTheDocument();
    expect(screen.getByText('Please review this request.')).toBeInTheDocument();
    expect(screen.getByText('Sender <sender@example.com>')).toBeInTheDocument();
    expect(screen.getByText('review@example.invalid')).toBeInTheDocument();
    expect(screen.getByText('report.pdf')).toBeInTheDocument();
    expect(screen.getByText(/application\/pdf/)).toHaveTextContent('8 bytes');
  });

  it('uses the sandboxed HTML renderer for HTML mail bodies', async () => {
    mockUsePreviewFile.mockReturnValue({
      data: emailBuffer(
        [
          'Subject: HTML mail',
          'MIME-Version: 1.0',
          'Content-Type: text/html; charset="UTF-8"',
          '',
          '<html><body><h1>Safe body</h1><img src="x" onerror="alert(1)"><script>alert(2)</script></body></html>',
        ].join('\r\n'),
      ),
      loading: false,
      error: '',
    });

    render(<EmlPreviewer url="/documents/mail/preview" />);

    expect(await screen.findByText('HTML mail')).toBeInTheDocument();
    const frame = screen.getByTitle('common.documentPreview.emailHtmlTitle');
    expect(frame).toHaveAttribute('sandbox', '');
    expect(frame.getAttribute('srcdoc')).toContain('Safe body');
    expect(frame.getAttribute('srcdoc')).not.toContain('<script');
    expect(frame.getAttribute('srcdoc')).not.toContain('onerror');
  });
});
