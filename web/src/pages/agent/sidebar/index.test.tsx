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
import { AgentSidebar } from './index';

function LocationSearch() {
  const location = useLocation();

  return <output data-testid="location-search">{location.search}</output>;
}

function MockTruncatedText({ children }: { children: React.ReactNode }) {
  return children;
}

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/components/truncated-text', () => ({
  TruncatedText: MockTruncatedText,
}));

function renderSidebar(
  entry: string,
  onMenuSelect: jest.Mock = jest.fn(),
  onCollapse: jest.Mock = jest.fn(),
  returnTo?: string,
) {
  const [pathname, search] = entry.split('?');

  render(
    <MemoryRouter
      initialEntries={[
        {
          pathname,
          search: search ? `?${search}` : '',
          state: returnTo ? { listReturnTo: returnTo } : null,
        },
      ]}
    >
      <RouterRoutes>
        <Route
          path="/agent/:id/*"
          element={
            <AgentSidebar
              title="Agent title"
              onCollapse={onCollapse}
              onMenuSelect={onMenuSelect}
            />
          }
        />
        <Route path="/agents" element={<div>Agent list</div>} />
      </RouterRoutes>
      <LocationSearch />
    </MemoryRouter>,
  );

  return { onMenuSelect, onCollapse };
}

describe('AgentSidebar', () => {
  it('shows Version history below Launch for a workflow', () => {
    renderSidebar('/agent/agent-1');

    expect(screen.getAllByRole('link').map((link) => link.textContent)).toEqual(
      ['flow.canvas', 'explore.title', 'flow.historyVersion', 'flow.setting'],
    );
    expect(screen.getByRole('link', { name: 'flow.canvas' })).toHaveAttribute(
      'aria-current',
      'page',
    );
    expect(
      screen.getByRole('link', { name: 'flow.historyVersion' }),
    ).toHaveAttribute('href', '/agent/agent-1/version-history');
    expect(screen.getByRole('link', { name: 'flow.setting' })).toHaveAttribute(
      'href',
      '/agent/agent-1/setting',
    );
  });

  it('shows Version history after Canvas and preserves the pipeline category', () => {
    renderSidebar('/agent/pipeline-1?category=dataflow_canvas');

    expect(screen.getAllByRole('link').map((link) => link.textContent)).toEqual(
      ['flow.canvas', 'flow.historyVersion', 'flow.setting'],
    );
    expect(
      screen.queryByRole('link', { name: 'explore.title' }),
    ).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'flow.canvas' })).toHaveAttribute(
      'href',
      '/agent/pipeline-1?category=dataflow_canvas',
    );
    expect(
      screen.getByRole('link', { name: 'flow.historyVersion' }),
    ).toHaveAttribute(
      'href',
      '/agent/pipeline-1/version-history?category=dataflow_canvas',
    );
    expect(screen.getByRole('link', { name: 'flow.setting' })).toHaveAttribute(
      'href',
      '/agent/pipeline-1/setting?category=dataflow_canvas',
    );
  });

  it('marks Version history active on its route', () => {
    renderSidebar('/agent/agent-1/version-history');

    expect(
      screen.getByRole('link', { name: 'flow.canvas' }),
    ).not.toHaveAttribute('aria-current');
    expect(
      screen.getByRole('link', { name: 'flow.historyVersion' }),
    ).toHaveAttribute('aria-current', 'page');
    expect(
      screen.getByRole('link', { name: 'flow.setting' }),
    ).not.toHaveAttribute('aria-current');
  });

  it('marks the current secondary page active', () => {
    renderSidebar('/agent/agent-1/setting');

    expect(
      screen.getByRole('link', { name: 'flow.canvas' }),
    ).not.toHaveAttribute('aria-current');
    expect(screen.getByRole('link', { name: 'flow.setting' })).toHaveAttribute(
      'aria-current',
      'page',
    );
  });

  it('keeps the list back button after switching detail sections', () => {
    renderSidebar(
      '/agent/agent-1',
      jest.fn(),
      jest.fn(),
      '/agents?canvas_category=agent',
    );

    fireEvent.click(screen.getByRole('link', { name: 'flow.setting' }));
    fireEvent.click(screen.getByRole('button', { name: 'common.back' }));

    expect(screen.getByText('Agent list')).toBeInTheDocument();
  });

  it('returns to the agent list when opened without a list return location', () => {
    renderSidebar('/agent/agent-1');

    fireEvent.click(screen.getByRole('button', { name: 'common.back' }));

    expect(screen.getByText('Agent list')).toBeInTheDocument();
    expect(screen.getByTestId('location-search')).toHaveTextContent('');
  });

  it('returns to the pipeline tab when a pipeline is opened without a list return location', () => {
    renderSidebar('/agent/pipeline-1?category=dataflow_canvas');

    fireEvent.click(screen.getByRole('button', { name: 'common.back' }));

    expect(screen.getByText('Agent list')).toBeInTheDocument();
    expect(screen.getByTestId('location-search')).toHaveTextContent(
      '?canvas_category=dataflow_canvas',
    );
  });

  it('notifies menu selection and secondary sidebar collapse separately', () => {
    const { onMenuSelect, onCollapse } = renderSidebar('/agent/agent-1');

    fireEvent.click(screen.getByRole('link', { name: 'explore.title' }));
    expect(onMenuSelect).toHaveBeenCalledTimes(1);
    expect(onCollapse).not.toHaveBeenCalled();

    fireEvent.click(
      screen.getByRole('button', { name: 'sidebar.collapseSidebar' }),
    );
    expect(onCollapse).toHaveBeenCalledTimes(1);
  });
});
