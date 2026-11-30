import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { BuiltinCompilerDetail } from './builtin-compiler-detail';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string) => {
      const labels: Record<string, string> = {
        'common.readOnly': 'Read-only',
        'common.close': 'Close',
        'common.copy': 'Copy',
        'common.noData': 'No data available',
      };
      return labels[key] ?? key;
    },
  }),
}));

// The configuration view is the operator editor's; rendering it here would only
// retest that editor. The dialog's own contract is what this suite covers.
jest.mock(
  '@/components/compilation-template-group/components/template-configuration',
  () => ({
    TemplateConfiguration: () => <div data-testid="template-config" />,
  }),
);

const mockCopy = jest.fn();
jest.mock('./use-copy-builtin-compiler', () => ({
  useCopyBuiltinCompiler: () => ({ copy: mockCopy, copying: false }),
}));

const shipped = {
  id: 'memory_notes',
  kind: 'memory_notes',
  display_name: 'Memory Notes',
  description: 'How tasks are done',
  config: { kind: 'knowledge_graph' },
};

const mockPalette: { data: (typeof shipped)[] } = { data: [shipped] };
jest.mock('@/hooks/use-compilation-template-request', () => ({
  useFetchBuiltinCompilationTemplates: () => ({
    data: mockPalette.data,
    kindOptions: [],
    loading: false,
  }),
}));

const compiler = {
  id: 'memory_notes',
  kind: 'memory_notes',
  display_name: 'Memory Notes',
  description: 'How tasks are done',
};

const mockOpenChange = jest.fn();

const renderDetail = () =>
  render(
    <BuiltinCompilerDetail
      compiler={compiler}
      open
      onOpenChange={mockOpenChange}
    />,
  );

beforeEach(() => {
  mockCopy.mockReset();
  mockCopy.mockResolvedValue({ id: 'group-1' });
  mockOpenChange.mockReset();
  mockPalette.data = [shipped];
});

describe('BuiltinCompilerDetail', () => {
  it('shows the shipped compiler with a read-only marker and its configuration', () => {
    renderDetail();
    expect(screen.getByText('Memory Notes')).toBeInTheDocument();
    expect(screen.getByText('How tasks are done')).toBeInTheDocument();
    expect(screen.getByText('Read-only')).toBeInTheDocument();
    expect(screen.getByTestId('template-config')).toBeInTheDocument();
  });

  it('copies the shipped template and closes on success', async () => {
    renderDetail();
    fireEvent.click(screen.getByText('Copy'));
    expect(mockCopy).toHaveBeenCalledWith(shipped);
    await waitFor(() => expect(mockOpenChange).toHaveBeenCalledWith(false));
  });

  it('keeps the dialog open when the copy fails', async () => {
    mockCopy.mockResolvedValue(null);
    renderDetail();
    fireEvent.click(screen.getByText('Copy'));
    await waitFor(() => expect(mockCopy).toHaveBeenCalled());
    expect(mockOpenChange).not.toHaveBeenCalled();
  });

  it('reports a missing configuration instead of an empty dialog', () => {
    mockPalette.data = [];
    renderDetail();
    expect(screen.getByText('No data available')).toBeInTheDocument();
    expect(screen.getByText('Copy')).toBeDisabled();
  });
});
