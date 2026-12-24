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
import {
  MemoryRouter,
  Route,
  Routes as RouterRoutes,
  useLocation,
} from 'react-router';
import { DatasetSidebar } from './index';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/components/truncated-text', () => ({
  TruncatedText: ({ children }: { children: React.ReactNode }) => children,
}));

const Dataset = { name: 'wiki-2333' } as never;

function DatasetSidebarContent({
  onMenuSelect,
  onCollapse,
}: {
  onMenuSelect: jest.Mock;
  onCollapse: jest.Mock;
}) {
  const location = useLocation();

  return (
    <>
      <DatasetSidebar
        dataset={Dataset}
        onCollapse={onCollapse}
        onMenuSelect={onMenuSelect}
      />
      <output data-testid="location-state">
        {JSON.stringify(location.state)}
      </output>
    </>
  );
}

function renderSidebar(
  onMenuSelect: jest.Mock,
  onCollapse: jest.Mock,
  fromDatasetList = false,
) {
  return render(
    <MemoryRouter
      initialEntries={[
        {
          pathname: '/dataset/files/dataset-1',
          state: fromDatasetList ? { listReturnTo: '/datasets' } : null,
        },
      ]}
    >
      <RouterRoutes>
        <Route
          path="/dataset/:section/:id"
          element={
            <DatasetSidebarContent
              onCollapse={onCollapse}
              onMenuSelect={onMenuSelect}
            />
          }
        />
        <Route path="/datasets" element={<div>Dataset list</div>} />
      </RouterRoutes>
    </MemoryRouter>,
  );
}

describe('DatasetSidebar', () => {
  it.each([
    'knowledgeDetails.subbarFiles',
    'knowledgeDetails.testing',
    'knowledgeDetails.overview',
    'common.configuration',
    'Artifacts',
  ])('notifies when the %s menu item is selected', (label) => {
    const onMenuSelect = jest.fn();
    const onCollapse = jest.fn();
    renderSidebar(onMenuSelect, onCollapse);

    fireEvent.click(screen.getByRole('link', { name: label }));

    expect(onMenuSelect).toHaveBeenCalledTimes(1);
    expect(onCollapse).not.toHaveBeenCalled();
  });

  it('returns to the dataset list when opened outside it', () => {
    renderSidebar(jest.fn(), jest.fn());

    fireEvent.click(screen.getByRole('button', { name: 'common.back' }));

    expect(screen.getByText('Dataset list')).toBeInTheDocument();
  });

  it('returns to the dataset list when opened from it', () => {
    renderSidebar(jest.fn(), jest.fn(), true);

    fireEvent.click(screen.getByRole('button', { name: 'common.back' }));

    expect(screen.getByText('Dataset list')).toBeInTheDocument();
  });

  it('preserves the dataset list origin when switching sections', () => {
    renderSidebar(jest.fn(), jest.fn(), true);

    fireEvent.click(screen.getByRole('link', { name: 'common.configuration' }));

    expect(screen.getByTestId('location-state')).toHaveTextContent(
      JSON.stringify({ listReturnTo: '/datasets' }),
    );
    expect(
      screen.getByRole('button', { name: 'common.back' }),
    ).toBeInTheDocument();
  });
});
