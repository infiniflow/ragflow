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

import { parseWikiLinkHref } from './wiki-link-util';

describe('parseWikiLinkHref', () => {
  it.each([
    ['artifact/dataset/concept/c#', 'c#'],
    ['/artifact/dataset/concept/why?now', 'why?now'],
    ['https://artifact/dataset/concept/c#', 'c#'],
    ['concept/why?', 'why?'],
  ])('preserves explicit slugs in %s', (href, slug) => {
    expect(parseWikiLinkHref(href)).toEqual({ pageType: 'concept', slug });
  });

  it.each([
    '#section/topic/other',
    '/search?next=/entity/alice',
    '/search?next=/artifact/dataset/topic/other',
    'https://artifact/dataset?next=/topic/other',
  ])('ignores wiki paths found only in the query or fragment of %s', (href) =>
    expect(parseWikiLinkHref(href)).toBeNull(),
  );

  it('keeps encoded path characters intact', () => {
    expect(parseWikiLinkHref('topic/a%23b%3Fc')?.slug).toBe('a%23b%3Fc');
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
