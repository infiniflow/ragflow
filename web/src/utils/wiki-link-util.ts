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

export type WikiPageType = 'concept' | 'entity' | 'topic';

/**
 * Parse an internal wiki link href into pageType and slug.
 *
 * Supports the common rendered forms:
 *   artifact/{datasetId}/{pageType}/{slug}
 *   /artifact/{datasetId}/{pageType}/{slug}
 *   {pageType}/{slug}
 *   /{pageType}/{slug}
 *
 * entity/, concept/ and topic/ links are all considered wiki navigation links.
 */
export function parseWikiLinkHref(
  href: string,
  outlinks: readonly string[] = [],
): { pageType: WikiPageType; slug: string } | null {
  const normalized = href.trim();
  if (!normalized) return null;

  // Only the path can establish a wiki route. The compiler also supplies
  // canonical outlinks for explicit slugs containing literal # or ?.
  const [path] = normalized.split(/[?#]/, 1);
  const pageFromMatch = (match: RegExpMatchArray) => {
    const pageType = match[1] as WikiPageType;
    const raw = match[2];
    const known = (value: string) => outlinks.includes(pageType + '/' + value);
    // Decode reserved characters once for hand-authored links. Older compiler
    // output can contain literal percent sequences in the stored name.
    const slug =
      raw.includes('%') && !known(raw)
        ? raw.replace(/%(?:23|3f|25)/gi, (escape) => decodeURIComponent(escape))
        : raw;
    if (path.length < normalized.length && path.endsWith(match[0])) {
      const suffix = normalized.slice(path.length);
      const literal = raw + suffix;
      // When both pages exist, a raw fragment selects the base page. Use
      // %23 for the literal target. A trailing # also occurs in names like C#.
      if (!known(slug) && (known(literal) || (slug && suffix === '#'))) {
        return { pageType, slug: literal };
      }
    }
    return slug ? { pageType, slug } : null;
  };

  // Lexical's LinkNode renders scheme-less hrefs by prepending https://, so an
  // internal `artifact/{id}/{pageType}/{slug}` link surfaces in the DOM as
  // `https://artifact/{id}/{pageType}/{slug}` with a bogus "artifact" host.
  // Recognise that normalized form before rejecting URLs with a scheme.
  const lexicalArtifactMatch = path.match(
    /^https?:\/\/artifact\/[^/]+\/(entity|concept|topic)\/([^\s"']*)/i,
  );
  if (lexicalArtifactMatch) {
    return pageFromMatch(lexicalArtifactMatch);
  }

  // Leave URLs with a scheme or authority to normal link navigation.
  if (/^(?:[a-z][a-z\d+.-]*:|[\\/]{2})/i.test(normalized)) return null;

  // Prefer the artifact/{datasetId}/{pageType}/{slug} form.
  const artifactMatch = path.match(
    /(?:^|\/)artifact\/[^/]+\/(entity|concept|topic)\/([^\s"']*)/,
  );
  if (artifactMatch) {
    return pageFromMatch(artifactMatch);
  }

  // Fallback to a plain {pageType}/{slug} form.
  const simpleMatch = path.match(/(?:^|\/)(entity|concept|topic)\/([^\s"']*)/);
  if (simpleMatch) {
    return pageFromMatch(simpleMatch);
  }

  return null;
}

/**
 * Check whether a link href looks like an internal wiki navigation link.
 */
export function isWikiLinkHref(href?: string): boolean {
  return Boolean(href && parseWikiLinkHref(href));
}
