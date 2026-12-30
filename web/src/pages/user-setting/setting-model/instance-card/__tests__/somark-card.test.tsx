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

import {
  fetchSoMarkAuthStatus,
  fetchSoMarkUsage,
  pollSoMarkSignIn,
  startSoMarkSignIn,
} from '@/services/somark-service';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen } from '@testing-library/react';

import { SoMarkSection } from '../components/somark-section';
import { useSoMarkCard } from '../use-somark-card';

jest.mock('@/utils/request', () => ({}));
jest.mock('@/services/somark-service');
jest.mock('@/components/ui/message');
jest.mock('@/hooks/use-llm-request', () => ({
  LlmKeys: { providerInstances: () => ['instances'] },
}));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.useFakeTimers();

const answer = (mock: unknown, data: unknown) =>
  (mock as jest.Mock).mockResolvedValue({ data: { code: 0, data } });
const wait = (milliseconds = 0) =>
  act(() => jest.advanceTimersByTimeAsync(milliseconds));
const click = async (text: string) => {
  fireEvent.click(screen.getByText(text));
  await wait();
};
const button = (name: string) =>
  screen.getByRole<HTMLButtonElement>('button', { name });
const isChosen = (name: string) =>
  button(name).getAttribute('aria-pressed') === 'true';

const formRef = {
  current: { getValues: () => '', form: { setValue: jest.fn() } },
};

interface CardProps {
  handleSave: () => Promise<boolean>;
  instanceName?: string;
}

function Card({ handleSave, instanceName = 'docs' }: CardProps) {
  const card = useSoMarkCard({
    providerName: 'SoMark',
    instanceName,
    canManage: true,
    formFields: [],
    handleSave,
  });
  return (
    <>
      <button onClick={card.onSave}>save</button>
      <SoMarkSection
        card={card}
        providerName="SoMark"
        instanceName={instanceName}
        formRef={formRef as any}
      />
    </>
  );
}

const renderCard = async (
  method: string,
  handleSave = () => Promise.resolve(true),
) => {
  answer(fetchSoMarkAuthStatus, { method });
  const client = new QueryClient();
  const card = (instanceName?: string) => (
    <QueryClientProvider client={client}>
      <Card handleSave={handleSave} instanceName={instanceName} />
    </QueryClientProvider>
  );
  const { rerender } = render(card());
  await wait();
  return async (instanceName: string) => {
    rerender(card(instanceName));
    await wait();
  };
};

/** Starts a sign-in that is approved when the page asks 5 seconds later. */
const startSignIn = async () => {
  answer(startSoMarkSignIn, {
    flow_id: 'f1',
    authorization_url: 'https://somark.cn/authorize',
    expires_in: 600,
    interval: 5,
  });
  answer(pollSoMarkSignIn, { status: 'approved' });
  jest.spyOn(window, 'open').mockReturnValue(null);
  await click('signIn');
  await click('siteChina');
};

describe('the saved card of a SoMark instance', () => {
  it('takes no other method until a save is over', async () => {
    let finish: (saved: boolean) => void = () => undefined;
    const saved = new Promise<boolean>((resolve) => {
      finish = resolve;
    });
    await renderCard('api_key', () => saved);
    await click('useOxr');
    await click('save');

    fireEvent.click(button('useApiKey'));
    expect(button('useApiKey').disabled).toBe(true);
    expect(isChosen('useOxr')).toBe(true);

    answer(fetchSoMarkAuthStatus, { method: 'oxr' });
    await act(async () => finish(true));
    await wait();
    expect(screen.getByText('statusOxr')).toBeTruthy();
    expect(isChosen('useOxr')).toBe(true);
    await click('useApiKey');
    expect(isChosen('useApiKey')).toBe(true);
  });

  it('keeps the chosen method when the save fails', async () => {
    await renderCard('api_key', () => Promise.resolve(false));
    await click('useOxr');
    await click('save');
    expect(isChosen('useOxr')).toBe(true);
    expect(button('useApiKey').disabled).toBe(false);
  });

  it('shows a sign-in that is approved after the instance was renamed', async () => {
    const rename = await renderCard('api_key');
    await startSignIn();
    await rename('papers');
    expect(screen.getByText('statusApiKey')).toBeTruthy();

    answer(fetchSoMarkAuthStatus, { method: 'sign_in' });
    await wait(5000);
    expect(screen.getByText('statusSignIn')).toBeTruthy();
  });

  describe('that shows the pages of an account', () => {
    beforeEach(async () => {
      answer(fetchSoMarkUsage, {
        remaining_paid_pages: 1200,
        remaining_free_pages_today: 8,
        remaining_free_pages_this_month: 180,
      });
      await renderCard('api_key');
      await click('usageQuery');
      expect(screen.getByTestId('somark-usage')).toBeTruthy();
    });

    it('drops them once another key is saved', async () => {
      await click('save');
      expect(screen.queryByTestId('somark-usage')).toBeNull();
    });

    it('drops them once the user has signed in', async () => {
      await startSignIn();
      expect(screen.getByTestId('somark-usage')).toBeTruthy();
      await wait(5000);
      expect(screen.queryByTestId('somark-usage')).toBeNull();
    });
  });
});
