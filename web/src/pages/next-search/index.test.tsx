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
import { MemoryRouter, Route, Routes as RouterRoutes } from 'react-router';
import SearchPage from './index';

const mockShowEmbedModal = jest.fn();
const mockHideEmbedModal = jest.fn();
const mockSetSearchSidebarCollapsed = jest.fn();
const mockSetPrimarySidebarCollapsed = jest.fn();
let mockSearchSidebarCollapsed = false;
let mockSettingsRequired = false;

function MockSearchHome() {
  return <div data-testid="mock-search-home" />;
}

function MockSearchingPage() {
  return <div data-testid="mock-searching-page" />;
}

function MockSearchSetting({ onClose }: { onClose: () => void }) {
  return (
    <section data-testid="search-detail-settings">
      <button type="button" onClick={onClose}>
        Close settings
      </button>
    </section>
  );
}

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('@/hooks/use-search-sidebar-collapse', () => ({
  useSearchSidebarCollapse: () => ({
    collapsed: mockSearchSidebarCollapsed,
    setCollapsed: mockSetSearchSidebarCollapsed,
  }),
}));
jest.mock('@/layouts/components/app-sidebar/use-sidebar-collapse', () => ({
  useSidebarCollapse: () => ({
    setCollapsed: mockSetPrimarySidebarCollapsed,
  }),
}));
jest.mock('@/hooks/use-user-setting-request', () => ({
  useFetchUserInfo: () => ({ data: { nickname: 'KiKi' } }),
}));
jest.mock('../next-searches/hooks', () => ({
  useFetchSearchDetail: () => ({
    data: { id: 'search-1', name: 'Search demo kiki' },
  }),
}));
jest.mock('./hooks', () => ({
  useCheckSettings: () => ({ openSetting: mockSettingsRequired }),
}));
jest.mock('@/components/embed-dialog/use-show-embed-dialog', () => ({
  useShowEmbedModal: () => ({
    showEmbedModal: mockShowEmbedModal,
    hideEmbedModal: mockHideEmbedModal,
    embedVisible: false,
    beta: '',
  }),
}));
jest.mock('./embed-app-modal', () => ({
  __esModule: true,
  default: () => null,
}));
jest.mock('./search-home', () => ({
  __esModule: true,
  default: MockSearchHome,
}));
jest.mock('./searching', () => ({
  __esModule: true,
  default: MockSearchingPage,
}));
jest.mock('./search-setting', () => ({
  SearchSetting: MockSearchSetting,
}));

function renderSearchPage(returnTo?: string) {
  return render(
    <MemoryRouter
      initialEntries={[
        {
          pathname: '/search/search-1',
          state: returnTo ? { listReturnTo: returnTo } : null,
        },
      ]}
    >
      <TooltipProvider>
        <RouterRoutes>
          <Route path="/search/:id" element={<SearchPage />} />
          <Route path="/searches" element={<div>Search list</div>} />
        </RouterRoutes>
      </TooltipProvider>
    </MemoryRouter>,
  );
}

describe('Search detail layout', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockSearchSidebarCollapsed = false;
    mockSettingsRequired = false;
  });

  it('switches between search and settings without replacing the shared chrome', () => {
    renderSearchPage();

    expect(screen.getByText('Search demo kiki')).toBeInTheDocument();
    expect(screen.getByTestId('mock-search-home')).toBeInTheDocument();
    const embedButton = screen.getByTestId('search-detail-embed-open');
    const contentFrame = screen.getByTestId('search-detail-content-frame');

    const configurationButton = screen.getByRole('button', {
      name: 'common.configuration',
    });
    fireEvent.click(configurationButton);

    expect(configurationButton).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByTestId('search-detail-settings')).toBeInTheDocument();
    expect(screen.queryByTestId('mock-search-home')).not.toBeInTheDocument();
    expect(screen.getByTestId('search-detail-embed-open')).toBe(embedButton);
    expect(screen.getByTestId('search-detail-content-frame')).toBe(
      contentFrame,
    );
    expect(mockSetPrimarySidebarCollapsed).toHaveBeenCalledWith(true);

    fireEvent.click(screen.getByTestId('search-menu-search'));

    expect(screen.getByTestId('mock-search-home')).toBeInTheDocument();
    expect(
      screen.queryByTestId('search-detail-settings'),
    ).not.toBeInTheDocument();
  });

  it('keeps the search view visible when configuration is incomplete', () => {
    mockSettingsRequired = true;
    renderSearchPage();

    expect(screen.getByTestId('mock-search-home')).toBeInTheDocument();
    expect(
      screen.queryByTestId('search-detail-settings'),
    ).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('search-menu-settings'));
    expect(screen.getByTestId('search-detail-settings')).toBeInTheDocument();
  });

  it('uses the existing Embed into webpage entry', () => {
    renderSearchPage();

    expect(screen.getByText('common.embedIntoSite')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('search-detail-embed-open'));

    expect(mockShowEmbedModal).toHaveBeenCalledTimes(1);
  });

  it('returns to the search list from the secondary sidebar header', () => {
    renderSearchPage('/searches');

    fireEvent.click(screen.getByRole('button', { name: 'common.back' }));

    expect(screen.getByText('Search list')).toBeInTheDocument();
  });

  it('returns to the search list when opened without a list return location', () => {
    renderSearchPage();

    fireEvent.click(screen.getByRole('button', { name: 'common.back' }));

    expect(screen.getByText('Search list')).toBeInTheDocument();
  });

  it('collapses both sidebars from the secondary sidebar header', () => {
    renderSearchPage();

    fireEvent.click(
      screen.getByRole('button', { name: 'sidebar.collapseSidebar' }),
    );

    expect(mockSetSearchSidebarCollapsed).toHaveBeenCalledWith(true);
    expect(mockSetPrimarySidebarCollapsed).toHaveBeenCalledWith(true);
  });

  it('keeps search content mounted when the secondary sidebar is collapsed', () => {
    mockSearchSidebarCollapsed = true;
    renderSearchPage();

    expect(
      screen.queryByTestId('search-detail-sidebar'),
    ).not.toBeInTheDocument();
    expect(screen.getByTestId('mock-search-home')).toBeInTheDocument();
  });
});
