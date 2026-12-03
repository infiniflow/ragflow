import { fireEvent, render, screen } from '@testing-library/react';

const mockNavigateToChat = jest.fn();
const mockNavigateToSearch = jest.fn();
const mockNavigateToAgent = jest.fn();

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/hooks/logic-hooks/navigate-hooks', () => ({
  useNavigatePage: () => ({
    navigateToChat: (id: string) => () => mockNavigateToChat(id),
    navigateToSearch: (id: string) => () => mockNavigateToSearch(id),
    navigateToAgent: (id: string, category: string) => () =>
      mockNavigateToAgent(id, category),
  }),
}));

import { TooltipProvider } from '@/components/ui/tooltip';
import { AgentCategory } from '@/constants/agent';
import { Recents } from './recents';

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
});

function renderRecents() {
  return render(
    <TooltipProvider>
      <Recents />
    </TooltipProvider>,
  );
}

describe('Recents', () => {
  it('navigates each recent record to its destination', () => {
    renderRecents();

    expect(screen.getByText('home.recents')).toBeInTheDocument();

    fireEvent.click(screen.getByText('Chat'));
    fireEvent.click(screen.getByText('Search'));
    fireEvent.click(screen.getByText('Workflow'));
    fireEvent.click(screen.getByText('Pipeline'));

    expect(mockNavigateToChat).toHaveBeenCalledWith('recent-chat-1');
    expect(mockNavigateToSearch).toHaveBeenCalledWith('recent-search-1');
    expect(mockNavigateToAgent).toHaveBeenNthCalledWith(
      1,
      'recent-workflow-1',
      AgentCategory.AgentCanvas,
    );
    expect(mockNavigateToAgent).toHaveBeenNthCalledWith(
      2,
      'recent-pipeline-1',
      AgentCategory.DataflowCanvas,
    );
  });

  it('does not render rename or delete actions on recent cards', () => {
    renderRecents();

    expect(
      screen.queryByTestId('recent-menu-recent-chat-1'),
    ).not.toBeInTheDocument();
    expect(screen.queryByText('common.rename')).not.toBeInTheDocument();
    expect(screen.queryByText('common.delete')).not.toBeInTheDocument();
  });
});
