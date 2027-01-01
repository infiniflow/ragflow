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

import { useLexicalComposerContext } from '@lexical/react/LexicalComposerContext';
import { parseWikiLinkHref, type WikiPageType } from '@/utils/wiki-link-util';
import { useEffect } from 'react';

type WikiLinkClickPluginProps = {
  wikiOutlinks?: readonly string[];
  onWikiLinkClick?: (pageType: WikiPageType, slug: string) => void;
};

function findAnchorElement(
  target: EventTarget | null,
): HTMLAnchorElement | null {
  if (!(target instanceof HTMLElement)) return null;
  return target.closest('a[href]') as HTMLAnchorElement | null;
}

export function WikiLinkClickPlugin({
  wikiOutlinks,
  onWikiLinkClick,
}: WikiLinkClickPluginProps) {
  const [editor] = useLexicalComposerContext();

  useEffect(() => {
    if (!onWikiLinkClick) return;

    const rootElement = editor.getRootElement();
    if (!rootElement) return;

    const handleClick = (event: MouseEvent) => {
      const anchor = findAnchorElement(event.target);
      if (!anchor) return;

      const href = anchor.getAttribute('href');
      if (!href) return;

      const parsed = parseWikiLinkHref(href, wikiOutlinks);
      if (!parsed) return;

      event.preventDefault();
      event.stopPropagation();
      onWikiLinkClick(parsed.pageType, parsed.slug);
    };

    rootElement.addEventListener('click', handleClick);
    return () => rootElement.removeEventListener('click', handleClick);
  }, [editor, onWikiLinkClick, wikiOutlinks]);

  return null;
}
