import { TooltipProvider } from '@/components/ui/tooltip';
import { render, renderHook, screen } from '@testing-library/react';
import { z } from 'zod';
import OctenForm, { useOctenFormPartialSchema } from './index';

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

describe('OctenForm', () => {
  beforeAll(() => {
    global.ResizeObserver = ResizeObserverStub as any;
  });

  it('labels the time range selector', () => {
    const node = { id: 'OctenSearch:0', data: { form: {} } };
    render(
      <TooltipProvider>
        <OctenForm node={node as any} />
      </TooltipProvider>,
    );

    const trigger = screen.getByRole('combobox', { name: 'octenTimeRange' });
    expect(trigger.id).not.toBe('');
    expect(screen.getByText('octenTimeRange').closest('label')).toHaveAttribute(
      'for',
      trigger.id,
    );
  });

  it('requires an API key', () => {
    const { result } = renderHook(() => useOctenFormPartialSchema());
    const schema = z.object(result.current);

    for (const apiKey of ['', '   ']) {
      const blank = schema.safeParse({ api_key: apiKey, top_n: 5 });
      expect(blank.success).toBe(false);
      expect(blank.error?.issues[0]).toMatchObject({
        path: ['api_key'],
        message: 'apiKeyRequired',
      });
    }
    expect(
      schema.safeParse({ api_key: 'key', time_range: 'week', top_n: 5 })
        .success,
    ).toBe(true);
  });
});
