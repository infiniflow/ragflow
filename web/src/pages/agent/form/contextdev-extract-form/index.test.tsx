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

import { currentForm, renderNodeForm, submitForm } from '../form-test-harness';
import '../prompt-editor-test-mock';
import { fireEvent, screen } from '@testing-library/react';
import { InitialContextDevExtractValues } from '../../constant/web-extract';
import ContextDevExtractForm from './index';

describe('Context.dev extract', () => {
  it('saves the node URL template and key, and declares both outputs', async () => {
    renderNodeForm(ContextDevExtractForm, InitialContextDevExtractValues);
    const key = screen.getByLabelText('flow.apiKey');
    expect(key).toHaveAttribute('type', 'password');
    expect(key).toHaveAttribute('aria-required', 'true');
    fireEvent.change(key, { target: { value: 'test-key' } });
    expect(await submitForm()).not.toHaveBeenCalled();
    expect(currentForm().formState.errors.url).toBeDefined();
    fireEvent.change(screen.getByLabelText(/contextDevExtractUrl/), {
      target: { value: '{sys.query}' },
    });
    expect((await submitForm()).mock.calls[0][0]).toEqual({
      api_key: 'test-key',
      url: '{sys.query}',
    });
    expect(screen.getByText('formalized_content:')).toBeInTheDocument();
    expect(screen.getByText('json:')).toBeInTheDocument();
  });

  it('rejects a whitespace-only key on the node', async () => {
    renderNodeForm(ContextDevExtractForm, {
      api_key: '  ',
      url: 'https://example.org',
    });
    expect(await submitForm()).not.toHaveBeenCalled();
    expect(currentForm().formState.errors.api_key).toBeDefined();
  });
});
