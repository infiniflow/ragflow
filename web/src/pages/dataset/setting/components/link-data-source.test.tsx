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
import { Modal } from '@/components/ui/modal/modal';
import { TooltipProvider } from '@/components/ui/tooltip';
import { delSourceModal } from '@/pages/user-setting/data-source/component/delete-source-modal';
import LinkDataSource from './link-data-source';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/hooks/logic-hooks/navigate-hooks', () => ({
  useNavigatePage: () => ({ navigateToDataSourceDetail: jest.fn() }),
}));
jest.mock('@/pages/user-setting/data-source/constant', () => ({
  useDataSourceInfo: () => ({ dataSourceInfo: {} }),
}));
jest.mock('@/pages/user-setting/data-source/hooks', () => ({
  useDataSourceRebuild: () => ({ handleRebuild: jest.fn() }),
}));
jest.mock('./link-data-source-modal', () => ({
  __esModule: true,
  default: () => null,
}));
jest.mock('@/components/ui/modal/modal', () => ({
  Modal: { show: jest.fn(), destroy: jest.fn() },
}));

it('renders an existing dataset connection with an unknown source', () => {
  render(
    <TooltipProvider>
      <LinkDataSource
        data={
          [
            {
              id: 'legacy-connection',
              name: 'Existing connection',
              source: 'retired_source',
              auto_parse: '1',
            },
          ] as never
        }
      />
    </TooltipProvider>,
  );

  expect(screen.getByText('retired_source')).toBeInTheDocument();
  expect(screen.getByText('Existing connection')).toBeInTheDocument();
});

it('can confirm deletion when stored source metadata is unavailable', () => {
  const connection = {
    id: 'legacy-connection',
    name: 'Existing connection',
    source: 'retired_source',
  };
  const onOk = jest.fn();
  delSourceModal({
    data: connection as never,
    dataSourceInfo: {} as never,
    onOk,
  });
  const options = jest.mocked(Modal.show).mock.calls[0][0];
  render(
    <>
      {options.children}
      {options.footer}
    </>,
  );

  expect(screen.getByText('Existing connection')).toBeInTheDocument();
  fireEvent.click(screen.getAllByRole('button')[1]);
  expect(onOk).toHaveBeenCalledWith(connection);
  expect(Modal.destroy).toHaveBeenCalled();
});
