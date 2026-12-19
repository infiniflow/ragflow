import { render, screen } from '@testing-library/react';

import {
  MarkdownReferencePreview,
  MarkdownReferenceRenderer,
  MarkdownReferenceText,
} from '../reference-text';

jest.mock('react-markdown', () => ({ __esModule: true, default: () => null }));

it('updates a citation in place when its renderer changes', () => {
  const { rerender } = render(
    <MarkdownReferenceRenderer.Provider value={(text) => <em>{text}</em>}>
      <MarkdownReferenceText>[1]</MarkdownReferenceText>
    </MarkdownReferenceRenderer.Provider>,
  );
  const citation = screen.getByText('[1]');

  rerender(
    <MarkdownReferenceRenderer.Provider value={(text) => <em>引用 {text}</em>}>
      <MarkdownReferenceText>[1]</MarkdownReferenceText>
    </MarkdownReferenceRenderer.Provider>,
  );

  expect(screen.getByText('引用 [1]')).toBe(citation);
});

it('only renders citation preview content when its child is mounted', () => {
  const renderPreview = jest.fn(() => <span>出处</span>);
  const preview = <MarkdownReferencePreview render={renderPreview} />;
  const { rerender } = render(<div />);
  expect(renderPreview).not.toHaveBeenCalled();

  rerender(<div>{preview}</div>);
  expect(screen.getByText('出处')).toBeInTheDocument();
  expect(renderPreview).toHaveBeenCalledTimes(1);
});
