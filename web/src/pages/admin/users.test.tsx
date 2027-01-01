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

import { listUsers } from '@/services/admin-service';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react';
import AdminUserManagement from './users';

jest.mock('@/services/admin-service', () => ({ listUsers: jest.fn() }));
jest.mock('@/utils', () => ({ rsaPsw: jest.fn() }));
jest.mock('react-router', () => ({ useNavigate: () => jest.fn() }));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('./layouts/root-layout', () => ({
  CurrentUserInfoContext: jest
    .requireActual('react')
    .createContext([{ userInfo: null }]),
}));
jest.mock('./forms/change-password-form', () => () => ({
  FormComponent: () => null,
}));
jest.mock('./forms/user-form', () => () => ({ FormComponent: () => null }));
jest.mock('@/components/spotlight', () => () => null);
jest.mock('@/components/ui/ragflow-pagination', () => ({
  RAGFlowPagination: ({
    total,
    onChange,
  }: {
    total: number;
    onChange(page: number, pageSize: number): void;
  }) => <button onClick={() => onChange(2, 10)}>{`total ${total}`}</button>,
}));

const fetchUsers = jest.mocked(listUsers);

function renderPage() {
  const client = new QueryClient({
    defaultOptions: { queries: { gcTime: Infinity } },
  });
  render(
    <QueryClientProvider client={client}>
      <AdminUserManagement />
    </QueryClientProvider>,
  );
  return client;
}

beforeEach(() => {
  fetchUsers.mockReset().mockResolvedValue({
    data: {
      code: 0,
      message: '',
      total: 47,
      data: [{ id: '1', email: 'ada@example.com', is_active: '1' }],
    },
  } as Awaited<ReturnType<typeof fetchUsers>>);
});

it('shows each typed character and sends the full keyword', async () => {
  renderPage();
  await screen.findByText('ada@example.com');
  const input = screen.getByPlaceholderText<HTMLInputElement>('header.search');
  for (const character of 'ada') {
    // Append to the visible text, as a browser does.
    fireEvent.change(input, { target: { value: input.value + character } });
  }
  expect(input).toHaveValue('ada');
  await waitFor(() =>
    expect(fetchUsers).toHaveBeenLastCalledWith(
      expect.objectContaining({ keyword: 'ada', page: 1 }),
    ),
  );
  await act(async () => {});
  expect(input).toHaveValue('ada');
});

it('shows an error and keeps the pager when a page fails to load', async () => {
  renderPage();
  await screen.findByText('ada@example.com');
  fetchUsers.mockRejectedValueOnce(new Error('offline'));
  fireEvent.click(screen.getByText('total 47'));
  expect(await screen.findByText('admin.usersLoadFailed')).toBeInTheDocument();
  expect(screen.getByText('total 47')).toBeInTheDocument();
});

it('shows an error but keeps the rows when a refresh fails', async () => {
  const client = renderPage();
  await screen.findByText('ada@example.com');
  fetchUsers.mockRejectedValueOnce(new Error('offline'));
  await act(async () => {
    await client.invalidateQueries();
  });
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'admin.usersLoadFailed',
  );
  expect(screen.getByText('ada@example.com')).toBeInTheDocument();
});
