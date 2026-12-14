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
import { SandboxedHtml } from './sandboxed-html';

describe('SandboxedHtml', () => {
  it('removes active content and isolates the rendered document', () => {
    render(
      <SandboxedHtml
        title="HTML preview"
        html='<html><body><h1>Visible body</h1><img src="x" onerror="alert(1)"><script>alert(2)</script></body></html>'
      />,
    );

    const frame = screen.getByTitle('HTML preview');
    expect(frame).toHaveAttribute('sandbox', '');
    expect(frame).toHaveAttribute('referrerPolicy', 'no-referrer');
    expect(frame.getAttribute('srcdoc')).toContain('Visible body');
    expect(frame.getAttribute('srcdoc')).not.toContain('<script');
    expect(frame.getAttribute('srcdoc')).not.toContain('onerror');
  });
});
