import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import ProfilePage from './index';
import { EditType, useProfile } from './hooks/use-profile';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/components/avatar-upload', () => ({
  AvatarUpload: () => <div>avatar-upload</div>,
}));

jest.mock('@/components/truncated-text', () => ({
  TruncatedText: ({ children }: { children: string }) => (
    <span>{children}</span>
  ),
}));

jest.mock('./hooks/use-profile', () => ({
  EditType: { editName: 'editName', editPassword: 'editPassword' },
  modalTitle: { editName: 'editName', editPassword: 'editPassword' },
  useProfile: jest.fn(),
}));

const renderPage = (editType?: 'editName' | 'editPassword') => {
  const handleSave = jest.fn();
  jest.mocked(useProfile).mockReturnValue({
    profile: {
      userName: 'Ada',
      avatar: 'avatar.png',
      email: 'ada@example.com',
      loginChannel: 'password',
    },
    editType,
    isEditing: Boolean(editType),
    submitLoading: false,
    editForm: { userName: 'Ada' },
    handleEditClick: jest.fn(),
    handleCancel: jest.fn(),
    handleSave,
    handleAvatarUpload: jest.fn(),
  } as never);

  render(<ProfilePage />);

  return { handleSave };
};

describe('ProfilePage', () => {
  it('lists the account details only', () => {
    renderPage();

    expect(screen.getByRole('heading', { name: 'profilePage' })).toBeVisible();
    expect(screen.getByText('username')).toBeInTheDocument();
    expect(screen.getByText('avatar')).toBeInTheDocument();
    expect(screen.getByText('email')).toBeInTheDocument();
    expect(screen.getByText('password')).toBeInTheDocument();
    expect(screen.queryByText('timezone')).not.toBeInTheDocument();
    expect(screen.queryByText('displayLanguage')).not.toBeInTheDocument();
  });

  it('changes the password without a hidden time zone requirement', async () => {
    const { handleSave } = renderPage(EditType.editPassword);

    fireEvent.change(screen.getByPlaceholderText('currentPassword'), {
      target: { value: 'current-secret' },
    });
    fireEvent.change(screen.getByPlaceholderText('newPassword'), {
      target: { value: 'new-secret' },
    });
    fireEvent.change(screen.getByPlaceholderText('confirmPassword'), {
      target: { value: 'new-secret' },
    });
    fireEvent.submit(document.querySelector('form')!);

    await waitFor(() =>
      expect(handleSave).toHaveBeenCalledWith(
        expect.objectContaining({
          currPasswd: 'current-secret',
          newPasswd: 'new-secret',
          confirmPasswd: 'new-secret',
        }),
      ),
    );
    expect(handleSave.mock.calls[0][0]).not.toHaveProperty('timeZone');
    expect(screen.queryByText('timezone')).not.toBeInTheDocument();
  });
});
