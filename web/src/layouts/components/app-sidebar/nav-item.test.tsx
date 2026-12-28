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
import { LucidePlug } from 'lucide-react';
import { Link, MemoryRouter } from 'react-router';
import {
  CollapsibleNavGroup,
  IntegrationsNavGroup,
  NavItemLink,
} from './nav-item';
import { McpIcon, ModelIcon } from './nav-icons';
import { NavItems, NavItemKey } from './navigation';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

let mockCollapsed = false;
let mockFeatureFlags = {
  loading: false,
  chatChannelsEnabled: true,
  dataSourceSyncEnabled: true,
};

beforeEach(() => {
  mockCollapsed = false;
  mockFeatureFlags = {
    loading: false,
    chatChannelsEnabled: true,
    dataSourceSyncEnabled: true,
  };
});
jest.mock('./use-sidebar-collapse', () => ({
  useSidebarCollapse: () => ({ collapsed: mockCollapsed }),
}));

jest.mock('@/hooks/use-system-request', () => ({
  useFeatureFlags: () => mockFeatureFlags,
}));

jest.mock('@/ee/hooks/use-visible-integration-children', () => ({
  useVisibleIntegrationChildren: (items: unknown[]) => items,
}));

const Children = [
  {
    key: 'model',
    path: '/integrations/model',
    labelKey: 'Model',
    icon: ModelIcon,
  },
  { key: 'mcp', path: '/integrations/mcp', labelKey: 'MCP', icon: McpIcon },
];

function renderGroup(initialPath: string) {
  return render(
    <MemoryRouter initialEntries={[initialPath]}>
      <TooltipProvider>
        <CollapsibleNavGroup
          id="integrations-nav-children"
          labelKey="Integrations"
          icon={LucidePlug}
          items={Children}
        />
        <Link to="/">Outside</Link>
        <Link to="/integrations/model">Model page</Link>
        <Link to="/integrations/mcp">MCP page</Link>
      </TooltipProvider>
    </MemoryRouter>,
  );
}

describe('NavItemLink', () => {
  it('opens Studio with the Compilation tab selected', () => {
    const studioItem = NavItems.find((item) => item.key === NavItemKey.Studio)!;

    render(
      <MemoryRouter initialEntries={['/agents?canvas_category=agent_canvas']}>
        <TooltipProvider>
          <NavItemLink item={studioItem} />
        </TooltipProvider>
      </MemoryRouter>,
    );

    expect(
      screen.getByRole('link', { name: 'sidebar.studio' }),
    ).toHaveAttribute(
      'href',
      '/agents?canvas_category=compilation_template_group',
    );
  });
});

describe('CollapsibleNavGroup children', () => {
  it('renders each child with its own icon', () => {
    renderGroup('/integrations/model');

    expect(
      screen
        .getByRole('link', { name: 'MCP' })
        .querySelector('use[xlink\\:href="#icon-mcp"]'),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('link', { name: 'MCP' }).querySelector('svg'),
    ).toHaveClass('size-5', 'scale-[1.2]');
    expect(
      screen
        .getByRole('link', { name: 'Model' })
        .querySelector('use[xlink\\:href="#icon-models"]'),
    ).toBeInTheDocument();
  });

  it('aligns the child highlight with the parent icon when expanded', () => {
    renderGroup('/integrations/model');

    expect(document.getElementById('integrations-nav-children')).toHaveClass(
      'md:ps-2.5',
    );
  });

  it('shows only icons when the sidebar is collapsed', () => {
    mockCollapsed = true;
    renderGroup('/integrations/model');

    expect(
      screen
        .getByRole('link', { name: 'Model' })
        .querySelector('use[xlink\\:href="#icon-models"]'),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('link', { name: 'MCP' }).querySelector('use'),
    ).toBeInTheDocument();
    expect(
      document.getElementById('integrations-nav-children'),
    ).not.toHaveClass('md:ps-2.5');
    // Children share the top-level rail geometry so their icons line up.
    expect(screen.getByRole('link', { name: 'Model' })).toHaveClass('size-10');
    expect(
      screen.getByRole('link', { name: 'Model' }).querySelector('svg'),
    ).toHaveClass('size-5');
  });
});

describe('CollapsibleNavGroup', () => {
  it('expands after navigating to another child even when manually collapsed', () => {
    renderGroup('/integrations/model');

    const group = screen.getByRole('button', { name: 'Integrations' });
    expect(group).toHaveAttribute('aria-expanded', 'true');

    fireEvent.click(group);
    expect(group).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByRole('link', { name: 'MCP' })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('link', { name: 'MCP page' }));
    expect(group).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('link', { name: 'MCP' })).toHaveAttribute(
      'aria-current',
      'page',
    );
  });

  it('expands when entering a child route and preserves expansion when leaving it', () => {
    renderGroup('/');

    const group = screen.getByRole('button', { name: 'Integrations' });
    expect(group).toHaveAttribute('aria-expanded', 'false');

    fireEvent.click(screen.getByRole('link', { name: 'Model page' }));
    expect(group).toHaveAttribute('aria-expanded', 'true');

    fireEvent.click(screen.getByRole('link', { name: 'Outside' }));
    expect(group).toHaveAttribute('aria-expanded', 'true');
  });
});

describe('IntegrationsNavGroup feature flags', () => {
  const renderIntegrations = () =>
    render(
      <MemoryRouter initialEntries={['/integrations/model']}>
        <TooltipProvider>
          <IntegrationsNavGroup />
        </TooltipProvider>
      </MemoryRouter>,
    );

  it('hides data-source when dataSourceSyncEnabled is false while keeping chat-channel', () => {
    mockFeatureFlags = {
      loading: false,
      chatChannelsEnabled: true,
      dataSourceSyncEnabled: false,
    };
    renderIntegrations();

    expect(screen.queryByText('setting.dataSources')).not.toBeInTheDocument();
    expect(screen.getByText('setting.chatChannels')).toBeInTheDocument();
  });

  it('hides chat-channel when chatChannelsEnabled is false while keeping data-source', () => {
    mockFeatureFlags = {
      loading: false,
      chatChannelsEnabled: false,
      dataSourceSyncEnabled: true,
    };
    renderIntegrations();

    expect(screen.getByText('setting.dataSources')).toBeInTheDocument();
    expect(screen.queryByText('setting.chatChannels')).not.toBeInTheDocument();
  });
});
