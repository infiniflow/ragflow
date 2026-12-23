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

import { fireEvent, render, screen, within } from '@testing-library/react';
import { SelectWithSearch } from './select-with-search';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

const OriginalResizeObserver = globalThis.ResizeObserver;
const OriginalScrollIntoView = Element.prototype.scrollIntoView;

beforeAll(() => {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
  Element.prototype.scrollIntoView = () => {};
});

afterAll(() => {
  globalThis.ResizeObserver = OriginalResizeObserver;
  Element.prototype.scrollIntoView = OriginalScrollIntoView;
});

const Options = [
  { label: 'Option 1', value: 'option-1' },
  { label: 'Option 2', value: 'option-2' },
  { label: 'Option 3', value: 'option-3' },
];

const GroupedOptions = [
  {
    value: 'group-a',
    label: 'Group A',
    options: [{ label: 'Option A', value: 'option-a' }],
  },
  {
    value: 'group-b',
    label: 'Group B',
    options: [{ label: 'Option B', value: 'option-b' }],
  },
];

function openList() {
  fireEvent.click(screen.getByRole('combobox'));
  return screen.getByRole('listbox');
}

function setScrollMetrics(list: HTMLElement, scrollTop: number) {
  Object.defineProperty(list, 'scrollHeight', {
    configurable: true,
    value: 500,
  });
  Object.defineProperty(list, 'clientHeight', {
    configurable: true,
    value: 300,
  });
  Object.defineProperty(list, 'scrollTop', {
    configurable: true,
    value: scrollTop,
  });
}

describe('SelectWithSearch scroll pagination', () => {
  it('requests the next page when the list reaches the bottom', () => {
    const onLoadMore = jest.fn();
    render(
      <SelectWithSearch options={Options} hasMore onLoadMore={onLoadMore} />,
    );

    const list = openList();
    setScrollMetrics(list, 200);
    fireEvent.scroll(list);

    expect(onLoadMore).toHaveBeenCalledTimes(1);
  });

  it('does not request while the list is away from the bottom', () => {
    const onLoadMore = jest.fn();
    render(
      <SelectWithSearch options={Options} hasMore onLoadMore={onLoadMore} />,
    );

    const list = openList();
    setScrollMetrics(list, 0);
    fireEvent.scroll(list);

    expect(onLoadMore).not.toHaveBeenCalled();
  });

  it('does not request again while a page is in flight', () => {
    const onLoadMore = jest.fn();
    render(
      <SelectWithSearch
        options={Options}
        hasMore
        loadingMore
        onLoadMore={onLoadMore}
      />,
    );

    const list = openList();
    setScrollMetrics(list, 200);
    fireEvent.scroll(list);

    expect(onLoadMore).not.toHaveBeenCalled();
  });

  it('does not request once there are no more pages', () => {
    const onLoadMore = jest.fn();
    render(<SelectWithSearch options={Options} onLoadMore={onLoadMore} />);

    const list = openList();
    setScrollMetrics(list, 200);
    fireEvent.scroll(list);

    expect(onLoadMore).not.toHaveBeenCalled();
  });

  it('shows a loading row while a page is in flight', () => {
    render(<SelectWithSearch options={Options} hasMore loadingMore />);

    openList();

    expect(screen.getByTestId('combobox-loading-more')).toBeInTheDocument();
  });

  it('hides the empty state while the first page loads', () => {
    render(<SelectWithSearch options={[]} loadingMore />);

    openList();

    expect(screen.queryByText('common.noDataFound')).not.toBeInTheDocument();
    expect(screen.getByTestId('combobox-loading-more')).toBeInTheDocument();
  });
});

describe('SelectWithSearch trigger icon', () => {
  const IconOptions = [
    {
      label: 'Option with icon',
      value: 'option-with-icon',
      icon: <span data-testid="option-icon" />,
    },
  ];

  it('shows the selected icon next to the label when asked', () => {
    render(
      <SelectWithSearch
        options={IconOptions}
        value="option-with-icon"
        showSelectedIcon
      />,
    );

    expect(screen.getByText('Option with icon')).toBeInTheDocument();
    expect(screen.getByTestId('option-icon')).toBeInTheDocument();
  });

  it('omits the icon by default', () => {
    render(<SelectWithSearch options={IconOptions} value="option-with-icon" />);

    expect(screen.queryByTestId('option-icon')).not.toBeInTheDocument();
  });
});

describe('SelectWithSearch search', () => {
  it('reports typed values and leaves the loaded items unfiltered when asked', () => {
    const onSearchChange = jest.fn();
    render(
      <SelectWithSearch
        options={Options}
        alwaysShowSearch
        shouldFilter={false}
        onSearchChange={onSearchChange}
      />,
    );

    openList();
    const input = screen.getByPlaceholderText('common.search...');
    fireEvent.change(input, { target: { value: 'foo' } });

    expect(onSearchChange).toHaveBeenLastCalledWith('foo');
    // Server-side filtering owns the result set, so cmdk keeps every item.
    expect(screen.getByText('Option 1')).toBeInTheDocument();
  });
});

describe('SelectWithSearch active group', () => {
  it('renders the popover header above the list', () => {
    render(
      <SelectWithSearch
        options={Options}
        alwaysShowSearch
        popoverHeader={<div>Header content</div>}
      />,
    );

    openList();

    expect(screen.getByText('Header content')).toBeInTheDocument();
  });

  it('lists only the active group and hides its repeated heading', () => {
    render(
      <SelectWithSearch options={GroupedOptions} activeGroupValue="group-a" />,
    );

    openList();

    expect(screen.getByText('Option A')).toBeInTheDocument();
    expect(screen.queryByText('Option B')).not.toBeInTheDocument();
    expect(screen.queryByText('Group A')).not.toBeInTheDocument();
  });

  it('keeps the selected label while another group is listed', () => {
    render(
      <SelectWithSearch
        options={GroupedOptions}
        value="option-b"
        activeGroupValue="group-a"
      />,
    );

    const list = openList();

    expect(within(list).getByText('Option A')).toBeInTheDocument();
    expect(within(list).queryByText('Option B')).not.toBeInTheDocument();
    // The trigger still resolves the selection from the other group.
    expect(screen.getByText('Option B')).toBeInTheDocument();
  });
});
