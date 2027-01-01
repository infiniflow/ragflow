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
import { TooltipProvider } from '@/components/ui/tooltip';
import { ConversationList } from './conversation-list';

const conversations = [
  { id: 'session-1', name: 'Alpha' },
  { id: 'session-2', name: 'Beta', is_new: true },
];

describe('ConversationList', () => {
  it('marks the selected row and truncates conversation names', () => {
    render(
      <TooltipProvider>
        <ConversationList
          items={conversations}
          label="Conversations"
          selectedId="session-1"
          onSelect={jest.fn()}
        />
      </TooltipProvider>,
    );

    const selectedButton = screen.getByRole('button', { name: 'Alpha' });
    expect(selectedButton.closest('li')).toHaveAttribute(
      'data-selected',
      'true',
    );
    expect(selectedButton).toHaveAttribute('aria-current', 'page');
    expect(selectedButton).toHaveClass('min-w-0');
    expect(selectedButton.querySelector('span')).toHaveClass('truncate');
    expect(
      screen.getByRole('button', { name: 'Beta' }).closest('li'),
    ).toHaveAttribute('data-selected', 'false');
  });

  it('renders optional relative time descriptions while keeping the button accessible name', () => {
    render(
      <TooltipProvider>
        <ConversationList
          items={conversations}
          label="Conversations"
          onSelect={jest.fn()}
          getDescription={(item) =>
            item.id === 'session-1' ? '2 hours ago' : undefined
          }
        />
      </TooltipProvider>,
    );

    expect(screen.getByRole('button', { name: 'Alpha' })).toHaveTextContent(
      '2 hours ago',
    );
    expect(screen.getByRole('button', { name: 'Beta' })).toHaveTextContent(
      /^Beta$/,
    );
  });

  it('returns the session id and temporary state when selected', () => {
    const onSelect = jest.fn();
    render(
      <TooltipProvider>
        <ConversationList
          items={conversations}
          label="Conversations"
          onSelect={onSelect}
        />
      </TooltipProvider>,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Beta' }));

    expect(onSelect).toHaveBeenCalledWith('session-2', true);
  });

  it('lets the caller wrap the shared action trigger', () => {
    render(
      <TooltipProvider>
        <ConversationList
          items={conversations}
          label="Conversations"
          onSelect={jest.fn()}
          renderActions={(item, trigger) => (
            <div data-testid={`actions-${item.id}`}>{trigger}</div>
          )}
        />
      </TooltipProvider>,
    );

    expect(screen.getByTestId('actions-session-1')).toContainElement(
      screen.getAllByTestId('conversation-list-actions')[0],
    );
    expect(screen.getByTestId('actions-session-2')).toContainElement(
      screen.getAllByTestId('conversation-list-actions')[1],
    );
  });
});
