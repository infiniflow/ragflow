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
import { TenantMembershipStatus } from '@/pages/user-setting/constants';
import { MemoryRouter } from 'react-router';
import { UserFooter } from './user-footer';

const mockTogglePrimarySidebar = jest.fn();
let mockPrimarySidebarCollapsed = false;
let mockExposeApi = true;
let mockExposeApiLoading = false;
let mockTenantData: Array<{ status: string }> = [];

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/components/ragflow-avatar', () => ({
  RAGFlowAvatar: () => <div data-testid="user-avatar" />,
}));

jest.mock('@/ee/hooks/use-private-llm-request', () => ({
  useFetchExposeApi: () => ({
    data: mockExposeApi,
    loading: mockExposeApiLoading,
  }),
}));

jest.mock('@/ee/layouts/components/header-enterprise', () => ({
  EnterpriseHeaderPlanBadge: () => null,
  EnterpriseHeaderTicketsLink: () => (
    <button data-testid="tickets-link" aria-label="header.tickets" />
  ),
  EnterpriseHeaderUpgradeBadge: () => (
    <span data-testid="upgrade-badge">Upgrade</span>
  ),
  EnterpriseSidebarTenantSwitcher: () => null,
}));

jest.mock('@/hooks/use-login-request', () => ({
  useLogout: () => ({ logout: jest.fn() }),
}));

jest.mock('@/hooks/use-user-setting-request', () => ({
  useFetchUserInfo: () => ({
    data: {
      avatar: '',
      nickname: 'Test user',
      email: 'user@example.com',
    },
  }),
  useListTenant: () => ({ data: mockTenantData }),
}));

jest.mock('./use-sidebar-collapse', () => ({
  useSidebarCollapse: () => ({
    collapsed: mockPrimarySidebarCollapsed,
    toggleCollapsed: mockTogglePrimarySidebar,
  }),
}));

jest.mock('./help-menu', () => ({
  HelpMenu: () => <button aria-label="header.help" data-testid="help-menu" />,
}));

jest.mock('./theme-options', () => ({
  ThemeOptions: () => <div data-testid="theme-options" />,
}));

jest.mock('../bell-button', () => ({
  BellButton: () => <button data-testid="invitation-bell" />,
}));

function renderUserFooter() {
  return render(
    <MemoryRouter>
      <UserFooter />
    </MemoryRouter>,
  );
}

describe('UserFooter', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockPrimarySidebarCollapsed = false;
    mockExposeApi = true;
    mockExposeApiLoading = false;
    mockTenantData = [];
  });

  it('collapses the primary sidebar from the bottom bar', () => {
    renderUserFooter();

    fireEvent.click(
      screen.getByRole('button', { name: 'sidebar.collapseSidebar' }),
    );

    expect(mockTogglePrimarySidebar).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId('help-menu')).toBeInTheDocument();
    expect(screen.getByTestId('upgrade-badge')).toBeInTheDocument();
  });

  it('keeps account actions and theme separate from the help menu', () => {
    renderUserFooter();

    fireEvent.keyDown(screen.getByTestId('settings-entrypoint'), {
      key: 'ArrowDown',
    });

    expect(
      screen.getByRole('menuitem', { name: 'setting.profile' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('menuitem', { name: 'setting.api' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('menuitem', { name: 'setting.logout' }),
    ).toBeInTheDocument();
    expect(screen.getByTestId('theme-options')).toBeInTheDocument();
    expect(screen.queryByText('sidebar.language')).not.toBeInTheDocument();
    expect(screen.queryByText('header.github')).not.toBeInTheDocument();
    expect(screen.queryByText('header.discord')).not.toBeInTheDocument();
    expect(screen.queryByText('sidebar.version')).not.toBeInTheDocument();
  });

  it.each([
    { exposeApi: false, loading: false },
    { exposeApi: true, loading: true },
  ])(
    'hides the API item with exposure $exposeApi and loading $loading',
    ({ exposeApi, loading }) => {
      mockExposeApi = exposeApi;
      mockExposeApiLoading = loading;
      renderUserFooter();

      fireEvent.keyDown(screen.getByTestId('settings-entrypoint'), {
        key: 'ArrowDown',
      });

      expect(
        screen.getByRole('menuitem', { name: 'setting.profile' }),
      ).toBeInTheDocument();
      expect(
        screen.queryByRole('menuitem', { name: 'setting.api' }),
      ).not.toBeInTheDocument();
    },
  );
  it('places the invitation bell between the avatar and help when collapsed', () => {
    mockPrimarySidebarCollapsed = true;
    mockTenantData = [{ status: TenantMembershipStatus.Invited }];
    renderUserFooter();

    const avatarButton = screen.getByTestId('settings-entrypoint');
    const bellButton = screen.getByTestId('invitation-bell');
    const helpButton = screen.getByTestId('help-menu');

    expect(bellButton.parentElement).toHaveClass('md:flex-col');
    expect(
      avatarButton.compareDocumentPosition(bellButton) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      bellButton.compareDocumentPosition(helpButton) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it('keeps the tickets entry left of the bell when expanded and above it when collapsed', () => {
    mockTenantData = [{ status: TenantMembershipStatus.Invited }];
    const { unmount } = renderUserFooter();

    const bellButton = screen.getByTestId('invitation-bell');
    const ticketsLink = screen.getByTestId('tickets-link');

    expect(ticketsLink.parentElement).toBe(bellButton.parentElement);
    expect(
      ticketsLink.compareDocumentPosition(bellButton) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    unmount();

    mockPrimarySidebarCollapsed = true;
    renderUserFooter();

    const collapsedBell = screen.getByTestId('invitation-bell');
    const collapsedTickets = screen.getByTestId('tickets-link');

    expect(collapsedBell.parentElement).toHaveClass('md:flex-col');
    expect(
      collapsedTickets.compareDocumentPosition(collapsedBell) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it('expands from the bottom bar and hides Upgrade when collapsed', () => {
    mockPrimarySidebarCollapsed = true;
    renderUserFooter();

    fireEvent.click(
      screen.getByRole('button', { name: 'sidebar.expandSidebar' }),
    );

    expect(mockTogglePrimarySidebar).toHaveBeenCalledTimes(1);
    expect(
      screen.queryByRole('button', { name: 'sidebar.collapseSidebar' }),
    ).not.toBeInTheDocument();
    expect(screen.getByTestId('settings-entrypoint')).toBeInTheDocument();
    expect(screen.getByTestId('upgrade-badge').parentElement).toHaveClass(
      'hidden',
    );
  });
});
