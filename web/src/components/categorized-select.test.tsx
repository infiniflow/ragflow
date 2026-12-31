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
import { useState } from 'react';
import { CategorizedSelect } from './categorized-select';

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

const Categories = [
  { value: 'chat', label: 'Chat', count: 12 },
  { value: 'workflow', label: 'Workflow', count: 3 },
];

const Options = [
  {
    value: 'chat',
    label: 'Chat',
    options: [{ label: 'Chat one', value: 'chat-1' }],
  },
  {
    value: 'workflow',
    label: 'Workflow',
    options: [{ label: 'Workflow one', value: 'workflow-1' }],
  },
];

function CategorizedSelectHarness({
  categories,
  options,
  initialCategory = 'chat',
  ...rest
}: {
  categories: typeof Categories;
  options: typeof Options;
  initialCategory?: string;
  hasMore?: boolean;
  onLoadMore?: (category: string) => void;
}) {
  const [category, setCategory] = useState(initialCategory);

  return (
    <CategorizedSelect
      categories={categories}
      options={options}
      activeCategory={category}
      onCategoryChange={setCategory}
      {...rest}
    />
  );
}

function openPopover() {
  fireEvent.click(screen.getByRole('combobox'));
  return screen.getByRole('dialog');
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

describe('CategorizedSelect', () => {
  it('lists only the active category and switches on tab click', () => {
    render(
      <CategorizedSelectHarness categories={Categories} options={Options} />,
    );

    const popover = openPopover();
    expect(within(popover).getByText('Chat one')).toBeInTheDocument();
    expect(within(popover).queryByText('Workflow one')).not.toBeInTheDocument();

    fireEvent.click(within(popover).getByRole('radio', { name: /Workflow/ }));

    expect(within(popover).getByText('Workflow one')).toBeInTheDocument();
    expect(within(popover).queryByText('Chat one')).not.toBeInTheDocument();
  });

  it('starts on the category chosen by the consumer', () => {
    render(
      <CategorizedSelectHarness
        categories={Categories}
        options={Options}
        initialCategory="workflow"
      />,
    );

    const popover = openPopover();

    expect(within(popover).getByText('Workflow one')).toBeInTheDocument();
    expect(within(popover).queryByText('Chat one')).not.toBeInTheDocument();
  });

  it('keeps the pill spacing when a wrapper class is passed', () => {
    render(
      <CategorizedSelectHarness categories={Categories} options={Options} />,
    );

    const popover = openPopover();

    expect(popover.querySelector('[data-slot="toggle-group"]')).toHaveClass(
      'gap-3',
    );
  });

  it('renders the category counts in the tab labels', () => {
    render(
      <CategorizedSelectHarness categories={Categories} options={Options} />,
    );

    openPopover();

    expect(screen.getByRole('radio', { name: /Chat 12/ })).toBeInTheDocument();
    expect(
      screen.getByRole('radio', { name: /Workflow 3/ }),
    ).toBeInTheDocument();
  });

  it('requests the next page for the active category', () => {
    const onLoadMore = jest.fn();
    render(
      <CategorizedSelectHarness
        categories={Categories}
        options={Options}
        hasMore
        onLoadMore={onLoadMore}
      />,
    );

    const popover = openPopover();
    const list = within(popover).getByRole('listbox');
    setScrollMetrics(list, 200);
    fireEvent.scroll(list);

    expect(onLoadMore).toHaveBeenLastCalledWith('chat');

    fireEvent.click(within(popover).getByRole('radio', { name: /Workflow/ }));
    fireEvent.scroll(list);

    expect(onLoadMore).toHaveBeenLastCalledWith('workflow');
  });

  it('reports the category change to the consumer', () => {
    const onCategoryChange = jest.fn();
    render(
      <CategorizedSelect
        categories={Categories}
        options={Options}
        activeCategory="chat"
        onCategoryChange={onCategoryChange}
      />,
    );

    const popover = openPopover();
    fireEvent.click(within(popover).getByRole('radio', { name: /Workflow/ }));

    expect(onCategoryChange).toHaveBeenCalledWith('workflow');
  });
});
