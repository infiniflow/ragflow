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

import { isTableChunk, sanitizeChunkText } from '../dom-util';

describe('sanitizeChunkText', () => {
  it('keeps angle-bracket text that is not a rendered tag', () => {
    expect(sanitizeChunkText('LEFT-N01-<<RF-SPLIT>>-RIGHT-N01')).toBe(
      'LEFT-N01-&lt;&lt;RF-SPLIT&gt;&gt;-RIGHT-N01',
    );
    expect(sanitizeChunkText('LEFT-N03-<<<RF_SPLIT>>>-RIGHT-N03')).toBe(
      'LEFT-N03-&lt;&lt;&lt;RF_SPLIT&gt;&gt;&gt;-RIGHT-N03',
    );
  });

  it('does not change the case or the characters of escaped text', () => {
    expect(sanitizeChunkText('<RF-SPLIT><RFS-SPLIT><<RF SPLIT>>')).toBe(
      '&lt;RF-SPLIT&gt;&lt;RFS-SPLIT&gt;&lt;&lt;RF SPLIT&gt;&gt;',
    );
  });

  it('escapes angle brackets that do not open a tag', () => {
    expect(sanitizeChunkText('a < b && c > d')).toBe(
      'a &lt; b &amp;&amp; c &gt; d',
    );
  });

  it('renders table markup as elements', () => {
    expect(
      sanitizeChunkText('<table><tr><th colspan="2">Name</th></tr></table>'),
    ).toBe('<table><tbody><tr><th colspan="2">Name</th></tr></tbody></table>');
  });

  it('renders a table that shares the chunk with surrounding prose', () => {
    expect(
      sanitizeChunkText('Sales below.<table><tr><td>A</td></tr></table>End.'),
    ).toBe('Sales below.<table><tbody><tr><td>A</td></tr></tbody></table>End.');
  });

  it('renders the tags inside a table chunk', () => {
    expect(
      sanitizeChunkText(
        '<table><caption>Sales</caption><tr><td><b>Total</b><br>12</td></tr></table>',
      ),
    ).toBe(
      '<table><caption>Sales</caption><tbody><tr><td><b>Total</b><br>12</td></tr></tbody></table>',
    );
  });

  it('shows image markup inside a table chunk as text', () => {
    expect(
      sanitizeChunkText(
        '<table><tr><td><img src="https://evil.example/pixel.png"></td></tr></table>',
      ),
    ).toBe(
      '<table><tbody><tr><td>&lt;img src="https://evil.example/pixel.png"&gt;</td></tr></tbody></table>',
    );
  });

  it('treats a tag that merely starts with "table" as text', () => {
    expect(sanitizeChunkText('<table_id>1</table_id>')).toBe(
      '&lt;table_id>1&lt;/table_id>',
    );
  });

  it('renders the highlight markup as elements', () => {
    expect(sanitizeChunkText('<em>keyword</em>')).toBe('<em>keyword</em>');
  });

  it('escapes tags in a plain-text chunk instead of dropping them', () => {
    expect(sanitizeChunkText('<b>bold</b>')).toBe('&lt;b>bold&lt;/b>');
    expect(sanitizeChunkText('<caption>Name</caption>')).toBe(
      '&lt;caption>Name&lt;/caption>',
    );
  });

  it('shows image markup as text', () => {
    expect(
      sanitizeChunkText('<img src="https://evil.example/pixel.png">'),
    ).toBe('&lt;img src="https://evil.example/pixel.png">');
  });

  it('does not turn markup inside an escaped img into live elements', () => {
    expect(
      sanitizeChunkText(
        '<table><tr><td><img alt="<svg><image href=https://evil.example/a.gif></image></svg>"></td></tr></table>',
      ),
    ).toBe(
      '<table><tbody><tr><td>&lt;img alt=""&gt;</td></tr></tbody></table>',
    );
  });

  it('drops elements and styles in a table chunk that fetch remote resources', () => {
    expect(
      sanitizeChunkText(
        '<table><tr><td><video src="https://evil.example/v.mp4"></video><audio src="https://evil.example/a.mp3"></audio></td></tr></table>',
      ),
    ).toBe('<table><tbody><tr><td></td></tr></tbody></table>');
    expect(
      sanitizeChunkText(
        '<table><tr><td style="background:url(https://evil.example/b.gif)">x</td></tr></table>',
      ),
    ).toBe('<table><tbody><tr><td>x</td></tr></tbody></table>');
  });

  it('strips unsafe attributes from rendered tags', () => {
    expect(
      sanitizeChunkText(
        '<table><tr><td onclick="alert(1)" colspan="2">A</td></tr></table>',
      ),
    ).toBe('<table><tbody><tr><td colspan="2">A</td></tr></tbody></table>');
  });
});

describe('isTableChunk', () => {
  it('needs an opening and a later closing table tag', () => {
    expect(isTableChunk('a<table>b</table>')).toBe(true);
    expect(isTableChunk('<table >x</table >')).toBe(true);
    expect(isTableChunk('<table x')).toBe(false);
    expect(isTableChunk('</table><table>')).toBe(false);
    expect(isTableChunk('<tablex></table>')).toBe(false);
  });

  it('checks many unclosed table tags in linear time', () => {
    const started = Date.now();
    expect(isTableChunk('<table '.repeat(20000) + 'x')).toBe(false);
    expect(Date.now() - started).toBeLessThan(500);
  });
});
