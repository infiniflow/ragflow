import {
  canvasGraphIsApplied,
  detailRefreshFailed,
} from './canvas-background-persist';
import useGraphStore from '../store';

describe('canvas background persist guards', () => {
  it('treats a reset canvas as unloaded until the fetched graph is applied', () => {
    useGraphStore.getState().resetCanvasBackground();
    const reset = useGraphStore.getState();
    expect(
      canvasGraphIsApplied(reset.canvasLoadEpoch, reset.canvasAppliedEpoch),
    ).toBe(false);

    useGraphStore.getState().markCanvasApplied();
    const loaded = useGraphStore.getState();
    expect(
      canvasGraphIsApplied(loaded.canvasLoadEpoch, loaded.canvasAppliedEpoch),
    ).toBe(true);
  });

  it('holds a background save when the last detail refresh failed', () => {
    expect(detailRefreshFailed(undefined)).toBe(false);
    expect(
      detailRefreshFailed({ fetchStatus: 'fetching', fetchFailureCount: 1 }),
    ).toBe(false);
    expect(
      detailRefreshFailed({ fetchStatus: 'idle', fetchFailureCount: 0 }),
    ).toBe(false);
    expect(
      detailRefreshFailed({ fetchStatus: 'idle', fetchFailureCount: 1 }),
    ).toBe(true);
  });
});
