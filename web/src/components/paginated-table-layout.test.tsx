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
import { PaginatedTableLayout } from './paginated-table-layout';

function TableContent() {
  return (
    <tbody>
      <tr>
        <td>Table content</td>
      </tr>
    </tbody>
  );
}

describe('PaginatedTableLayout', () => {
  it('renders footer metadata before pagination and preserves table props', () => {
    const { container } = render(
      <PaginatedTableLayout
        tableClassName="table-fixed"
        footerLeading={<span>Resource metadata</span>}
        pagination={<button>Pagination</button>}
      >
        <TableContent />
      </PaginatedTableLayout>,
    );

    expect(screen.getByText('Table content')).toBeInTheDocument();
    expect(container.querySelector('table')).toHaveClass('table-fixed');

    const pagination = screen.getByRole('button', { name: 'Pagination' });
    const footer = pagination.parentElement?.parentElement;
    expect(footer?.firstElementChild).toHaveTextContent('Resource metadata');
    expect(footer?.lastElementChild).toContainElement(pagination);
    expect(pagination.parentElement).toHaveClass('ml-auto', 'shrink-0');
  });

  it('keeps pagination right aligned without footer metadata', () => {
    const { container } = render(
      <PaginatedTableLayout pagination={<button>Pagination</button>}>
        <TableContent />
      </PaginatedTableLayout>,
    );

    const pagination = screen.getByRole('button', { name: 'Pagination' });
    const footer = pagination.parentElement?.parentElement;
    expect(footer?.children).toHaveLength(1);
    expect(pagination.parentElement).toHaveClass('ml-auto', 'shrink-0');
    expect(container.querySelector('table')?.parentElement).not.toHaveClass(
      'pb-16',
    );
  });

  it('anchors the floating bar to the footer and frees table space for it', () => {
    const { container } = render(
      <PaginatedTableLayout
        pagination={<button>Pagination</button>}
        floatingBar={<div role="menu">Floating bar</div>}
      >
        <TableContent />
      </PaginatedTableLayout>,
    );

    const pagination = screen.getByRole('button', { name: 'Pagination' });
    const footer = pagination.parentElement?.parentElement;
    expect(footer).toHaveClass('relative');
    expect(footer?.lastElementChild).toBe(screen.getByRole('menu'));
    expect(container.querySelector('table')?.parentElement).toHaveClass(
      'mb-10',
      'pb-16',
    );
  });
});
