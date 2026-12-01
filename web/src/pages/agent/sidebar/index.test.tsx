import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter, Route, Routes as RouterRoutes } from 'react-router';
import { AgentSidebar } from './index';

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
    </MemoryRouter>,
  );

  return { onMenuSelect, onCollapse };
}

describe('AgentSidebar', () => {
  it('shows Version history below Launch for a workflow', () => {
    renderSidebar('/agent/agent-1');

    expect(screen.getAllByRole('link').map((link) => link.textContent)).toEqual(
      [
        'flow.canvas',
        'explore.title',
        'flow.historyVersion',
        'common.configuration',
      ],
    );
    expect(screen.getByRole('link', { name: 'flow.canvas' })).toHaveAttribute(
      'aria-current',
      'page',
    );
    expect(
      screen.getByRole('link', { name: 'flow.historyVersion' }),
    ).toHaveAttribute('href', '/agent/agent-1/version-history');
    expect(
      screen.getByRole('link', { name: 'common.configuration' }),
    ).toHaveAttribute('href', '/agent/agent-1/setting');
  });

  it('shows Version history after Canvas and preserves the pipeline category', () => {
    renderSidebar('/agent/pipeline-1?category=dataflow_canvas');

    expect(screen.getAllByRole('link').map((link) => link.textContent)).toEqual(
      ['flow.canvas', 'flow.historyVersion', 'common.configuration'],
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
    expect(
      screen.getByRole('link', { name: 'common.configuration' }),
    ).toHaveAttribute(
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
      screen.getByRole('link', { name: 'common.configuration' }),
    ).not.toHaveAttribute('aria-current');
  });

  it('marks the current secondary page active', () => {
    renderSidebar('/agent/agent-1/setting');

    expect(
      screen.getByRole('link', { name: 'flow.canvas' }),
    ).not.toHaveAttribute('aria-current');
    expect(
      screen.getByRole('link', { name: 'common.configuration' }),
    ).toHaveAttribute('aria-current', 'page');
  });

  it('keeps the list back button after switching detail sections', () => {
    renderSidebar(
      '/agent/agent-1',
      jest.fn(),
      jest.fn(),
      '/agents?canvas_category=agent',
    );

    fireEvent.click(screen.getByRole('link', { name: 'common.configuration' }));
    fireEvent.click(screen.getByRole('button', { name: 'common.back' }));

    expect(screen.getByText('Agent list')).toBeInTheDocument();
  });

  it('does not show the back button without a list return location', () => {
    renderSidebar('/agent/agent-1');

    expect(
      screen.queryByRole('button', { name: 'common.back' }),
    ).not.toBeInTheDocument();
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
