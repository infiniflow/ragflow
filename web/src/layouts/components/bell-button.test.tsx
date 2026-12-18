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

import { TooltipProvider } from '@/components/ui/tooltip';
import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { BellButton } from './bell-button';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

function renderBellButton() {
  return render(
    <MemoryRouter>
      <TooltipProvider delayDuration={0}>
        <BellButton />
      </TooltipProvider>
    </MemoryRouter>,
  );
}

describe('BellButton', () => {
  it('links to the team page and shows a RAGFlow tooltip', async () => {
    renderBellButton();

    const button = screen.getByRole('button', {
      name: 'header.teamInvitation',
    });
    expect(button.closest('a')).toHaveAttribute('href', '/user-setting/team');
    expect(button).not.toHaveAttribute('title');

    fireEvent.focus(button);

    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      'header.teamInvitation',
    );
  });
});
