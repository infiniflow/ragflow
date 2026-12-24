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

import { render, screen } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router';
import { NavGroupListFilterBar } from './components/nav-group-list-filter-bar';
import NavGroupLayout from './nav-group-layout';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

function renderListPage(pathname: string) {
  return render(
    <MemoryRouter initialEntries={[pathname]}>
      <Routes>
        <Route element={<NavGroupLayout />}>
          <Route path="/datasets" element={<NavGroupListFilterBar />} />
          <Route path="/memories" element={<NavGroupListFilterBar />} />
          <Route path="/chats" element={<NavGroupListFilterBar />} />
          <Route path="/searches" element={<NavGroupListFilterBar />} />
        </Route>
      </Routes>
    </MemoryRouter>,
  );
}

describe('NavGroupLayout list page header', () => {
  it.each([
    ['/datasets', 'header.dataset', 'sidebar.context', true],
    ['/memories', 'header.memories', 'sidebar.context', true],
    ['/chats', 'header.chat', 'sidebar.application', true],
    ['/searches', 'header.search', 'sidebar.application', true],
  ])(
    'renders %s with the title above tabs and the toolbar on the same row',
    (pathname, tabLabel, title, hasTabIcon) => {
      renderListPage(pathname);

      const heading = screen.getByRole('heading', { name: title });
      const tab = screen.getByText(tabLabel);
      const toolbar = screen.getByRole('toolbar');
      const tabPanel = tab.closest('h1');

      expect(heading.compareDocumentPosition(tab)).toBe(
        Node.DOCUMENT_POSITION_FOLLOWING,
      );
      expect(tab.compareDocumentPosition(toolbar)).toBe(
        Node.DOCUMENT_POSITION_FOLLOWING,
      );
      expect(tabPanel?.parentElement).toBe(toolbar.parentElement);
      expect(toolbar.parentElement).toHaveClass(
        'md:flex-row',
        'md:justify-between',
      );
      expect(heading.querySelector('svg')).not.toBeInTheDocument();
      if (hasTabIcon) {
        expect(tab.querySelector('svg')).toBeInTheDocument();
      } else {
        expect(tab.querySelector('svg')).not.toBeInTheDocument();
      }
    },
  );
});
