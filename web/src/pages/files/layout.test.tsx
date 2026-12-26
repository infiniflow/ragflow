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
import { MemoryRouter } from 'react-router';

const mockSetFilesSidebarCollapsed = jest.fn();
const mockSetPrimarySidebarCollapsed = jest.fn();
let mockFilesSidebarCollapsed = false;

jest.mock('@/hooks/use-files-sidebar-collapse', () => ({
  useFilesSidebarCollapse: () => ({
    collapsed: mockFilesSidebarCollapsed,
    setCollapsed: mockSetFilesSidebarCollapsed,
  }),
}));

jest.mock('@/layouts/components/app-sidebar/use-sidebar-collapse', () => ({
  useSidebarCollapse: () => ({
    setCollapsed: mockSetPrimarySidebarCollapsed,
  }),
}));

jest.mock('./sidebar', () => ({
  FilesSidebar: ({
    onCollapse,
    onMenuSelect,
  }: {
    onCollapse: () => void;
    onMenuSelect: () => void;
  }) => (
    <aside data-testid="files-sidebar">
      <button type="button" onClick={onCollapse}>
        Collapse
      </button>
      <button type="button" onClick={onMenuSelect}>
        All files
      </button>
    </aside>
  ),
}));

import FilesLayout from './layout';

function renderFilesLayout() {
  return render(
    <MemoryRouter initialEntries={['/files']}>
      <FilesLayout />
    </MemoryRouter>,
  );
}

describe('FilesLayout', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockFilesSidebarCollapsed = false;
  });

  it('wraps the right-hand content in the shared PageFrame', () => {
    const { container } = renderFilesLayout();

    const pageFrame = container.querySelector('.page-frame');
    expect(pageFrame).toHaveClass('h-full', 'bg-bg-base');
    expect(pageFrame?.firstElementChild).toHaveClass(
      'h-full',
      'min-h-0',
      'overflow-hidden',
    );
  });

  it('collapses both sidebars from the Library header control', () => {
    renderFilesLayout();
    expect(mockSetFilesSidebarCollapsed).toHaveBeenCalledWith(false);
    mockSetFilesSidebarCollapsed.mockClear();

    fireEvent.click(screen.getByRole('button', { name: 'Collapse' }));

    expect(mockSetFilesSidebarCollapsed).toHaveBeenCalledWith(true);
    expect(mockSetPrimarySidebarCollapsed).toHaveBeenCalledWith(true);
  });

  it('collapses only the primary sidebar when All files is selected', () => {
    renderFilesLayout();
    mockSetFilesSidebarCollapsed.mockClear();

    fireEvent.click(screen.getByRole('button', { name: 'All files' }));

    expect(mockSetPrimarySidebarCollapsed).toHaveBeenCalledWith(true);
    expect(mockSetFilesSidebarCollapsed).not.toHaveBeenCalled();
  });

  it('hides the Library sidebar while collapsed', () => {
    mockFilesSidebarCollapsed = true;
    renderFilesLayout();

    expect(screen.queryByTestId('files-sidebar')).not.toBeInTheDocument();
  });
});
