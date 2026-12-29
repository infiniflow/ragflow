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
import {
  onlineManager,
  QueryClient,
  QueryClientProvider,
} from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import { AdminUserKeys, useAdminUsers } from './use-admin-users';

jest.mock('@/services/admin-service', () => ({ listUsers: jest.fn() }));

const fetchUsers = jest.mocked(listUsers);

function response(total: number, id?: string) {
  return {
    data: {
      code: 0,
      message: 'List users',
      total,
      data: id ? [{ id }] : [],
    },
  } as Awaited<ReturnType<typeof fetchUsers>>;
}

function renderUsers() {
  const client = new QueryClient({
    defaultOptions: { queries: { gcTime: Infinity } },
  });
  const { result } = renderHook(useAdminUsers, {
    wrapper: ({ children }: React.PropsWithChildren) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });
  return { client, result };
}

afterEach(() => onlineManager.setOnline(true));

beforeEach(() => {
  fetchUsers
    .mockReset()
    .mockImplementation(async ({ page }) => response(47, String(page)));
});

it('requests one-based pages and uses the server count independently of the rows', async () => {
  const { result } = renderUsers();
  await waitFor(() => expect(result.current.total).toBe(47));
  expect(fetchUsers).toHaveBeenCalledWith({
    page: 1,
    page_size: 10,
    order: 'create_time',
    sort: 'desc',
  });
  act(() => result.current.changePage(2, 20));
  await waitFor(() => expect(result.current.users).toEqual([{ id: '2' }]));
  expect(fetchUsers).toHaveBeenLastCalledWith(
    expect.objectContaining({ page: 2, page_size: 20 }),
  );
  expect(result.current.total).toBe(47);
});

it('debounces typing and applies the final keyword on page one with the current filters', async () => {
  const { result } = renderUsers();
  act(() => result.current.changeFilters({ status: 'inactive' }));
  act(() => result.current.changePage(2, 10));
  await waitFor(() => expect(result.current.users?.[0].id).toBe('2'));
  fetchUsers.mockClear();
  act(() => {
    result.current.search('a');
    result.current.search(' ada ');
  });
  await waitFor(() => expect(fetchUsers).toHaveBeenCalledTimes(1));
  expect(fetchUsers).toHaveBeenCalledWith(
    expect.objectContaining({ page: 1, keyword: 'ada', status: 'inactive' }),
  );
  act(() => result.current.search('  '));
  await waitFor(() => expect(result.current.params.keyword).toBeUndefined());
});

it.each([
  { status: 'active' },
  { order: 'last_login_time' },
  { sort: 'asc' },
] as const)(
  'resets the page when changing %o and restores defaults on reset',
  async (filter) => {
    const { result } = renderUsers();
    act(() => result.current.changePage(3, 10));
    await waitFor(() => expect(result.current.users?.[0].id).toBe('3'));
    act(() => result.current.changeFilters(filter));
    expect(fetchUsers).toHaveBeenLastCalledWith(
      expect.objectContaining({ page: 1, ...filter }),
    );
    act(() => result.current.resetFilters());
    expect(result.current.params).toEqual({
      page: 1,
      page_size: 10,
      order: 'create_time',
      sort: 'desc',
    });
  },
);

it('refetches after a deletion and backs up from an empty last page', async () => {
  const { client, result } = renderUsers();
  act(() => result.current.changePage(5, 10));
  await waitFor(() => expect(result.current.users?.[0].id).toBe('5'));
  fetchUsers
    .mockResolvedValueOnce(response(40))
    .mockResolvedValueOnce(response(40, 'last'));
  await act(async () => {
    await client.invalidateQueries({ queryKey: AdminUserKeys.all() });
  });
  await waitFor(() => expect(result.current.users).toEqual([{ id: 'last' }]));
  expect(result.current.params.page).toBe(4);
  expect(result.current.total).toBe(40);
});

it('does not clamp a new page using the previous request’s total or show its rows', async () => {
  fetchUsers.mockResolvedValueOnce(response(1, 'first'));
  const { result } = renderUsers();
  await waitFor(() => expect(result.current.total).toBe(1));
  let resolvePage!: (value: ReturnType<typeof response>) => void;
  fetchUsers.mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        resolvePage = resolve;
      }),
  );
  act(() => result.current.changePage(2, 10));
  expect(result.current.users).toBeUndefined();
  expect(result.current.params.page).toBe(2);
  resolvePage(response(15, 'second'));
  await waitFor(() => expect(result.current.users?.[0].id).toBe('second'));
  expect(result.current.total).toBe(15);
});

it('waits for a refresh before correcting a cached page with an outdated total', async () => {
  const { client, result } = renderUsers();
  await waitFor(() => expect(result.current.total).toBe(47));
  const params = { ...result.current.params, page: 3 };
  client.setQueryData(AdminUserKeys.page(params), response(10).data);
  act(() => result.current.changePage(3, 10));
  await waitFor(() => expect(result.current.users?.[0].id).toBe('3'));
  expect(result.current.params.page).toBe(3);
  expect(result.current.total).toBe(47);
});

it('keeps the requested page when the server returns an application error', async () => {
  const { result } = renderUsers();
  await waitFor(() => expect(result.current.total).toBe(47));
  const failure = response(0);
  failure.data.code = 100;
  fetchUsers.mockResolvedValueOnce(failure);
  act(() => result.current.changePage(2, 10));
  await waitFor(() => expect(result.current.isLoading).toBe(false));
  expect(result.current.params.page).toBe(2);
  expect(result.current.users).toBeUndefined();
});

it('keeps the total after a failed page but not after a failed search', async () => {
  const { result } = renderUsers();
  await waitFor(() => expect(result.current.total).toBe(47));
  fetchUsers.mockRejectedValueOnce(new Error('offline'));
  act(() => result.current.changePage(2, 10));
  await waitFor(() => expect(result.current.isError).toBe(true));
  expect(result.current.total).toBe(47);
  act(() => result.current.changePage(3, 10));
  await waitFor(() => expect(result.current.users?.[0].id).toBe('3'));
  expect(result.current.isError).toBe(false);
  fetchUsers.mockRejectedValueOnce(new Error('offline'));
  act(() => result.current.changeFilters({ status: 'inactive' }));
  await waitFor(() => expect(result.current.isError).toBe(true));
  expect(result.current.total).toBe(0);
});

it('does not show the total of the previous filters while a request is pending', async () => {
  const { result } = renderUsers();
  await waitFor(() => expect(result.current.total).toBe(47));
  fetchUsers.mockImplementation(() => new Promise(() => {}));
  act(() => result.current.changePage(2, 10));
  expect(result.current.total).toBe(47);
  act(() => result.current.changeFilters({ status: 'inactive' }));
  expect(result.current.total).toBe(0);
});

it('keeps the requested page while the refresh is paused offline', async () => {
  const { client, result } = renderUsers();
  await waitFor(() => expect(result.current.total).toBe(47));
  const params = { ...result.current.params, page: 5 };
  client.setQueryData(AdminUserKeys.page(params), response(40).data);
  act(() => onlineManager.setOnline(false));
  act(() => result.current.changePage(5, 10));
  expect(result.current.params.page).toBe(5);
  act(() => onlineManager.setOnline(true));
  await waitFor(() => expect(result.current.users?.[0].id).toBe('5'));
  expect(result.current.params.page).toBe(5);
});

it('stays in the loading state on a page that is not cached while offline', async () => {
  const { result } = renderUsers();
  await waitFor(() => expect(result.current.total).toBe(47));
  act(() => onlineManager.setOnline(false));
  act(() => result.current.changePage(2, 10));
  expect(result.current.users).toBeUndefined();
  expect(result.current.isLoading).toBe(true);
  act(() => onlineManager.setOnline(true));
  await waitFor(() => expect(result.current.users?.[0].id).toBe('2'));
  expect(result.current.isLoading).toBe(false);
});
