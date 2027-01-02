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
import ContextDevExtractToolForm from './index';

describe('Context.dev Agent tool', () => {
  it('only asks the agent operator for a key, not the URL', async () => {
    renderToolForm(ContextDevExtractToolForm, { api_key: '' });
    expect(screen.queryByText(/contextDevExtractUrl/)).not.toBeInTheDocument();
    expect(await submitForm()).not.toHaveBeenCalled();
    fireEvent.change(screen.getByLabelText('flow.apiKey'), {
      target: { value: 'test-key' },
    });
    expect((await submitForm()).mock.calls[0][0]).toEqual({
      api_key: 'test-key',
    });
  });
});
