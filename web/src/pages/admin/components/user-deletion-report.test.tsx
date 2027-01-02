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

import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react';
import { UserDeletionDialog } from './user-deletion-report';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

it('waits for resource scanning before enabling deletion', async () => {
  const user = { id: 'user-1', email: 'user@example.test' };
  const emptyUsage = { count: 0, bytes: 0, resource_count: 0, resources: [] };
  const report = {
    ...user,
    name: 'User',
    last_login_time: null,
    sql: {
      count: 2,
      bytes: 256,
      resource_count: 1,
      resources: [{ name: 'document', count: 2, bytes: 256 }],
    },
    s3: emptyUsage,
    es: emptyUsage,
    engine: 'elasticsearch',
    retained_sql_bytes: 0,
  };
  let resolveScan: (value: typeof report) => void = () => undefined;
  const scanUser = jest.fn(
    () =>
      new Promise<typeof report>((resolve) => {
        resolveScan = resolve;
      }),
  );
  const onConfirm = jest.fn();
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <QueryClientProvider client={queryClient}>
      <UserDeletionDialog
        open
        onOpenChange={jest.fn()}
        user={user}
        scanUser={scanUser}
        onConfirm={onConfirm}
        pending={false}
      />
    </QueryClientProvider>,
  );
  const deleteButton = screen.getByRole('button', { name: 'admin.delete' });
  expect(deleteButton).toBeDisabled();
  expect(scanUser).toHaveBeenCalledWith(user.id);
  await act(async () => resolveScan(report));
  await waitFor(() => expect(deleteButton).toBeEnabled());
  fireEvent.click(
    screen.getByRole('button', { name: /admin.deletionScan.sql/ }),
  );
  expect(screen.getByText('document')).toBeInTheDocument();
  fireEvent.click(deleteButton);
  expect(onConfirm).toHaveBeenCalledWith(user.id);
});
