import { TooltipProvider } from '@/components/ui/tooltip';
import { fireEvent, render, screen } from '@testing-library/react';
import TableChunkerForm from './index';

jest.mock('react-i18next', () => ({
  ...jest.requireActual('react-i18next'),
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('../../hooks/use-watch-form-change', () => ({
  useWatchFormChange: () => {},
}));

describe('TableChunkerForm', () => {
  it('defaults rows_per_chunk to 1 for legacy nodes with only outputs', () => {
    const onValuesChange = jest.fn();
    const legacyNode = {
      id: 'TableChunker:FastFoxesJump',
      data: {
        form: {
          outputs: {
            chunks: { type: 'Array<Object>', value: [] },
          },
        },
      },
    };

    const { container } = render(
      <TooltipProvider>
        <TableChunkerForm
          node={legacyNode as any}
          onValuesChange={onValuesChange}
          hideOutputs
        />
      </TooltipProvider>,
    );

    const input = screen.getByRole('spinbutton') as HTMLInputElement;
    expect(input.value).toBe('1');
    expect(container.querySelector('style')).toBeNull();
    expect(onValuesChange).toHaveBeenCalledWith(
      expect.objectContaining({ rows_per_chunk: 1 }),
    );
  });

  it('emits numeric rows_per_chunk when edited', () => {
    const onValuesChange = jest.fn();
    const node = {
      id: 'TableChunker:FastFoxesJump',
      data: {
        form: {
          rows_per_chunk: 5,
        },
      },
    };

    render(
      <TooltipProvider>
        <TableChunkerForm
          node={node as any}
          onValuesChange={onValuesChange}
          hideOutputs
        />
      </TooltipProvider>,
    );

    const input = screen.getByRole('spinbutton') as HTMLInputElement;
    expect(input.value).toBe('5');

    fireEvent.change(input, { target: { value: '10' } });
    expect(onValuesChange).toHaveBeenLastCalledWith(
      expect.objectContaining({ rows_per_chunk: 10 }),
    );
  });
});
