import { fireEvent, render, screen } from '@testing-library/react';
import { ThemeEnum } from '@/constants/common';
import { TimezoneList } from '@/constants/setting';
import PreferencesPage from './index';
import { usePreferences } from './hooks/use-preferences';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/locales/config', () => ({
  DEFAULT_LANGUAGE_CODE: 'en',
  supportedLanguages: [
    { code: 'en', displayName: 'English' },
    { code: 'zh-Hans', displayName: '简体中文' },
  ],
}));

jest.mock('./hooks/use-preferences', () => ({
  usePreferences: jest.fn(),
}));

jest.mock('@/components/originui/select-with-search', () => ({
  SelectWithSearch: ({
    options,
    value,
    onChange,
    triggerId,
  }: {
    options: { value: string; label: string }[];
    value: string;
    onChange: (next: string) => void;
    triggerId?: string;
  }) => (
    <select
      id={triggerId}
      value={value}
      onChange={(event) => onChange(event.target.value)}
    >
      {options.map((option) => (
        <option key={option.value} value={option.value}>
          {option.label}
        </option>
      ))}
    </select>
  ),
}));

const ShanghaiTimezone = TimezoneList.find((tz) => tz.id === 'Asia/Shanghai')!;

const renderPage = () => {
  const selectTheme = jest.fn();
  const selectTimezone = jest.fn();
  const changeLanguage = jest.fn();
  jest.mocked(usePreferences).mockReturnValue({
    theme: ThemeEnum.System,
    timezone: ShanghaiTimezone.name,
    language: 'zh-Hans',
    selectTheme,
    selectTimezone,
    changeLanguage,
  });

  render(<PreferencesPage />);

  return { selectTheme, selectTimezone, changeLanguage };
};

describe('PreferencesPage', () => {
  beforeEach(() => {
    jest.mocked(usePreferences).mockReset();
  });

  it('shows the current theme, time zone and display language', () => {
    renderPage();

    expect(screen.getByRole('heading', { name: 'preferences' })).toBeVisible();
    expect(screen.getByLabelText('sidebar.theme')).toHaveValue(
      ThemeEnum.System,
    );
    expect(screen.getByLabelText('timezone')).toHaveValue(
      ShanghaiTimezone.name,
    );
    expect(screen.getByLabelText('displayLanguage')).toHaveValue('zh-Hans');
  });

  it('applies every theme choice, including System', () => {
    const { selectTheme } = renderPage();

    fireEvent.change(screen.getByLabelText('sidebar.theme'), {
      target: { value: ThemeEnum.Light },
    });
    fireEvent.change(screen.getByLabelText('sidebar.theme'), {
      target: { value: ThemeEnum.System },
    });

    expect(selectTheme).toHaveBeenNthCalledWith(1, ThemeEnum.Light);
    expect(selectTheme).toHaveBeenNthCalledWith(2, ThemeEnum.System);
  });

  it('saves the selected time zone in its displayed format', () => {
    const { selectTimezone } = renderPage();

    fireEvent.change(screen.getByLabelText('timezone'), {
      target: { value: ShanghaiTimezone.name },
    });

    expect(selectTimezone).toHaveBeenCalledWith(ShanghaiTimezone.name);
  });

  it('switches the display language through the shared language hook', () => {
    const { changeLanguage } = renderPage();

    fireEvent.change(screen.getByLabelText('displayLanguage'), {
      target: { value: 'en' },
    });

    expect(changeLanguage).toHaveBeenCalledWith('en');
  });
});
