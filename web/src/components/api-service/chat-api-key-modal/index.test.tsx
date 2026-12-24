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

import { fireEvent, render, screen } from '@testing-library/react';
import { useSystemConfig } from '@/hooks/use-system-request';
import { useOperateApiKey } from '../hooks';
import ChatApiKeyModal from './index';

jest.mock('@/hooks/use-system-request', () => ({
  useSystemConfig: jest.fn(),
}));
jest.mock('../hooks', () => ({
  useOperateApiKey: jest.fn(),
}));
jest.mock('@/hooks/common-hooks', () => ({
  useTranslate: () => ({ t: (key: string) => key }),
}));
jest.mock('@/components/copy-to-clipboard', () => ({
  __esModule: true,
  default: ({ text }: { text: string }) => (
    <span data-testid="copy-to-clipboard">{text}</span>
  ),
}));

describe('API key creation limit', () => {
  beforeEach(() => {
    jest.mocked(useOperateApiKey).mockReturnValue({
      createToken: jest.fn(),
      removeToken: jest.fn(),
      tokenList: Array.from({ length: 16 }, (_, index) => ({
        key_id: `key-${index}`,
        token: String(index),
        create_time: 0,
        create_date: '',
        tenant_id: 'tenant',
        beta: '',
      })),
      createdToken: '',
      listLoading: false,
      creatingLoading: false,
    });
  });

  it('keeps the default cap at 16 when no limit is configured', () => {
    jest.mocked(useSystemConfig).mockReturnValue({
      config: undefined,
      loading: false,
    });
    render(<ChatApiKeyModal idKey="dialog_id" hideModal={jest.fn()} />);
    expect(screen.getByRole('button', { name: 'createNewKey' })).toBeDisabled();
  });

  it('allows creation beyond 16 when the configured limit is higher', () => {
    jest.mocked(useSystemConfig).mockReturnValue({
      config: {
        apiKeyMaxCount: 32,
        disablePasswordLogin: false,
        registerEnabled: true,
        emailVerificationEnabled: false,
        upload_size_limit: 0,
      },
      loading: false,
    });
    const { rerender } = render(
      <ChatApiKeyModal idKey="dialog_id" hideModal={jest.fn()} />,
    );
    expect(screen.getByRole('button', { name: 'createNewKey' })).toBeEnabled();

    jest.mocked(useSystemConfig).mockReturnValue({
      config: {
        apiKeyMaxCount: 8,
        disablePasswordLogin: false,
        registerEnabled: true,
        emailVerificationEnabled: false,
        upload_size_limit: 0,
      },
      loading: false,
    });
    rerender(<ChatApiKeyModal idKey="dialog_id" hideModal={jest.fn()} />);
    expect(screen.getByRole('button', { name: 'createNewKey' })).toBeDisabled();
    expect(screen.getAllByRole('row')).toHaveLength(17);
  });

  it('shows the created token for copying once and deletes rows by key_id', () => {
    const createToken = jest.fn();
    const removeToken = jest.fn();
    jest.mocked(useOperateApiKey).mockReturnValue({
      createToken,
      removeToken,
      tokenList: [
        {
          key_id: 'key-id-1',
          token: 'ragf***2345',
          create_time: 0,
          create_date: '',
          tenant_id: 'tenant',
          beta: '',
        },
      ],
      createdToken: 'ragflow-created-full-token',
      listLoading: false,
      creatingLoading: false,
    });
    jest.mocked(useSystemConfig).mockReturnValue({
      config: undefined,
      loading: false,
    });
    render(<ChatApiKeyModal idKey="dialog_id" hideModal={jest.fn()} />);

    expect(
      screen.getAllByText('ragflow-created-full-token').length,
    ).toBeGreaterThan(0);
    const copyButtons = screen.getAllByTestId('copy-to-clipboard');
    expect(copyButtons).toHaveLength(1);
    expect(copyButtons[0]).toHaveTextContent('ragflow-created-full-token');
    expect(screen.getByText('ragf***2345')).toBeInTheDocument();

    const createButton = screen.getByRole('button', { name: 'createNewKey' });
    const deleteButton = screen
      .getAllByRole('button')
      .find((button) => button !== createButton && button.querySelector('svg'));
    expect(deleteButton).toBeDefined();
    fireEvent.click(deleteButton!);
    expect(removeToken).toHaveBeenCalledWith('key-id-1');
  });
});
