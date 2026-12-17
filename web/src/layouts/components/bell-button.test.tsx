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
