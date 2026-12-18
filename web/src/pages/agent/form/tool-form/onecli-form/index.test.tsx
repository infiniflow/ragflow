import { TooltipProvider } from '@/components/ui/tooltip';
import { render, screen } from '@testing-library/react';
import OneCLIRequestForm, { FormSchema } from './index';

let mockValues: Record<string, any> = {};
let mockForm: any;

jest.mock('i18next', () => ({
  ...jest.requireActual('i18next'),
  t: (key: string) => key,
}));
jest.mock('react-i18next', () => ({
  ...jest.requireActual('react-i18next'),
  useTranslation: () => ({ t: (key: string) => key }),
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
  return render(
    <TooltipProvider>
      <OneCLIRequestForm />
    </TooltipProvider>,
  );
}

describe('OneCLI tool form', () => {
  beforeAll(() => {
    global.ResizeObserver = ResizeObserverStub as any;
  });

  it('shows the session token as a password and the API address as text', () => {
    const { container } = renderForm({
      api_key: 'oc_agent_session-token',
      api_url: 'https://onecli.example.test',
    });

    const token = container.querySelector('input[name="api_key"]');
    expect(token).toHaveAttribute('type', 'password');
    expect(token).toHaveValue('oc_agent_session-token');
    expect(container.querySelector('input[name="api_url"]')).toHaveValue(
      'https://onecli.example.test',
    );
    expect(screen.getByText('flow.oneCLISessionToken')).toBeInTheDocument();
    expect(screen.getByText('flow.oneCLIApiUrl')).toBeInTheDocument();
  });

  it('starts a tool saved without an API address at OneCLI Cloud', () => {
    renderForm({ api_key: 'oc_agent_session-token' });
    expect(mockForm.getValues('api_url')).toBe('');
  });

  it.each([
    [{ api_key: 'oc_agent_x', api_url: '' }, true],
    [{ api_key: 'oc_agent_x' }, true],
    [{ api_key: 'oc_agent_x', api_url: 'http://onecli.internal:10256' }, true],
    [{ api_key: 'oc_agent_x', api_url: 'https://onecli.example.test/' }, true],
    [{ api_key: '   ', api_url: '' }, false],
    [{ api_key: 'oc_agent_x', api_url: 'onecli.example.test' }, false],
    [{ api_key: 'oc_agent_x', api_url: 'ftp://onecli.example.test' }, false],
    [
      { api_key: 'oc_agent_x', api_url: 'https://u:p@onecli.example.test' },
      false,
    ],
    [
      { api_key: 'oc_agent_x', api_url: 'https://onecli.example.test/?a=b' },
      false,
    ],
  ])('validates %j -> %s', (values, valid) => {
    expect(FormSchema.safeParse(values).success).toBe(valid);
  });
});
