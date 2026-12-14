import '@/locales/config';
import { render, screen } from '@testing-library/react';
import { TemplateGrid } from './template-grid';

jest.mock('@/components/ui/skeleton', () => ({
  CardSkeleton: () => <div data-testid="card-skeleton" />,
}));

describe('TemplateGrid', () => {
  it('uses equal-height rows without an extra bottom spacer row', () => {
    const { container } = render(
      <TemplateGrid loading={false} isEmpty={false}>
        <div>Template card</div>
      </TemplateGrid>,
    );

    const grid = container.firstElementChild;
    expect(grid).toHaveClass('auto-rows-fr');
    expect(grid?.childElementCount).toBe(1);
  });

  it('shows card skeletons instead of the empty state while loading', () => {
    render(
      <TemplateGrid loading isEmpty>
        <div>Template card</div>
      </TemplateGrid>,
    );

    expect(screen.getAllByTestId('card-skeleton')).toHaveLength(6);
    expect(screen.getByRole('status')).toHaveTextContent(
      'Loading templates...',
    );
    expect(
      screen.queryByText('No templates available'),
    ).not.toBeInTheDocument();
    expect(screen.queryByText('Template card')).not.toBeInTheDocument();
  });

  it('shows the empty state only after loading finishes', () => {
    render(
      <TemplateGrid loading={false} isEmpty>
        <div>Template card</div>
      </TemplateGrid>,
    );

    expect(screen.getByRole('status')).toHaveTextContent(
      'No templates available',
    );
    expect(screen.queryByTestId('card-skeleton')).not.toBeInTheDocument();
  });
});
