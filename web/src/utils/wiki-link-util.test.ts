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

import api from './api';
import { parseWikiLinkHref } from './wiki-link-util';

describe('parseWikiLinkHref', () => {
  it.each([
    ['concept/#tag', '#tag'],
    ['artifact/dataset/concept/#tag', '#tag'],
    ['https://artifact/dataset/concept/#tag', '#tag'],
    ['/concept/?why', '?why'],
    ['artifact/dataset/concept/c#', 'c#'],
    ['/artifact/dataset/concept/why?now', 'why?now'],
    ['https://artifact/dataset/concept/c#', 'c#'],
    ['concept/why?', 'why?'],
  ])('preserves explicit slugs in %s', (href, slug) => {
    const outlinks = [`concept/${slug}`];
    expect(parseWikiLinkHref(href, outlinks)).toEqual({
      pageType: 'concept',
      slug,
    });
  });

  it.each([
    'entity/person/Alice#bio',
    'entity/person/Alice?view=full#bio',
    '/artifact/dataset/entity/person/Alice#bio',
    'https://artifact/dataset/entity/person/Alice?view=full#bio',
  ])('keeps URL suffixes out of page identity for %s', (href) => {
    expect(
      parseWikiLinkHref(href, [
        'entity/person/Alice',
        'topic/person/Alice#bio',
      ]),
    ).toEqual({
      pageType: 'entity',
      slug: 'person/Alice',
    });
  });

  it('uses the path alone when outlink metadata is unavailable', () => {
    expect(parseWikiLinkHref('entity/person/Alice#bio')?.slug).toBe(
      'person/Alice',
    );
    expect(parseWikiLinkHref('concept/#tag')).toBeNull();
    expect(parseWikiLinkHref('artifact/dataset/concept/')).toBeNull();
  });

  it('requires an exact typed outlink for a literal suffix', () => {
    expect(
      parseWikiLinkHref('concept/c#bio', ['entity/c#bio', 'concept/c#sharp'])
        ?.slug,
    ).toBe('c');
    expect(
      parseWikiLinkHref('/search?next=/entity/alice', ['entity/alice']),
    ).toBeNull();
  });

  it('distinguishes a fragment from an encoded literal on the same page', () => {
    const links = ['entity/person/Alice', 'entity/person/Alice#bio'];
    expect(parseWikiLinkHref('entity/person/Alice#bio', links)?.slug).toBe(
      'person/Alice',
    );
    expect(parseWikiLinkHref('entity/person/Alice%23bio', links)?.slug).toBe(
      'person/Alice#bio',
    );
  });

  it('requires an exact outlink for a raw trailing hash', () => {
    expect(parseWikiLinkHref('entity/x#')?.slug).toBe('x');
    expect(parseWikiLinkHref('artifact/dataset/concept/c#')?.slug).toBe('c');
    expect(parseWikiLinkHref('concept/c%23')?.slug).toBe('c#');
  });

  it('keeps authored escapes distinct from verbatim compiler paths', () => {
    for (const links of [[], ['topic/a%23b'], ['topic/a%23b', 'topic/a#b']]) {
      expect(parseWikiLinkHref('topic/a%23b', links)?.slug).toBe('a#b');
      expect(parseWikiLinkHref('/topic/a%2523b', links)?.slug).toBe('a%23b');
      expect(parseWikiLinkHref('artifact/d/topic/a%23b', links)?.slug).toBe(
        'a%23b',
      );
      expect(
        parseWikiLinkHref('https://artifact/d/topic/a%23b', links)?.slug,
      ).toBe('a%23b');
    }
  });

  it('preserves percent sequences in stored slugs through a request', () => {
    const slug = 'a%23b%3Fc/100%';
    const page = parseWikiLinkHref('artifact/d/topic/' + slug, [
      'topic/' + slug,
    ]);
    expect(page?.slug).toBe(slug);
    const url = api.getArtifactPage('dataset', 'topic', slug);
    expect(decodeURIComponent(url)).toBe(
      '/api/v1/datasets/dataset/artifacts/topic/' + slug,
    );
  });

  it('sends literal delimiters as path data for nested slugs', () => {
    expect(api.getArtifactPage('dataset', 'concept', 'lang/c#?')).toBe(
      '/api/v1/datasets/dataset/artifacts/concept/lang/c%23%3F',
    );
  });

  it.each([
    '#section/topic/other',
    '/search?next=/entity/alice',
    '/search?next=/artifact/dataset/topic/other',
    'https://artifact/dataset?next=/topic/other',
  ])('ignores wiki paths found only in the query or fragment of %s', (href) =>
    expect(parseWikiLinkHref(href)).toBeNull(),
  );

  it('decodes reserved characters once without changing nested paths', () => {
    expect(parseWikiLinkHref('topic/a%23b%3Fc')?.slug).toBe('a#b?c');
    expect(parseWikiLinkHref('topic/a%2523b')?.slug).toBe('a%23b');
    expect(parseWikiLinkHref('topic/a%2Fb%')?.slug).toBe('a%2Fb%');
  });

  it('preserves nested typed slugs in artifact links', () => {
    expect(
      parseWikiLinkHref(
        'artifact/fb9bfae2a00b43e59ecaea5e86d90c91/entity/person/张角',
      ),
    ).toEqual({ pageType: 'entity', slug: 'person/张角' });
  });

  it('preserves nested typed slugs in simple links', () => {
    expect(parseWikiLinkHref('entity/location/长社')).toEqual({
      pageType: 'entity',
      slug: 'location/长社',
    });
  });

  it.each([
    ['artifact/dataset/concept/人工智能', 'concept', '人工智能'],
    ['/artifact/dataset/entity/person/张角', 'entity', 'person/张角'],
    ['topic/智能体', 'topic', '智能体'],
    ['/entity/location/长社', 'entity', 'location/长社'],
    [
      // Lexical prepends https:// to scheme-less hrefs when rendering DOM.
      'https://artifact/dataset/entity/person/张角',
      'entity',
      'person/张角',
    ],
    [
      'http://artifact/fb9bfae2a00b43e59ecaea5e86d90c91/entity/org/荣国府',
      'entity',
      'org/荣国府',
    ],
  ])('preserves internal link %s', (href, pageType, slug) => {
    expect(parseWikiLinkHref(href)).toEqual({ pageType, slug });
  });

  it.each([
    'https://example.com/topic/agents',
    'http://example.com/entity/person/张角',
    '//example.com/concept/agents',
    '\\\\evil.example/topic/page',
    '/\\evil.example/topic/page',
    '\\/evil.example/topic/page',
    'https://example.com/artifact/dataset/entity/alice',
    'HTTPS://example.com/topic/agents',
    '  //example.com/topic/agents  ',
    'web+wiki.1://example.com/topic/agents',
    'mailto:user@example.com/topic/agents',
  ])('does not treat external URL %s as an internal wiki link', (href) => {
    expect(parseWikiLinkHref(href)).toBeNull();
  });
});
