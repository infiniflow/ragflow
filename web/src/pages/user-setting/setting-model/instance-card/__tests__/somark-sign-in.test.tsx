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

import { act, fireEvent, render, screen } from '@testing-library/react';

import message from '@/components/ui/message';
import { SoMarkKeys } from '@/hooks/use-somark-request';
import { pollSoMarkSignIn, startSoMarkSignIn } from '@/services/somark-service';
import { SoMarkAuthMethod, SoMarkOxrBaseUrl } from '../somark-auth';
import { SoMarkSignIn } from '../somark-sign-in';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
const mockInvalidateQueries = jest.fn();
jest.mock('@tanstack/react-query', () => ({
  useQueryClient: () => ({ invalidateQueries: mockInvalidateQueries }),
}));
jest.mock('@/hooks/use-llm-request', () => ({
  LlmKeys: { providerInstances: (name: string) => ['instances', name] },
}));
jest.mock('@/services/somark-service', () => ({
  startSoMarkSignIn: jest.fn(() =>
    Promise.resolve({ data: { code: 1, message: 'refused' } }),
  ),
  pollSoMarkSignIn: jest.fn(),
}));
jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { error: jest.fn(), success: jest.fn() },
}));

const formRef = { current: null };

/** Starts a sign-in that the user can approve, and lets some time pass. */
const signInFor = async (milliseconds: number) => {
  (startSoMarkSignIn as jest.Mock).mockResolvedValueOnce({
    data: {
      code: 0,
      data: {
        flow_id: 'f1',
        authorization_url: 'https://somark.cn/authorize',
        verification_code: 'AB-12',
        expires_in: 600,
        interval: 5,
      },
    },
  });
  fireEvent.click(screen.getByText('signIn'));
  fireEvent.click(screen.getByText('siteChina'));
  await act(() => jest.advanceTimersByTimeAsync(milliseconds));
};

describe('SoMarkSignIn', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    window.open = jest.fn(() => null);
  });

  it('offers sign-in and API key side by side', () => {
    const onMethodChange = jest.fn();
    render(
      <SoMarkSignIn
        providerName="SoMark"
        formRef={formRef}
        onMethodChange={onMethodChange}
      />,
    );

    expect(screen.queryByText('siteChina')).toBeNull();
    fireEvent.click(screen.getByText('useApiKey'));
    expect(onMethodChange).toHaveBeenCalledWith(SoMarkAuthMethod.ApiKey);
  });

  it.each([
    ['siteChina', 'cn'],
    ['siteGlobal', 'global'],
  ])('asks for the site before signing in: %s', (button, site) => {
    render(<SoMarkSignIn providerName="SoMark" formRef={formRef} />);

    fireEvent.click(screen.getByText('signIn'));
    expect(startSoMarkSignIn).not.toHaveBeenCalled();
    fireEvent.click(screen.getByText(button));
    expect(startSoMarkSignIn).toHaveBeenCalledWith(
      expect.objectContaining({ site }),
    );
  });
});

describe('SoMarkSignIn with the OXR Free API', () => {
  const renderWith = (values: Record<string, string>) => {
    const ref = {
      current: {
        getValues: (name: string) => values[name],
        form: {
          setValue: (name: string, value: string) => {
            values[name] = value;
          },
        },
      },
    };
    const onMethodChange = jest.fn();
    const card = (method?: 'api_key' | 'oxr') => (
      <SoMarkSignIn
        providerName="SoMark"
        formRef={ref as any}
        method={SoMarkAuthMethod.Oxr}
        onMethodChange={onMethodChange}
        status={method && { method }}
      />
    );
    const { rerender } = render(card());
    return {
      onMethodChange,
      setSavedMethod: (method: 'api_key' | 'oxr') => rerender(card(method)),
    };
  };

  it('fills in its address without a key, and restores both on the way back', () => {
    const saved = { api_key: '********', base_url: 'https://somark.ai/api/v1' };
    const values: Record<string, string> = { ...saved };
    const { onMethodChange } = renderWith(values);

    fireEvent.click(screen.getByText('useOxr'));
    fireEvent.click(screen.getByText('useOxr'));
    expect(onMethodChange).toHaveBeenCalledWith(SoMarkAuthMethod.Oxr);
    expect(values).toEqual({ api_key: '', base_url: SoMarkOxrBaseUrl });
    expect(screen.getByText('oxrLimits')).toBeTruthy();

    fireEvent.click(screen.getByText('useApiKey'));
    expect(values).toEqual(saved);
  });

  it.each(['useApiKey', 'signIn'])(
    'does not bring the mask of a deleted key back: %s',
    (button) => {
      const baseUrl = 'https://somark.ai/api/v1';
      const values = { api_key: '********', base_url: baseUrl };
      const { setSavedMethod } = renderWith(values);

      setSavedMethod('api_key');
      fireEvent.click(screen.getByText('useOxr'));
      setSavedMethod('oxr');
      fireEvent.click(screen.getByText(button));
      expect(values).toEqual({ api_key: '', base_url: baseUrl });
    },
  );

  it.each([SoMarkOxrBaseUrl, 'https://free-oxr.somark.ai/api/v1'])(
    'asks for an address when an instance saved with %s moves to an API key',
    (baseUrl) => {
      const values = { api_key: '', base_url: baseUrl };
      renderWith(values);

      fireEvent.click(screen.getByText('useOxr'));
      expect(values).toEqual({ api_key: '', base_url: baseUrl });
      fireEvent.click(screen.getByText('useApiKey'));
      expect(values).toEqual({ api_key: '', base_url: '' });
    },
  );
});

describe('SoMarkSignIn once approved', () => {
  const site = 'https://somark.cn/api/v1';
  const startWaiting = async (instanceName?: string) => {
    let answer: (value: unknown) => void = () => undefined;
    (pollSoMarkSignIn as jest.Mock).mockReturnValueOnce(
      new Promise((resolve) => {
        answer = resolve;
      }),
    );
    const values: Record<string, string> = {
      api_key: 'sk-typed',
      base_url: '',
    };
    const form = {
      setValue: (name: string, value: string) => {
        values[name] = value;
      },
      resetField: (name: string) => {
        values[name] = '********';
      },
    };
    render(
      <SoMarkSignIn
        providerName="SoMark"
        instanceName={instanceName}
        method={SoMarkAuthMethod.SignIn}
        onMethodChange={jest.fn()}
        formRef={
          {
            current: { getValues: (name: string) => values[name], form },
          } as any
        }
      />,
    );
    await signInFor(5000);
    expect(pollSoMarkSignIn).toHaveBeenCalledTimes(1);
    const approve = () =>
      act(async () => {
        answer({
          data: {
            code: 0,
            data: {
              status: 'approved',
              credential: instanceName ? undefined : 'somark-session:s1',
              base_url: site,
            },
          },
        });
      });
    return { values, approve };
  };

  beforeEach(() => {
    jest.clearAllMocks();
    jest.useFakeTimers();
    window.open = jest.fn(() => null);
  });
  afterEach(() => jest.useRealTimers());

  it('puts the credential into the form of a new instance', async () => {
    const { values, approve } = await startWaiting();
    await approve();
    expect(values).toEqual({ api_key: 'somark-session:s1', base_url: site });
    expect(message.success).toHaveBeenCalledWith('signInApproved');
    expect(message.error).not.toHaveBeenCalled();
  });

  it('drops a key typed before it on a saved instance', async () => {
    const { values, approve } = await startWaiting('docs');
    await approve();
    expect(values).toEqual({ api_key: '********', base_url: site });
    expect(mockInvalidateQueries.mock.calls).toEqual([
      [{ queryKey: ['instances', 'SoMark'] }],
      [{ queryKey: SoMarkKeys.authStatuses('SoMark') }],
    ]);
    expect(message.success).toHaveBeenCalledWith('signInApproved');
    expect(message.error).not.toHaveBeenCalled();
  });

  it('leaves the form alone when another method was chosen meanwhile', async () => {
    const { values, approve } = await startWaiting();
    fireEvent.click(screen.getByText('useOxr'));
    await approve();
    expect(values).toEqual({ api_key: '', base_url: SoMarkOxrBaseUrl });
    expect(message.success).not.toHaveBeenCalled();
  });
});

describe('SoMarkSignIn when a poll fails', () => {
  const serverError = { data: { code: 500, message: 'the cache is away' } };
  const signIn = async () => {
    render(<SoMarkSignIn providerName="SoMark" formRef={formRef} />);
    await signInFor(30000);
  };

  beforeEach(() => {
    jest.resetAllMocks();
    jest.useFakeTimers();
    window.open = jest.fn(() => null);
  });
  afterEach(() => jest.useRealTimers());

  it('asks again after an error that may pass', async () => {
    (pollSoMarkSignIn as jest.Mock)
      .mockResolvedValueOnce(serverError)
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValue({
        data: { code: 0, data: { status: 'approved', credential: 'c' } },
      });
    await signIn();
    expect(pollSoMarkSignIn).toHaveBeenCalledTimes(3);
    expect(message.success).toHaveBeenCalledWith('signInApproved');
    expect(message.error).not.toHaveBeenCalled();
  });

  it.each([
    ['one that stays', serverError.data, 3],
    ['a changed instance', { code: 409, message: 'it was changed' }, 1],
  ])('gives up and says why: %s', async (_, data, polls) => {
    (pollSoMarkSignIn as jest.Mock).mockResolvedValue({ data });
    await signIn();
    expect(pollSoMarkSignIn).toHaveBeenCalledTimes(polls);
    expect((message.error as jest.Mock).mock.calls).toEqual([[data.message]]);
    expect(screen.queryByText('signInOpenPage')).toBeNull();
  });
});

describe('SoMarkSignIn status', () => {
  it.each([
    [{ method: 'api_key' as const }, 'statusApiKey', 'signIn'],
    [{ method: 'oxr' as const }, 'statusOxr', 'signIn'],
    [
      {
        method: 'sign_in' as const,
        base_url: 'https://somark.cn/api/v1',
        expires_at: 4102444800,
      },
      'statusSignIn',
      'signInAgain',
    ],
  ])('names how the instance is authenticated: %s', (status, label, button) => {
    render(
      <SoMarkSignIn providerName="SoMark" formRef={formRef} status={status} />,
    );

    expect(screen.getByText(label)).toBeTruthy();
    expect(screen.getByRole('button', { name: button })).toBeTruthy();
  });
});
