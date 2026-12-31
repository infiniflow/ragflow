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

import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import RootLayout from './root-layout';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/ee/layouts/components/header-enterprise', () => ({
  EnterpriseHeaderUpgradeBadge: () => null,
  EnterpriseSidebarTenantSwitcher: () => null,
}));

jest.mock('@/ee/layouts/root-layout-shell', () => ({
  RootLayoutBanner: () => null,
  RootLayoutContent: ({ children }: { children?: React.ReactNode }) => (
    <>{children}</>
  ),
  useRootLayoutChrome: () => ({ showHeader: true }),
}));

jest.mock('@/ee/layouts/components/app-sidebar/organization-nav-group', () => ({
  OrganizationNavGroup: () => null,
}));

jest.mock('./components/app-sidebar/nav-item', () => ({
  IntegrationsNavGroup: () => null,
  NavItemLink: () => null,
}));

jest.mock('./components/app-sidebar/user-footer', () => ({
  UserFooter: () => null,
}));

describe('RootLayout sidebar providers', () => {
  it('renders AppSidebar with the agent sidebar collapse provider', () => {
    render(
      <MemoryRouter initialEntries={['/agent/agent-1']}>
        <RootLayout />
      </MemoryRouter>,
    );

    expect(screen.getByRole('link', { name: 'RAGFlow' })).toBeInTheDocument();
  });
});
