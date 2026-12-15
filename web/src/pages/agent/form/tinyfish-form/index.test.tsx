import { TooltipProvider } from '@/components/ui/tooltip';
import { render, screen } from '@testing-library/react';
import TinyFishSearchForm, { withTinyFishTopNDefault } from './index';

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
// The real selector pulls in the app router, which needs browser globals
// jsdom lacks (`Request is not defined`). Query binding is not under test.
jest.mock('../components/query-variable', () => ({
  QueryVariable: () => null,
}));
jest.mock('../../hooks/use-watch-form-change', () => ({
  useWatchFormChange: (_id: string, form: any) => {
    mockForm = form;
  },
}));

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}

describe('TinyFishSearchForm', () => {
  beforeAll(() => {
    global.ResizeObserver = ResizeObserverStub as any;
  });

  it.each(['tinyFishDomainType'])('labels the %s selector', (label) => {
    const node = { id: 'TinyFishSearch:0', data: { form: {} } };
    render(
      <TooltipProvider>
        <TinyFishSearchForm node={node as any} />
      </TooltipProvider>,
    );

    const trigger = screen.getByRole('combobox', { name: label });
    expect(trigger.id).not.toBe('');
    expect(screen.getByText(label).closest('label')).toHaveAttribute(
      'for',
      trigger.id,
    );
  });

  it('starts a node saved without top_n at the default of 10', () => {
    const node = {
      id: 'TinyFishSearch:0',
      data: { form: { api_key: 'key', query: 'sys.query' } },
    };
    render(
      <TooltipProvider>
        <TinyFishSearchForm node={node as any} />
      </TooltipProvider>,
    );
    expect(mockForm.getValues('top_n')).toBe(10);
  });

  it('keeps a supplied top_n', () => {
    const node = {
      id: 'TinyFishSearch:0',
      data: { form: { api_key: 'key', query: 'sys.query', top_n: 3 } },
    };
    render(
      <TooltipProvider>
        <TinyFishSearchForm node={node as any} />
      </TooltipProvider>,
    );
    expect(mockForm.getValues('top_n')).toBe(3);
    expect(withTinyFishTopNDefault({ api_key: 'key' })).toEqual({
      api_key: 'key',
      top_n: 10,
    });
  });
});
