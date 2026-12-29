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

import '@/locales/config';
import { render, screen } from '@testing-library/react';
import { TemplateGrid } from './template-grid';

jest.mock('@/components/ui/skeleton', () => ({
  CardSkeleton: () => <div data-testid="card-skeleton" />,
}));

describe('TemplateGrid', () => {
  it('uses equal-height rows without an extra bottom spacer row', () => {
    const { container } = render(
      <TemplateGrid loading={false} isEmpty={false}>
        <div>Template card</div>
      </TemplateGrid>,
    );

    const grid = container.firstElementChild;
    expect(grid).toHaveClass('auto-rows-fr');
    expect(grid?.childElementCount).toBe(1);
  });

  it('shows card skeletons instead of the empty state while loading', () => {
    render(
      <TemplateGrid loading isEmpty>
        <div>Template card</div>
      </TemplateGrid>,
    );

    expect(screen.getAllByTestId('card-skeleton')).toHaveLength(6);
    expect(screen.getByRole('status')).toHaveTextContent(
      'Loading templates...',
    );
    expect(
      screen.queryByText('No templates available'),
    ).not.toBeInTheDocument();
    expect(screen.queryByText('Template card')).not.toBeInTheDocument();
  });

  it('shows the empty state only after loading finishes', () => {
    render(
      <TemplateGrid loading={false} isEmpty>
        <div>Template card</div>
      </TemplateGrid>,
    );

    expect(screen.getByRole('status')).toHaveTextContent(
      'No templates available',
    );
    expect(screen.queryByTestId('card-skeleton')).not.toBeInTheDocument();
  });
});
