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

import { renderToolForm, submitForm } from '../../form-test-harness';
import { fireEvent, screen } from '@testing-library/react';
import AnySearchExtractToolForm from './index';

describe('AnySearch Extract tool form', () => {
  it('saves a blank key because AnySearch works anonymously', async () => {
    renderToolForm(AnySearchExtractToolForm, { api_key: '' });

    expect(screen.getByLabelText('flow.apiKey')).toHaveAttribute(
      'placeholder',
      'flow.anySearchApiKeyTip',
    );
    const save = await submitForm();

    expect(save.mock.calls.map(([saved]) => saved)).toEqual([{ api_key: '' }]);
  });

  it('offers no URL field because the agent supplies the URL', () => {
    renderToolForm(AnySearchExtractToolForm, { api_key: '' });

    expect(screen.queryByText('anySearchExtractUrl')).toBeNull();
  });

  it('shows a saved key again after a JSON save and reload', async () => {
    const { unmount } = renderToolForm(AnySearchExtractToolForm, {
      api_key: '',
    });
    fireEvent.change(screen.getByLabelText('flow.apiKey'), {
      target: { value: 'anysearch-test-key' },
    });
    const saved = JSON.parse(
      JSON.stringify((await submitForm()).mock.calls[0][0]),
    );
    unmount();

    renderToolForm(AnySearchExtractToolForm, saved);

    expect(saved).toEqual({ api_key: 'anysearch-test-key' });
    expect(screen.getByLabelText('flow.apiKey')).toHaveValue(
      'anysearch-test-key',
    );
  });
});
