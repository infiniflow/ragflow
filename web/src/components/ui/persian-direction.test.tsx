import { render, screen } from '@testing-library/react';
import { RadioGroup, RadioGroupItem } from './radio-group';
import { Tabs, TabsList, TabsTrigger } from './tabs';

let mockLanguage = 'fa';
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ i18n: { language: mockLanguage } }),
}));

beforeEach(() => {
  mockLanguage = 'fa';
});

const TabFixture = ({ dir }: { dir?: 'rtl' | 'ltr' }) => (
  <Tabs defaultValue="one" data-testid="tabs-root" dir={dir}>
    <TabsList>
      <TabsTrigger value="one">One</TabsTrigger>
      <TabsTrigger value="two">Two</TabsTrigger>
    </TabsList>
  </Tabs>
);

describe('Persian direction controls', () => {
  test('tabs respect Persian direction, explicit overrides and switching back', () => {
    const { rerender } = render(<TabFixture />);
    expect(screen.getByTestId('tabs-root')).toHaveAttribute('dir', 'rtl');
    rerender(<TabFixture dir="ltr" />);
    expect(screen.getByTestId('tabs-root')).toHaveAttribute('dir', 'ltr');
    mockLanguage = 'en';
    rerender(<TabFixture />);
    expect(screen.getByTestId('tabs-root')).toHaveAttribute('dir', 'ltr');
  });

  test('radio groups respect explicit direction and Persian defaults', () => {
    const { rerender } = render(
      <RadioGroup>
        <RadioGroupItem value="a" aria-label="A" />
      </RadioGroup>,
    );
    expect(screen.getByRole('radiogroup')).toHaveAttribute('dir', 'rtl');
    rerender(
      <RadioGroup dir="ltr">
        <RadioGroupItem value="a" aria-label="A" />
      </RadioGroup>,
    );
    expect(screen.getByRole('radiogroup')).toHaveAttribute('dir', 'ltr');
  });
});
