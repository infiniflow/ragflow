import { render, screen } from '@testing-library/react';
import { ReactFlowProvider } from '@xyflow/react';
import { CanvasLayoutPanel } from './canvas-layout-panel';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/components/originui/select-with-search', () => ({
  SelectWithSearch: () => <div data-testid="layout-algorithm" />,
}));

describe('CanvasLayoutPanel', () => {
  it('shows Auto arrange for the shared editor, including an editable pipeline', () => {
    const onArrange = jest.fn();
    render(
      <ReactFlowProvider>
        <CanvasLayoutPanel onArrange={onArrange} />
      </ReactFlowProvider>,
    );

    screen.getByRole('button', { name: 'flow.autoArrange' }).click();
    expect(onArrange).toHaveBeenCalledTimes(1);
  });
});
