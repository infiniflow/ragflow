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
import { initialAnySearchExtractValues } from '../../constant';
import AnySearchExtractForm from './index';

const NodeSettingKeys = ['api_key', 'outputs', 'url'];
const UrlLabel = /anySearchExtractUrl/;

describe('AnySearch Extract node form', () => {
  it('renders the settings and the declared outputs', () => {
    renderNodeForm(AnySearchExtractForm);

    expect(screen.getByLabelText('flow.apiKey')).toBeInTheDocument();
    expect(screen.getByLabelText(UrlLabel)).toHaveValue('');
    expect(screen.getByText('formalized_content:')).toBeInTheDocument();
    expect(screen.getByText('json:')).toBeInTheDocument();
  });

  it('keeps only the key, url and outputs as node settings', () => {
    renderNodeForm(AnySearchExtractForm);

    expect(Object.keys(currentForm().getValues()).sort()).toEqual(
      NodeSettingKeys,
    );
    expect(Object.keys(initialAnySearchExtractValues).sort()).toEqual(
      NodeSettingKeys,
    );
  });

  it('saves a blank key because AnySearch works anonymously', async () => {
    renderNodeForm(AnySearchExtractForm, {
      api_key: '',
      url: 'https://example.com',
    });

    expect(screen.getByLabelText('flow.apiKey')).toHaveAttribute(
      'placeholder',
      'flow.anySearchApiKeyTip',
    );
    const save = await submitForm();

    expect(save).toHaveBeenCalledTimes(1);
    expect(save.mock.calls[0][0]).toMatchObject({
      api_key: '',
      url: 'https://example.com',
    });
  });

  it.each([
    'https://example.com/a?b=1',
    '{sys.query}',
    'ftp://not-http.example.com',
    'localhost',
  ])('saves the url %p without form-side URL validation', async (url) => {
    renderNodeForm(AnySearchExtractForm);

    fireEvent.change(screen.getByLabelText(UrlLabel), {
      target: { value: url },
    });
    const save = await submitForm();

    expect(save).toHaveBeenCalledTimes(1);
    expect(save.mock.calls[0][0]).toMatchObject({ url });
  });

  it('does not save a blank url, like Search1API crawl', async () => {
    renderNodeForm(AnySearchExtractForm);

    const save = await submitForm();

    expect(save).not.toHaveBeenCalled();
    expect(currentForm().formState.errors.url).toBeDefined();
  });

  it('shows saved values again after a JSON save and reload', async () => {
    const { unmount } = renderNodeForm(AnySearchExtractForm);
    fireEvent.change(screen.getByLabelText('flow.apiKey'), {
      target: { value: 'anysearch-test-key' },
    });
    fireEvent.change(screen.getByLabelText(UrlLabel), {
      target: { value: 'https://example.com' },
    });
    const saved = JSON.parse(JSON.stringify(currentForm().getValues()));
    unmount();

    renderNodeForm(AnySearchExtractForm, saved);

    expect(screen.getByLabelText('flow.apiKey')).toHaveValue(
      'anysearch-test-key',
    );
    expect(screen.getByLabelText(UrlLabel)).toHaveValue('https://example.com');
  });
});
