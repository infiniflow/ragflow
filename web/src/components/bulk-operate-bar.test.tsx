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
import { BulkOperateBar } from './bulk-operate-bar';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string) => key,
  }),
}));

const ParseIcon = <span data-testid="parse-icon" />;

function renderBar(className?: string) {
  const handleParse = jest.fn();
  const handleDelete = jest.fn();

  render(
    <BulkOperateBar
      className={className}
      count={3}
      list={[
        {
          id: 'parse',
          label: 'Parse',
          icon: ParseIcon,
          onClick: handleParse,
        },
        {
          id: 'delete',
          label: 'Delete',
          icon: <span />,
          onClick: handleDelete,
        },
      ]}
    />,
  );

  return { handleParse, handleDelete };
}

describe('BulkOperateBar', () => {
  it('floats at the bottom center of its positioned parent', () => {
    renderBar();

    expect(screen.getByRole('menu')).toHaveClass(
      'absolute',
      'inset-x-0',
      'bottom-0',
      'mx-auto',
      'w-fit',
      'bg-bg-base',
      'rounded-full',
      'border-default',
      'shadow-[0_4px_4px_0_rgba(0,0,0,0.25)]',
    );
    expect(screen.getByRole('menu').firstElementChild).toHaveClass('px-[30px]');
  });

  it('lets the caller lift the bar above its parent', () => {
    renderBar('bottom-full');

    const bar = screen.getByRole('menu');
    expect(bar).toHaveClass('bottom-full');
    expect(bar).not.toHaveClass('bottom-0');
  });

  it('keeps its scrollbar inside the padded area when the page is narrow', () => {
    renderBar();

    const bar = screen.getByRole('menu');
    const scroller = bar.firstElementChild?.firstElementChild;
    expect(bar).not.toHaveClass('overflow-x-auto');
    expect(scroller).toHaveClass('overflow-x-auto', 'scrollbar-thin', 'py-4');
    expect(scroller?.querySelector('ul')).toHaveClass('shrink-0');
    expect(screen.getByText(/common.selected/)).toHaveClass(
      'whitespace-nowrap',
    );
  });

  it('renders fully rounded buttons that keep their actions', () => {
    const { handleParse } = renderBar();

    const parseButton = screen.getByRole('menuitem', { name: /Parse/ });
    expect(parseButton).toHaveClass('rounded-full');
    expect(screen.getByRole('menuitem', { name: /Delete/ })).toHaveClass(
      'rounded-full',
    );

    fireEvent.click(parseButton);
    expect(handleParse).toHaveBeenCalledTimes(1);
  });

  it('forwards disabled and title to action buttons', () => {
    const handleRun = jest.fn();

    render(
      <BulkOperateBar
        count={2}
        list={[
          {
            id: 'run',
            label: 'Run',
            icon: ParseIcon,
            onClick: handleRun,
            disabled: true,
            title: 'Request in progress',
          },
        ]}
      />,
    );

    const runButton = screen.getByRole('menuitem', { name: /Run/ });
    expect(runButton).toBeDisabled();
    expect(runButton).toHaveAttribute('title', 'Request in progress');
    fireEvent.click(runButton);
    expect(handleRun).not.toHaveBeenCalled();
  });
});
