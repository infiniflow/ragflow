import { TooltipProvider } from '@/components/ui/tooltip';
import { render } from '@testing-library/react';
import OctenToolForm from './index';

let mockValues: Record<string, any> = {};
let mockForm: any;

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
// The standalone node form shares this module and pulls in the app router,
// which needs browser globals jsdom lacks. The tool form never renders it.
jest.mock('../../components/query-variable', () => ({
  QueryVariable: () => null,
}));
jest.mock('../use-values', () => ({ useValues: () => mockValues }));
jest.mock('../use-watch-change', () => ({
  useWatchFormChange: (form: any) => {
    mockForm = form;
  },
}));

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}

function renderForm(values: Record<string, any>) {
  mockValues = values;
  render(
    <TooltipProvider>
      <OctenToolForm />
    </TooltipProvider>,
  );
}

describe('Octen tool form', () => {
  beforeAll(() => {
    global.ResizeObserver = ResizeObserverStub as any;
  });

  it('starts a tool saved without top_n at the default of 5', () => {
    renderForm({ api_key: 'key', time_range: 'week' });
    expect(mockForm.getValues('top_n')).toBe(5);
    expect(mockForm.getValues('time_range')).toBe('week');
  });

  it('keeps a supplied top_n', () => {
    renderForm({ api_key: 'key', top_n: 3 });
    expect(mockForm.getValues('top_n')).toBe(3);
  });
});
