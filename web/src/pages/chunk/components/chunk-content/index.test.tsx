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
import { ChunkTextMode } from '../../constant';
import ChunkContent from './index';

jest.mock('./index.module.less', () => ({
  container: 'container',
  original: 'original',
  collapsed: 'collapsed',
  rendered: 'rendered',
}));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

describe('ChunkContent views and lifecycle', () => {
  it('collapses automatic fallback and expands it without changing the source', () => {
    const source = '$' + 'x'.repeat(5000) + '$';
    const { container, rerender } = render(
      <ChunkContent content={source} textMode={ChunkTextMode.Ellipse} />,
    );
    const original = () => container.querySelector('[data-chunk-original]');
    expect(screen.getByRole('status')).toHaveTextContent('chunk.contentFailed');
    expect(original()).toHaveClass('collapsed');
    expect(original()?.textContent).toBe(source);
    fireEvent.click(
      screen.getByRole('button', { name: 'chunk.expandContent' }),
    );
    expect(original()).not.toHaveClass('collapsed');
    expect(original()?.textContent).toBe(source);
    fireEvent.click(
      screen.getByRole('button', { name: 'chunk.collapseContent' }),
    );
    expect(original()).toHaveClass('collapsed');
    fireEvent.click(screen.getByRole('button', { name: 'chunk.originalView' }));
    expect(original()).not.toHaveClass('collapsed');
    fireEvent.click(screen.getByRole('button', { name: 'chunk.renderedView' }));
    expect(original()).toHaveClass('collapsed');
    rerender(<ChunkContent content={source} textMode={ChunkTextMode.Full} />);
    expect(original()).not.toHaveClass('collapsed');
    expect(original()?.textContent).toBe(source);
  });

  it('returns a remounted virtual row to the rendered collapsed view', () => {
    const source = '$x_1$\n' + 'Synthetic text\n'.repeat(10);
    const first = render(
      <ChunkContent content={source} textMode={ChunkTextMode.Ellipse} />,
    );
    fireEvent.click(
      screen.getByRole('button', { name: 'chunk.expandContent' }),
    );
    fireEvent.click(screen.getByRole('button', { name: 'chunk.originalView' }));
    first.unmount();
    const second = render(
      <ChunkContent content={source} textMode={ChunkTextMode.Ellipse} />,
    );
    expect(second.container.querySelector('.katex')).toBeInTheDocument();
    expect(second.container.querySelector('[data-chunk-original]')).toBeNull();
    expect(
      screen.getByRole('button', { name: 'chunk.expandContent' }),
    ).toHaveAttribute('aria-expanded', 'false');
  });

  it.each([
    '$x<y > z$',
    '$ x<y $',
    '$a<b>c$',
    '\\(a<b>c\\)',
    '<table><tr><td>$x<y > z$</td></tr></table>',
  ])(
    'shows the entire default source at a math/HTML boundary: %s',
    (source) => {
      const { container } = render(
        <ChunkContent content={source} textMode={ChunkTextMode.Full} />,
      );
      expect(
        container.querySelector('[data-chunk-rendered]')?.textContent,
      ).toBe(source);
      if (source !== '$ x<y $')
        expect(screen.getByRole('status')).toHaveTextContent(
          'chunk.formulaFailed',
        );
      expect(container.querySelector('.katex,table')).toBeNull();
    },
  );
  it('shows the exact read-only source without propagating controls', () => {
    const original = '<table><tr><td>$x_1$</td></tr></table>\\ $';
    const click = jest.fn();
    const { container } = render(
      <section onClick={click}>
        <ChunkContent content={original} textMode={ChunkTextMode.Ellipse} />
      </section>,
    );
    fireEvent.click(
      screen.getByRole('button', { name: 'chunk.expandContent' }),
    );
    expect(click).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'chunk.originalView' }));
    expect(container.querySelector('[data-chunk-original]')?.textContent).toBe(
      original,
    );
    expect(container.querySelector('textarea,input')).toBeNull();
    expect(click).not.toHaveBeenCalled();
    fireEvent.click(container.querySelector('[data-chunk-original]')!);
    expect(click).toHaveBeenCalledTimes(1);
  });

  it('resets view on a same-id content change and recovers from whole-content failure', () => {
    const { container, rerender } = render(
      <ChunkContent content="$x_1$" textMode={ChunkTextMode.Full} />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'chunk.originalView' }));
    rerender(<ChunkContent content="$y_2$" textMode={ChunkTextMode.Full} />);
    expect(container.querySelector('.katex')).not.toBeNull();
    const huge = '$' + 'x'.repeat(5000) + '$';
    rerender(<ChunkContent content={huge} textMode={ChunkTextMode.Full} />);
    expect(screen.getByRole('status')).toHaveTextContent('chunk.contentFailed');
    expect(container.querySelector('[data-chunk-original]')?.textContent).toBe(
      huge,
    );
    rerender(<ChunkContent content="$z_3$" textMode={ChunkTextMode.Full} />);
    expect(container.querySelector('.katex')).not.toBeNull();
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('provides an accessible failure prompt and literal HTML source', () => {
    const { container } = render(
      <ChunkContent
        content={'$\\unknown$<img src=x onerror=alert(1)>'}
        textMode={ChunkTextMode.Full}
      />,
    );
    expect(screen.getByRole('status')).toHaveTextContent('chunk.formulaFailed');
    expect(
      container.querySelector('[data-chunk-math="failed"]'),
    ).toHaveTextContent('$\\unknown$');
    expect(container.querySelector('img')).toBeNull();
  });
});
