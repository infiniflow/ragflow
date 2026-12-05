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
import { HtmlPreviewer } from './html-preview';

const mockUsePreviewFile = jest.fn();
const mockTranslate = (key: string) => key;

jest.mock('./use-preview-file', () => ({
  usePreviewFile: () => mockUsePreviewFile(),
}));

jest.mock('@/utils/file-util', () => ({
  decodeBlobText: async (data: ArrayBuffer) => new TextDecoder().decode(data),
}));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: mockTranslate }),
}));

describe('HtmlPreviewer', () => {
  it('decodes the source document and renders it in the sandbox', async () => {
    mockUsePreviewFile.mockReturnValue({
      data: new TextEncoder().encode(
        '<html><body><h1>HTML source body</h1><script>alert(1)</script></body></html>',
      ).buffer,
      loading: false,
      error: '',
    });

    render(<HtmlPreviewer url="/documents/html/preview" />);

    const frame = await screen.findByTitle('common.documentPreview.htmlTitle');
    expect(frame).toHaveAttribute('sandbox', '');
    expect(frame.getAttribute('srcdoc')).toContain('HTML source body');
    expect(frame.getAttribute('srcdoc')).not.toContain('<script');
  });
});
