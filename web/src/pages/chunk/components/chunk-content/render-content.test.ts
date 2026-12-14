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

import { renderChunkContent } from './render-content';

function render(source: string) {
  const result = renderChunkContent(source, 'Formula failed');
  const root = document.createElement('div');
  root.innerHTML = result.html;
  return { ...result, root };
}

describe('chunk content math and HTML boundaries', () => {
  it.each([
    ['$x_1$', 'inline'],
    ['\\(x_1\\)', 'inline'],
    ['$$x_1$$', 'display'],
    ['\\[x_1\\]', 'display'],
  ])('uses the intended display mode for %s', (source, mode) => {
    expect(
      render(source)
        .root.querySelector('[data-chunk-math]')
        ?.getAttribute('data-chunk-math'),
    ).toBe(mode);
  });

  it('decodes math entities once without activating encoded surrounding markup', () => {
    const { root } = render(
      '&lt;script&gt;alert(1)&lt;/script&gt; $x &amp;lt; y$',
    );
    expect(root.querySelector('script')).toBeNull();
    expect(root.textContent).toContain('<script>alert(1)</script>');
    // &amp;lt; becomes &lt;, not <; KaTeX rejects the remaining alignment character.
    expect(root.querySelector('[data-chunk-math="failed"]')?.textContent).toBe(
      '$x &amp;lt; y$',
    );
  });

  it.each(['$x_1$', '$$x^2$$', '\\(x+1\\)', '\\[x+1\\]'])(
    'renders %s',
    (source) => {
      const { root, failures } = render(source);
      expect(root.querySelectorAll('.katex')).toHaveLength(1);
      expect(failures).toBe(0);
    },
  );

  it.each(['$a < b$', '$a > b$', '$a \\& b$', '$a &lt; b$', '$a &gt; b$'])(
    'preserves comparison input %s',
    (source) => {
      const { root } = render(source);
      expect(root.querySelector('annotation')?.textContent).toBe(
        source.slice(1, -1).replace('&lt;', '<').replace('&gt;', '>'),
      );
    },
  );

  it.each([
    ['$x&lt;y &gt; z$', 'x<y > z'],
    ['$$x&lt;y &gt; z$$', 'x<y > z'],
    ['\\(a&lt;b&gt;c\\)', 'a<b>c'],
    ['\\[a&lt;b&gt;c\\]', 'a<b>c'],
    ['$x < y > z$', 'x < y > z'],
  ])(
    'renders comparisons without consuming adjacent prose: %s',
    (source, math) => {
      const { root, failures } = render(
        `<table><tr><td>before${source}after</td></tr></table>`,
      );
      expect(root.querySelector('annotation')?.textContent).toBe(math);
      expect(root.querySelectorAll('td')).toHaveLength(1);
      expect(root.textContent?.startsWith('before')).toBe(true);
      expect(root.textContent?.endsWith('after')).toBe(true);
      expect(failures).toBe(0);
    },
  );

  it.each([
    'Cost $10 and $20.',
    'Price $10-$20',
    'Price $1,000.50–$2,000.75',
    'Price $10—$20',
    'Price $10-$20-$30',
    '\\$x_1\\$',
    '$ 20 $',
    '$3.9$',
    'plain &lt;script&gt;',
  ])('keeps ambiguous / escaped prose %s', (source) => {
    const { root } = render(source);
    expect(root.querySelector('.katex')).toBeNull();
    expect(root.querySelector('script')).toBeNull();
    expect(root.textContent).toBe(
      source.replace('&lt;', '<').replace('&gt;', '>'),
    );
  });

  it('preserves a currency range beside valid math without losing either dollar', () => {
    const { root, failures } = render(
      'Price $10-$20; formula $x_1$ then $10-20$',
    );
    expect(root.textContent?.startsWith('Price $10-$20; formula ')).toBe(true);
    expect(
      Array.from(root.querySelectorAll('annotation'), (el) => el.textContent),
    ).toEqual(['x_1', '10-20']);
    expect(failures).toBe(0);
  });

  it.each(['textarea', 'title', 'script', 'style'])(
    'keeps tag-like text opaque inside %s and renders math after its end',
    (tag) => {
      const { root, failures } = render(
        `<table><tr><td><${tag}><code><!-- </pre>$z_0$</${tag.toUpperCase()}>$x_1$</td></tr></table>`,
      );
      expect(root.querySelectorAll('.katex')).toHaveLength(1);
      expect(root.querySelector('annotation')?.textContent).toBe('x_1');
      expect(failures).toBe(0);
      expect(root.textContent).not.toMatch(/RAGMATH[0-9a-f]+Z/);
    },
  );

  it('renders the formula after the exact textarea review example', () => {
    const { root, failures } = render('<textarea><code></textarea>$x_1$');
    expect(root.querySelectorAll('.katex')).toHaveLength(1);
    expect(root.querySelector('annotation')?.textContent).toBe('x_1');
    expect(failures).toBe(0);
  });

  it('retains main plain-text tag escaping and retrieval highlights', () => {
    const { root, failures } = render(
      '<<RF-SPLIT>> <custom>text</custom> <em>hit</em> $x_1$',
    );
    expect(
      root.textContent?.startsWith('<<RF-SPLIT>> <custom>text</custom> hit '),
    ).toBe(true);
    expect(root.querySelector('custom')).toBeNull();
    expect(root.querySelector('em')?.textContent).toBe('hit');
    expect(root.querySelector('annotation')?.textContent).toBe('x_1');
    expect(failures).toBe(0);
  });

  it('does not cross tags, cells, comments, code or pre', () => {
    const { root } = render(
      '<table><tr><td>$x</td><td>y$</td></tr></table><code>$x_1$</code><pre>$$y^2$$</pre><!-- $z$ --><b title="$q_1$">plain</b>',
    );
    expect(root.querySelector('.katex')).toBeNull();
    // An unfinished candidate reaches markup. Preserve the complete safe source
    // rather than guessing whether the markup belongs to math or structure.
    expect(root.textContent).toBe(
      '<table><tr><td>$x</td><td>y$</td></tr></table><code>$x_1$</code><pre>$$y^2$$</pre><!-- $z$ --><b title="$q_1$">plain</b>',
    );
  });

  it.each([
    '$x<y > z$',
    '$$x<y > z$$',
    '\\(a<b>c\\)',
    '\\[a<b>c\\]',
    '$a<b>c$',
    '<table><tr><td>$x<y > z$</td></tr></table>',
    '<table><tr><td>$x</td><td>y$</td></tr></table>',
    '$x<span>y</span>$',
    'before $ x<y > z$ after',
  ])(
    'preserves the whole visible source at an ambiguous HTML boundary: %s',
    (source) => {
      const { root, failures } = render(source);
      expect(root.textContent).toBe(source);
      expect(failures).toBeGreaterThan(0);
      expect(root.querySelector('.katex,table,span')).toBeNull();
      expect(root.textContent).not.toMatch(/RAGMATH[0-9a-f]+Z/);
    },
  );

  it.each(['$ x<y $', '$ x&lt;y $', '$x<y $', '$ x<y', '$10 <y'])(
    'protects ambiguous and unfinished dollar fragments as exact visible text: %s',
    (source) => {
      const { root } = render(source);
      expect(root.textContent).toBe(source);
      expect(root.querySelector('.katex')).toBeNull();
    },
  );

  it.each([
    '<code/>$x_1$',
    '<pre/>$x_1$',
    '<code/>$x_1$</code>after',
    '<pre/>$x_1$</pre>after',
    '<code><pre/>$x_1$</pre></code>',
    '<pre><code>$x_1$</code></pre>',
    '<code><b>$x_1$</b></code>',
  ])('keeps HTML code/pre contents literal: %s', (source) => {
    const { root, failures } = render(
      `<table><tr><td>${source}</td></tr></table>`,
    );
    expect(root.querySelector('.katex')).toBeNull();
    expect(root.textContent).toBe(source.replace(/<[^>]*>/g, ''));
    expect(failures).toBe(0);
    expect(root.textContent).not.toMatch(/RAGMATH[0-9a-f]+Z/);
  });

  it('checks parsed DOM ancestors after HTML repairs literal-element nesting', () => {
    const { root } = render(
      '<table><tr><td><code><pre></code>$x_1$</pre>after</td></tr></table>',
    );
    expect(root.querySelector('pre')?.textContent).toContain('$x_1$');
    expect(root.querySelector('code .katex,pre .katex')).toBeNull();
    expect(root.textContent).toContain('after');
    expect(root.textContent).not.toMatch(/RAGMATH[0-9a-f]+Z/);
  });

  it('keeps neighbours, comments and attributes when math is inside one HTML scope', () => {
    const { root } = render(
      '<table><tr><td>before<b title="$q_1$">$x_1$</b><!-- $z$ --><code>$y_2$</code>after</td></tr></table>',
    );
    expect(root.querySelector('annotation')?.textContent).toBe('x_1');
    expect(root.querySelector('b')?.title).toBe('$q_1$');
    expect(root.querySelector('code')?.textContent).toBe('$y_2$');
    expect(root.textContent?.startsWith('before')).toBe(true);
    expect(root.textContent?.endsWith('after')).toBe(true);
  });

  it('preserves table spans, neighbours, empty strings and adjacent expressions', () => {
    expect(render('').root.textContent).toBe('');
    const { root } = render(
      '<table><tr><td rowspan="2" colspan="3">before$x_1$$y^2$after</td></tr></table>',
    );
    expect(root.querySelector('td')?.rowSpan).toBe(2);
    expect(root.querySelector('td')?.colSpan).toBe(3);
    expect(root.querySelectorAll('.katex')).toHaveLength(2);
    expect(root.textContent?.startsWith('before')).toBe(true);
    expect(root.textContent?.endsWith('after')).toBe(true);
  });

  it.each([
    '$\\unknown{x}$',
    '$\\frac{1}{$',
    '\\(x_1',
    '$$',
    '$\\def\\a{\\a}\\a$',
    '$\\href{javascript:alert(1)}{x}$',
    '$\\includegraphics{https://example.invalid/x}$',
    '$\\htmlClass{x}{y}$',
    '$a & b$',
  ])('preserves failed expression %s with a visible-error count', (source) => {
    const { root, failures } = render(source);
    expect(failures).toBeGreaterThan(0);
    expect(root.textContent).toBe(source);
  });

  it('renders supported Chinese text with the actual KaTeX engine', () => {
    const { root, failures } = render('$\\text{中文}$');
    expect(failures).toBe(0);
    expect(root.querySelector('annotation')?.textContent).toBe('\\text{中文}');
  });

  it('distinguishes unmatched numeric math from a solitary currency prefix', () => {
    expect(render('$2^{').failures).toBe(1);
    expect(render('$10 per item').failures).toBe(0);
    expect(render('$10 per item').root.textContent).toBe('$10 per item');
  });

  it('keeps macro dictionaries private to each formula', () => {
    const { root, failures } = render('$\\gdef\\secret{1}\\secret$ $\\secret$');
    expect(root.querySelectorAll('.katex')).toHaveLength(1);
    expect(failures).toBe(1);
    expect(root.textContent).toContain('$\\secret$');
  });

  it('bounds formula count, scanning and expansion', () => {
    const { root, failures } = render('$x_1$'.repeat(260));
    expect(root.querySelectorAll('.katex')).toHaveLength(256);
    expect(failures).toBe(4);
    expect(() => render('$' + 'x'.repeat(5000) + '$')).toThrow(
      'Math scan limit',
    );
    expect(() => render('x'.repeat(2_000_001))).toThrow('Content limit');
    expect(() => render('<a ' + 'x'.repeat(9000))).toThrow('HTML token limit');
    expect(render('\\'.repeat(100_000)).root.textContent).toHaveLength(100_000);
  });

  it('sanitizes hostile HTML without second decoding, resources or marker injection', () => {
    const { root } = render(
      '<table background="https://example.invalid/bg" style="background:url(https://example.invalid)"><tr><td><script>alert(1)</script><img src="https://example.invalid/x" onerror="alert(1)"><iframe src="https://example.invalid"></iframe>$x_1$</td></tr></table>&lt;img src=x onerror=alert(1)&gt;RAGMATHfakeZ0END<svg onload="alert(1)"></svg>',
    );
    expect(
      root.querySelectorAll('script,img,iframe,svg,[background],[onerror]'),
    ).toHaveLength(0);
    expect(root.querySelector('table')?.getAttribute('style')).toBeNull();
    expect(
      Array.from(root.querySelectorAll('[style]')).every((el) =>
        el.closest('[data-chunk-math]'),
      ),
    ).toBe(true);
    expect(root.querySelectorAll('.katex')).toHaveLength(1);
    expect(root.textContent).toContain('<img');
    expect(root.textContent).toContain('RAGMATHfakeZ0END');
  });
});
