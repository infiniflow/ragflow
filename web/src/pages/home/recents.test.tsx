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

const mockNavigateToChat = jest.fn();
const mockNavigateToDataset = jest.fn();
const mockNavigateToMemory = jest.fn();
const mockNavigateToSearch = jest.fn();
const mockNavigateToAgent = jest.fn();

const mockUseFetchRecentApps = jest.fn();

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/hooks/logic-hooks/navigate-hooks', () => ({
  useNavigatePage: () => ({
    navigateToChat: (id: string) => () => mockNavigateToChat(id),
    navigateToDataset: (id: string) => () => mockNavigateToDataset(id),
    navigateToMemory: (id: string) => () => mockNavigateToMemory(id),
    navigateToSearch: (id: string) => () => mockNavigateToSearch(id),
    navigateToAgent: (id: string, category: string) => () =>
      mockNavigateToAgent(id, category),
  }),
}));

jest.mock('@/hooks/use-recent-app-request', () => ({
  useFetchRecentApps: () => mockUseFetchRecentApps(),
}));

import { TooltipProvider } from '@/components/ui/tooltip';
import { AgentCategory } from '@/constants/agent';
import { RecentAppType } from '@/interfaces/database/recent-app';
import { Recents } from './recents';

const RecentApps = [
  {
    id: 'dataset-1',
    type: RecentAppType.Dataset,
    name: 'Dataset',
    update_time: 50,
  },
  {
    id: 'memory-1',
    type: RecentAppType.Memory,
    name: 'Memory',
    update_time: 40,
  },
  { id: 'chat-1', type: RecentAppType.Chat, name: 'Chat', update_time: 30 },
  {
    id: 'search-1',
    type: RecentAppType.Search,
    name: 'Search',
    update_time: 20,
  },
  { id: 'agent-1', type: RecentAppType.Agent, name: 'Agent', update_time: 10 },
];

beforeAll(() => {
  global.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  if (!Element.prototype.hasPointerCapture) {
    Element.prototype.hasPointerCapture = () => false;
  }
  if (!Element.prototype.scrollIntoView) {
    Element.prototype.scrollIntoView = () => {};
  }
});

beforeEach(() => {
  jest.clearAllMocks();
  mockUseFetchRecentApps.mockReturnValue({
    recentApps: RecentApps,
    isLoading: false,
  });
});

function renderRecents() {
  return render(
    <TooltipProvider>
      <Recents />
    </TooltipProvider>,
  );
}

describe('Recents', () => {
  it('navigates each recent app to its destination', () => {
    renderRecents();

    expect(screen.getByText('home.recents')).toBeInTheDocument();

    fireEvent.click(screen.getByText('Dataset'));
    fireEvent.click(screen.getByText('Memory'));
    fireEvent.click(screen.getByText('Chat'));
    fireEvent.click(screen.getByText('Search'));
    fireEvent.click(screen.getByText('Agent'));

    expect(mockNavigateToDataset).toHaveBeenCalledWith('dataset-1');
    expect(mockNavigateToMemory).toHaveBeenCalledWith('memory-1');
    expect(mockNavigateToChat).toHaveBeenCalledWith('chat-1');
    expect(mockNavigateToSearch).toHaveBeenCalledWith('search-1');
    expect(mockNavigateToAgent).toHaveBeenCalledWith(
      'agent-1',
      AgentCategory.AgentCanvas,
    );
  });

  it('shows the empty state when there are no recent apps', () => {
    mockUseFetchRecentApps.mockReturnValue({
      recentApps: [],
      isLoading: false,
    });

    renderRecents();

    expect(screen.getByText('home.noRecents')).toBeInTheDocument();
    expect(
      screen.queryByTestId('recent-card-dataset-1'),
    ).not.toBeInTheDocument();
  });

  it('does not show the empty state while loading', () => {
    mockUseFetchRecentApps.mockReturnValue({
      recentApps: undefined,
      isLoading: true,
    });

    renderRecents();

    expect(screen.queryByText('home.noRecents')).not.toBeInTheDocument();
  });

  it('does not render rename or delete actions on recent cards', () => {
    renderRecents();

    expect(
      screen.queryByTestId('recent-menu-dataset-1'),
    ).not.toBeInTheDocument();
    expect(screen.queryByText('common.rename')).not.toBeInTheDocument();
    expect(screen.queryByText('common.delete')).not.toBeInTheDocument();
  });
});
