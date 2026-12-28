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
import { DatasetCard } from './dataset-card';

const mockSetPrimarySidebarCollapsed = jest.fn();
const mockNavigateToDataset = jest.fn();

function MockHomeCard({ onClick }: { onClick: () => void }) {
  return (
    <button data-testid="dataset-card" onClick={onClick}>
      Dataset card
    </button>
  );
}

function MockDatasetDropdown({ children }: { children: React.ReactNode }) {
  return children;
}

jest.mock('@/components/home-card', () => ({
  HomeCard: MockHomeCard,
}));
jest.mock('@/components/more-button', () => ({
  MoreButton: () => null,
}));
jest.mock('@/components/shared-badge', () => ({
  SharedBadge: () => null,
}));
jest.mock('@/hooks/logic-hooks/navigate-hooks', () => ({
  useNavigatePage: () => ({
    navigateToDataset: (id: string) => () => mockNavigateToDataset(id),
  }),
}));
jest.mock('@/layouts/components/app-sidebar/use-sidebar-collapse', () => ({
  useSidebarCollapse: () => ({
    setCollapsed: mockSetPrimarySidebarCollapsed,
  }),
}));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('./dataset-dropdown', () => ({
  DatasetDropdown: MockDatasetDropdown,
}));

describe('DatasetCard navigation', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('collapses the primary sidebar before navigating to dataset detail', () => {
    render(
      <DatasetCard
        dataset={{ id: 'dataset-1' } as never}
        showDatasetRenameModal={jest.fn()}
        showDatasetDuplicateModal={jest.fn()}
        showPrivilegeModal={jest.fn()}
      />,
    );

    fireEvent.click(screen.getByTestId('dataset-card'));

    expect(mockSetPrimarySidebarCollapsed).toHaveBeenCalledWith(true);
    expect(mockNavigateToDataset).toHaveBeenCalledWith('dataset-1');
    expect(
      mockSetPrimarySidebarCollapsed.mock.invocationCallOrder[0],
    ).toBeLessThan(mockNavigateToDataset.mock.invocationCallOrder[0]);
  });
});
