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

import message from '@/components/ui/message';
import { fetchSoMarkUsage } from '@/services/somark-service';
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react';

import { SoMarkUsageQuery } from '../somark-usage';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('@/services/somark-service', () => ({ fetchSoMarkUsage: jest.fn() }));
jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { error: jest.fn() },
}));

const ask = () => {
  render(<SoMarkUsageQuery providerName="SoMark" instanceName="main" />);
  fireEvent.click(screen.getByText('usageQuery'));
};

describe('SoMarkUsageQuery', () => {
  beforeEach(() => jest.clearAllMocks());

  it('asks only when clicked and lists the pages of each project', async () => {
    (fetchSoMarkUsage as jest.Mock).mockResolvedValue({
      data: {
        code: 0,
        data: {
          remaining_paid_pages: 1200,
          remaining_free_pages_today: 8,
          remaining_free_pages_this_month: 180,
          usage: {
            total_pages: 57,
            projects: [
              { project_id: 'prj_60', project_name: 'demo', total_pages: 50 },
              { project_id: null, project_name: null, total_pages: 7 },
            ],
          },
        },
      },
    });
    const { unmount } = render(
      <SoMarkUsageQuery providerName="SoMark" instanceName="main" />,
    );
    expect(fetchSoMarkUsage).not.toHaveBeenCalled();
    unmount();

    ask();
    const card = await screen.findByTestId('somark-usage');
    expect(fetchSoMarkUsage).toHaveBeenCalledWith('SoMark', 'main');
    expect(card.textContent).toContain('demo50');
    expect(card.textContent).toContain('usageOther7');
    expect(card.textContent).toContain('usageUsed57');
  });

  it('shows the reason of a refusal', async () => {
    (fetchSoMarkUsage as jest.Mock).mockResolvedValue({
      data: { code: 500, message: 'invalid key' },
    });
    ask();
    await waitFor(() =>
      expect(message.error).toHaveBeenCalledWith('invalid key'),
    );
    expect(screen.queryByTestId('somark-usage')).toBeNull();
  });

  it('shows a failed request once, and an ended session not at all', async () => {
    (fetchSoMarkUsage as jest.Mock).mockResolvedValue({ data: { code: 500 } });
    ask();
    await waitFor(() => expect(message.error).toHaveBeenCalledTimes(1));
    expect(message.error).toHaveBeenCalledWith('usageFailed');
    cleanup();

    (message.error as jest.Mock).mockClear();
    (fetchSoMarkUsage as jest.Mock).mockResolvedValue({
      data: { code: 401, message: 'Unauthorized' },
    });
    ask();
    await waitFor(() =>
      expect(
        screen.getByRole<HTMLButtonElement>('button', { name: 'usageQuery' })
          .disabled,
      ).toBe(false),
    );
    expect(message.error).not.toHaveBeenCalled();
  });
});
