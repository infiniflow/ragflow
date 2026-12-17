import { fireEvent, render, screen } from '@testing-library/react';
import { ReasoningSegment, splitReasoningSegments } from '../reasoning-segment';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

describe('splitReasoningSegments', () => {
  it('splits closed think blocks and following answer markdown', () => {
    const segments = splitReasoningSegments(
      '<think>Check table rows</think>\n\nFinal answer here.',
    );

    expect(segments).toEqual([
      { kind: 'think', text: 'Check table rows', closed: true },
      { kind: 'markdown', text: '\n\nFinal answer here.' },
    ]);
  });

  it('captures unclosed streaming think tags', () => {
    const segments = splitReasoningSegments('<think>Still reasoning...');

    expect(segments).toEqual([
      { kind: 'think', text: 'Still reasoning...', closed: false },
    ]);
  });

  it('handles retrieving tags alongside markdown', () => {
    const segments = splitReasoningSegments(
      '<retrieving>Searching docs</retrieving>Answer text',
    );

    expect(segments).toEqual([
      { kind: 'retrieving', text: 'Searching docs', closed: true },
      { kind: 'markdown', text: 'Answer text' },
    ]);
  });

  it('ignores literal <think> tags inside fenced code blocks and inline code spans', () => {
    const md = [
      'Inline `<think>` example.',
      '',
      '```xml',
      '<think>',
      '  <step>sample</step>',
      '```',
      '',
      'Visible paragraph after fence.',
    ].join('\n');

    expect(splitReasoningSegments(md)).toEqual([
      { kind: 'markdown', text: md },
    ]);
  });
});

describe('ReasoningSegment auto-collapse', () => {
  it('opens while unclosed & streaming, then auto-collapses once closed', () => {
    const { rerender } = render(
      <ReasoningSegment
        kind="think"
        text="Reasoning in progress"
        closed={false}
        loading
      />,
    );

    const toggle = screen
      .getByTestId('reasoning-segment-think')
      .querySelector('button[aria-expanded]') as HTMLButtonElement;
    expect(toggle).toHaveAttribute('aria-expanded', 'true');

    rerender(
      <ReasoningSegment
        kind="think"
        text="Reasoning complete"
        closed
        loading
      />,
    );

    expect(toggle).toHaveAttribute('aria-expanded', 'false');
  });

  it('preserves manual user expand after closing', () => {
    const { rerender } = render(
      <ReasoningSegment
        kind="think"
        text="Thought text"
        closed
        loading={false}
      />,
    );

    const toggle = screen
      .getByTestId('reasoning-segment-think')
      .querySelector('button[aria-expanded]') as HTMLButtonElement;
    expect(toggle).toHaveAttribute('aria-expanded', 'false');

    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute('aria-expanded', 'true');

    rerender(
      <ReasoningSegment
        kind="think"
        text="Thought text"
        closed
        loading={false}
      />,
    );
    expect(toggle).toHaveAttribute('aria-expanded', 'true');
  });
});
