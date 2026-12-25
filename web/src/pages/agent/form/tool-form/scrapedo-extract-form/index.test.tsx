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

import { TooltipProvider } from '@/components/ui/tooltip';
import { fireEvent, render, screen } from '@testing-library/react';
import ScrapeDoExtractToolForm from './index';

let mockValues: Record<string, any> = {};
let mockForm: any;

jest.mock('@/hooks/common-hooks', () => ({
  useTranslate: () => ({ t: (key: string) => key }),
}));
jest.mock('i18next', () => ({
  ...jest.requireActual('i18next'),
  t: (key: string) => key,
}));
jest.mock('react-i18next', () => ({
  ...jest.requireActual('react-i18next'),
  useTranslation: () => ({ t: (key: string) => key }),
}));
// The standalone node form shares this module and pulls in the canvas editor.
// The tool form never renders it.
jest.mock('../../components/prompt-editor', () => ({
  PromptEditor: () => null,
}));
jest.mock('../use-values', () => ({ useValues: () => mockValues }));
jest.mock('../use-watch-change', () => ({
  useWatchFormChange: (form: any) => {
    mockForm = form;
  },
}));

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}

function renderForm(values: Record<string, any>) {
  mockValues = values;
  render(
    <TooltipProvider>
      <ScrapeDoExtractToolForm />
    </TooltipProvider>,
  );
}

describe('Scrape.do Extract tool form', () => {
  beforeAll(() => {
    global.ResizeObserver = ResizeObserverStub as any;
  });

  it('shows the saved settings and no url, which the agent supplies', () => {
    renderForm({ api_key: 'test-key', render: true, super: false });

    expect(screen.getByLabelText('flow.apiKey')).toHaveValue('test-key');
    const [renderSwitch, superSwitch] = screen.getAllByRole('switch');
    expect(renderSwitch).toBeChecked();
    expect(superSwitch).not.toBeChecked();
    expect(screen.queryByText('scrapeDoExtractUrl')).not.toBeInTheDocument();
  });

  it('shows switches missing from an imported tool as off and saves a change', () => {
    renderForm({ api_key: 'test-key' });

    const [, superSwitch] = screen.getAllByRole('switch');
    expect(superSwitch).not.toBeChecked();
    fireEvent.click(superSwitch);
    expect(mockForm.getValues('super')).toBe(true);
  });
});
