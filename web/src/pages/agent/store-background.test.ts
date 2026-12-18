import { CanvasBackgroundMode } from '@/interfaces/database/agent';
import { DefaultCanvasBackground } from '@/components/canvas/canvas-background';
import useGraphStore from './store';

describe('canvas background edits', () => {
  beforeEach(() => {
    useGraphStore.setState({
      canvasBackground: DefaultCanvasBackground,
      canvasBackgroundServer: DefaultCanvasBackground,
      canvasBackgroundEdit: 0,
      canvasBackgroundAck: 0,
    });
  });

  it('does not let a fetched color replace a newer return to the server value', () => {
    const red = { mode: CanvasBackgroundMode.Color, color: '#ff0000' };
    useGraphStore.getState().setCanvasBackground(red);
    const edit = useGraphStore.getState().canvasBackgroundEdit;
    useGraphStore.getState().acknowledgeCanvasBackground(edit);
    useGraphStore.getState().setCanvasBackground(DefaultCanvasBackground);
    useGraphStore.getState().adoptServerCanvasBackground(red);

    expect(useGraphStore.getState().canvasBackground).toEqual(
      DefaultCanvasBackground,
    );
    expect(useGraphStore.getState().canvasBackgroundServer).toEqual(red);
  });
});
