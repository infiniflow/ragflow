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
import { initialScrapeDoExtractValues } from '../../constant';
import ScrapeDoExtractForm from './index';

describe('Scrape.do Extract node form', () => {
  it('renders the settings with both switches off and the declared outputs', () => {
    renderNodeForm(ScrapeDoExtractForm, initialScrapeDoExtractValues);

    expect(screen.getByLabelText('flow.apiKey')).toHaveAttribute(
      'type',
      'password',
    );
    expect(screen.getByLabelText(/scrapeDoExtractUrl/)).toHaveValue('');
    const switches = screen.getAllByRole('switch');
    expect(switches).toHaveLength(2);
    switches.forEach((x) => expect(x).not.toBeChecked());
    expect(screen.getByText('formalized_content:')).toBeInTheDocument();
    expect(screen.getByText('json:')).toBeInTheDocument();
  });

  it.each(['', '   '])('does not save the blank API key %p', async (key) => {
    renderNodeForm(ScrapeDoExtractForm, {
      api_key: key,
      url: 'https://example.com',
    });

    const save = await submitForm();

    expect(save).not.toHaveBeenCalled();
    expect(currentForm().formState.errors.api_key.message).toBe(
      'apiKeyRequired',
    );
  });

  it('does not save a blank url', async () => {
    renderNodeForm(ScrapeDoExtractForm, { api_key: 'test-key', url: '' });

    const save = await submitForm();

    expect(save).not.toHaveBeenCalled();
    expect(currentForm().formState.errors.url).toBeDefined();
  });

  it('saves the url, the key and each switch under its own name', async () => {
    renderNodeForm(ScrapeDoExtractForm, initialScrapeDoExtractValues);

    fireEvent.change(screen.getByLabelText('flow.apiKey'), {
      target: { value: 'test-key' },
    });
    fireEvent.change(screen.getByLabelText(/scrapeDoExtractUrl/), {
      target: { value: '{sys.query}' },
    });
    fireEvent.click(screen.getByRole('switch', { name: 'scrapeDoRender' }));
    expect((await submitForm()).mock.calls[0][0]).toEqual({
      api_key: 'test-key',
      url: '{sys.query}',
      render: true,
      super: false,
    });

    fireEvent.click(screen.getByRole('switch', { name: 'scrapeDoSuper' }));
    expect((await submitForm()).mock.calls[0][0]).toMatchObject({
      render: true,
      super: true,
    });
  });
});
