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

import { TooltipProvider } from '@/components/ui/tooltip';
import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router';

const mockUseFilesSidebarExtraItems = jest.fn();

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/ee/hooks/use-files-sidebar-extra-items', () => ({
  useFilesSidebarExtraItems: () => mockUseFilesSidebarExtraItems(),
}));

import { FilesSidebar } from './index';

function renderSidebar(initialEntry: string) {
  const onCollapse = jest.fn();
  const onMenuSelect = jest.fn();
  const result = render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <TooltipProvider>
        <FilesSidebar onCollapse={onCollapse} onMenuSelect={onMenuSelect} />
      </TooltipProvider>
    </MemoryRouter>,
  );
  return { ...result, onCollapse, onMenuSelect };
}

describe('FilesSidebar', () => {
  beforeEach(() => {
    mockUseFilesSidebarExtraItems.mockReset().mockReturnValue([]);
  });

  it('renders only All files and keeps it selected inside folders', () => {
    const { onMenuSelect } = renderSidebar('/files?folderId=folder-1');

    expect(screen.getByText('sidebar.library')).toBeInTheDocument();
    expect(screen.getAllByRole('link')).toHaveLength(1);
    const allFiles = screen.getByRole('link', {
      name: 'fileManager.allFiles',
    });
    expect(allFiles).toHaveAttribute('href', '/files');
    expect(allFiles).toHaveAttribute('aria-current', 'page');

    fireEvent.click(allFiles);
    expect(onMenuSelect).toHaveBeenCalledTimes(1);
  });

  it('inserts extra items after All files with exclusive active state', () => {
    mockUseFilesSidebarExtraItems.mockReturnValue([
      {
        key: 'extra',
        icon: <span aria-hidden />,
        label: 'Extra item',
        active: true,
        to: '/files?extra=1',
      },
    ]);
    const { onMenuSelect } = renderSidebar('/files?extra=1');

    const links = screen.getAllByRole('link');
    expect(links).toHaveLength(2);
    expect(links[0]).toHaveTextContent('fileManager.allFiles');
    expect(links[0]).not.toHaveAttribute('aria-current');
    expect(links[1]).toHaveTextContent('Extra item');
    expect(links[1]).toHaveAttribute('aria-current', 'page');

    fireEvent.click(links[1]);
    expect(onMenuSelect).toHaveBeenCalledTimes(1);
  });

  it('does not mark All files active on the Skills route', () => {
    renderSidebar('/files/skills');

    expect(
      screen.getByRole('link', { name: 'fileManager.allFiles' }),
    ).not.toHaveAttribute('aria-current');
  });

  it('renders a working collapse control in the header', () => {
    const { onCollapse } = renderSidebar('/files');

    fireEvent.click(
      screen.getByRole('button', { name: 'sidebar.collapseSidebar' }),
    );

    expect(onCollapse).toHaveBeenCalledTimes(1);
  });
});
