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
import { MemorySidebar } from './index';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('../hooks/use-memory-setting', () => ({
  useFetchMemoryBaseConfiguration: () => ({
    data: {
      name: 'Memory title',
      avatar: 'avatar.png',
      description: 'Private description',
      create_time: 1764144000,
    },
  }),
}));

function renderSidebar(
  onMenuSelect: jest.Mock = jest.fn(),
  onCollapse: jest.Mock = jest.fn(),
  returnTo?: string,
) {
  render(
    <MemoryRouter
      initialEntries={[
        {
          pathname: '/memory/memory-setting/memory-1',
          state: { listReturnTo: returnTo },
        },
      ]}
    >
      <TooltipProvider>
        <RouterRoutes>
          <Route
            path="/memory/:section/:id"
            element={
              <MemorySidebar
                onCollapse={onCollapse}
                onMenuSelect={onMenuSelect}
              />
            }
          />
          <Route path="/memories" element={<div>Memory list</div>} />
        </RouterRoutes>
      </TooltipProvider>
    </MemoryRouter>,
  );

  return { onMenuSelect, onCollapse };
}

describe('MemorySidebar', () => {
  it('shows only the title and memory-specific navigation', () => {
    renderSidebar();

    expect(
      screen.getByRole('heading', { name: 'Memory title' }),
    ).toBeInTheDocument();
    expect(screen.queryByText('Private description')).not.toBeInTheDocument();
    expect(
      screen.queryByText(/knowledgeDetails.created/),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole('img')).not.toBeInTheDocument();

    expect(
      screen.getByRole('link', { name: 'memory.sideBar.messages' }),
    ).toHaveAttribute('href', '/memory/memory-message/memory-1');
    expect(
      screen.getByRole('link', { name: 'common.configuration' }),
    ).toHaveAttribute('href', '/memory/memory-setting/memory-1');
  });

  it('shows the back button only with a list return location', () => {
    renderSidebar(jest.fn(), jest.fn(), '/memories');

    fireEvent.click(screen.getByRole('button', { name: 'common.back' }));

    expect(screen.getByText('Memory list')).toBeInTheDocument();
  });

  it('returns to the memory list without a list return location', () => {
    renderSidebar();

    fireEvent.click(screen.getByRole('button', { name: 'common.back' }));

    expect(screen.getByText('Memory list')).toBeInTheDocument();
  });

  it('marks the active route and forwards menu and collapse actions', () => {
    const { onMenuSelect, onCollapse } = renderSidebar();

    const messages = screen.getByRole('link', {
      name: 'memory.sideBar.messages',
    });
    const settings = screen.getByRole('link', {
      name: 'common.configuration',
    });

    expect(messages).not.toHaveAttribute('aria-current');
    expect(settings).toHaveAttribute('aria-current', 'page');

    fireEvent.click(messages);
    fireEvent.click(
      screen.getByRole('button', { name: 'sidebar.collapseSidebar' }),
    );

    expect(onMenuSelect).toHaveBeenCalledTimes(1);
    expect(onCollapse).toHaveBeenCalledTimes(1);
  });
});
