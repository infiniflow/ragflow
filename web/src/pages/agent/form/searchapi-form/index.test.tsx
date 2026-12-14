import { TooltipProvider } from '@/components/ui/tooltip';
import { render, screen } from '@testing-library/react';
import SearchApiForm from './index';

jest.mock('@/hooks/common-hooks', () => ({
  useTranslate: () => ({ t: (key: string) => key }),
}));
jest.mock('i18next', () => ({
  ...jest.requireActual('i18next'),
  t: (key: string) => key,
}));
jest.mock('react-i18next', () => ({
  ...jest.requireActual('react-i18next'),
  useTranslation: () => ({ t: (key: string) => key }),
}));
// The real selector pulls in the app router, which needs browser globals
// jsdom lacks (`Request is not defined`). Query binding is not under test.
jest.mock('../components/query-variable', () => ({
  QueryVariable: () => null,
}));
jest.mock('../../hooks/use-watch-form-change', () => ({
  useWatchFormChange: () => {},
}));

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}

describe('SearchApiForm', () => {
  beforeAll(() => {
    global.ResizeObserver = ResizeObserverStub as any;
  });

  it.each(['searchApiTimePeriod', 'country', 'language'])(
    'labels the %s selector',
    (label) => {
      const node = { id: 'SearchApiSearch:0', data: { form: {} } };
      render(
        <TooltipProvider>
          <SearchApiForm node={node as any} />
        </TooltipProvider>,
      );

      const trigger = screen.getByRole('combobox', { name: label });
      expect(trigger.id).not.toBe('');
      expect(screen.getByText(label).closest('label')).toHaveAttribute(
        'for',
        trigger.id,
      );
    },
  );
});
