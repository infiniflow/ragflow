import { fireEvent, render, screen } from '@testing-library/react';

import {
  firstAvailableViewMode,
  ViewMode,
  ViewModeLabelKeyMap,
  VisibleViewModes,
} from './constants';
import { ViewModeNav } from './view-mode-nav';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

describe('ViewModeNav', () => {
  const defaultProps = {
    viewMode: ViewMode.LlmWiki,
    open: true,
    onOpenChange: jest.fn(),
    onViewModeChange: jest.fn(),
  };

  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('renders every existing view option and marks the current view', () => {
    render(<ViewModeNav {...defaultProps} />);

    VisibleViewModes.forEach((mode) => {
      expect(
        screen.getByRole('button', { name: ViewModeLabelKeyMap[mode] }),
      ).toBeInTheDocument();
    });
    expect(
      screen.getByRole('button', {
        name: ViewModeLabelKeyMap[ViewMode.LlmWiki],
      }),
    ).toHaveAttribute('aria-pressed', 'true');
    expect(
      screen.getByRole('button', {
        name: ViewModeLabelKeyMap[ViewMode.Graph],
      }),
    ).toHaveAttribute('aria-pressed', 'false');
  });

  it('marks only the views that have data', () => {
    render(
      <ViewModeNav
        {...defaultProps}
        presence={{ wiki: true, mindmap: true }}
      />,
    );

    expect(
      screen.getByTestId(`view-mode-presence-${ViewMode.LlmWiki}`),
    ).toBeInTheDocument();
    expect(
      screen.getByTestId(`view-mode-presence-${ViewMode.MindMap}`),
    ).toBeInTheDocument();
    expect(
      screen.queryByTestId(`view-mode-presence-${ViewMode.Tree}`),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByTestId(`view-mode-presence-${ViewMode.Graph}`),
    ).not.toBeInTheDocument();
  });

  it('selects the clicked view', () => {
    render(<ViewModeNav {...defaultProps} />);

    fireEvent.click(
      screen.getByRole('button', {
        name: ViewModeLabelKeyMap[ViewMode.Graph],
      }),
    );

    expect(defaultProps.onViewModeChange).toHaveBeenCalledWith(ViewMode.Graph);
  });

  it('picks the first artifact view in menu order that has data', () => {
    expect(firstAvailableViewMode({})).toBeNull();
    expect(firstAvailableViewMode({ graph: true, wiki: true })).toBe(
      ViewMode.LlmWiki,
    );
    expect(firstAvailableViewMode({ graph: true, mindmap: true })).toBe(
      ViewMode.Graph,
    );
    const timeline = (Object.values(ViewMode) as string[]).find(
      (mode) => mode === 'timeline',
    );
    if (timeline) {
      expect(firstAvailableViewMode({ timeline: true })).toBe(timeline);
    }
  });

  it('collapses the options and reports expansion changes', () => {
    const { rerender } = render(<ViewModeNav {...defaultProps} />);
    const artifactsTrigger = screen.getByRole('button', {
      name: 'knowledgeCompilation.artifacts',
    });

    fireEvent.click(artifactsTrigger);
    expect(defaultProps.onOpenChange).toHaveBeenCalledWith(false);

    rerender(<ViewModeNav {...defaultProps} open={false} />);
    expect(
      screen.queryByRole('button', {
        name: ViewModeLabelKeyMap[ViewMode.LlmWiki],
      }),
    ).not.toBeInTheDocument();

    fireEvent.click(artifactsTrigger);
    expect(defaultProps.onOpenChange).toHaveBeenCalledWith(true);
  });
});
