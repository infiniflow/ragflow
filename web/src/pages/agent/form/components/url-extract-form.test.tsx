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
import Search1APICrawlForm from '../search1api-crawl-form';
import SpecStreamExtractForm from '../specstream-extract-form';

describe.each([
  ['Search1API crawl', Search1APICrawlForm, 'search1APICrawlUrl', true],
  ['SpecStream extract', SpecStreamExtractForm, 'specStreamExtractUrl', false],
])('%s node form', (_name, NodeForm, urlLabel, savesBlankKey) => {
  it('saves the key and the url, and does not save a blank url', async () => {
    renderNodeForm(NodeForm, { api_key: 'test-key', url: '' });

    expect(await submitForm()).not.toHaveBeenCalled();
    expect(currentForm().formState.errors.url).toBeDefined();

    fireEvent.change(screen.getByLabelText(urlLabel), {
      target: { value: '{sys.query}' },
    });
    expect((await submitForm()).mock.calls[0][0]).toEqual({
      api_key: 'test-key',
      url: '{sys.query}',
    });
  });

  it(`${savesBlankKey ? 'saves' : 'does not save'} a blank API key`, async () => {
    renderNodeForm(NodeForm, { api_key: '', url: 'https://example.com' });

    expect(await submitForm()).toHaveBeenCalledTimes(savesBlankKey ? 1 : 0);
  });
});
