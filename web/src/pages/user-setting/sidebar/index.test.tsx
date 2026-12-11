import { render, screen, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { SideBar } from './index';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('./hooks', () => ({
  useHandleMenuClick: () => ({
    active: '/profile',
    handleMenuClick: jest.fn(),
  }),
}));

describe('settings SideBar', () => {
  it('renders only the settings navigation without the user header and footer', () => {
    const { container } = render(
      <MemoryRouter>
        <SideBar />
      </MemoryRouter>,
    );

    expect(
      screen.getByRole('button', { name: 'setting.profilePage' }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'setting.api' }),
    ).not.toBeInTheDocument();
    expect(container.querySelector('header')).not.toBeInTheDocument();
    expect(container.querySelector('footer')).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'setting.logout' }),
    ).not.toBeInTheDocument();
  });

  it('titles the page as Account and lists Profile then Preferences', () => {
    render(
      <MemoryRouter>
        <SideBar />
      </MemoryRouter>,
    );

    expect(
      screen.getByRole('heading', { name: 'setting.account' }),
    ).toBeVisible();

    const menuButtons = within(screen.getByRole('navigation')).getAllByRole(
      'button',
    );
    expect(
      menuButtons.map((button) => button.getAttribute('aria-label')),
    ).toEqual(['setting.profilePage', 'setting.preferences']);
  });
});
