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

import { currentForm, renderToolForm } from '../../form-test-harness';
import { fireEvent, screen } from '@testing-library/react';
import ScrapeDoExtractToolForm from './index';

describe('Scrape.do Extract tool form', () => {
  it('shows the saved settings and no url, which the agent supplies', () => {
    renderToolForm(ScrapeDoExtractToolForm, {
      api_key: 'test-key',
      render: true,
      super: false,
    });

    expect(screen.getByLabelText('flow.apiKey')).toHaveValue('test-key');
    const [renderSwitch, superSwitch] = screen.getAllByRole('switch');
    expect(renderSwitch).toBeChecked();
    expect(superSwitch).not.toBeChecked();
    expect(screen.queryByText('scrapeDoExtractUrl')).not.toBeInTheDocument();
  });

  it('shows switches missing from an imported tool as off and saves a change', () => {
    renderToolForm(ScrapeDoExtractToolForm, { api_key: 'test-key' });

    const [, superSwitch] = screen.getAllByRole('switch');
    expect(superSwitch).not.toBeChecked();
    fireEvent.click(superSwitch);
    expect(currentForm().getValues('super')).toBe(true);
  });
});
