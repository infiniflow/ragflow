import {
  bumpCanvasDraftEpoch,
  canvasDraftEpoch,
  enqueueCanvasDraft,
  resetCanvasDraftQueueForTests,
} from './canvas-draft-queue';

describe('canvas draft queue', () => {
  beforeEach(() => {
    resetCanvasDraftQueueForTests();
  });

  it('runs a later write only after the earlier one settles', async () => {
    let release: (value: string) => void = () => {};
    const first = enqueueCanvasDraft(
      'agent-a',
      () =>
        new Promise<string>((resolve) => {
          release = resolve;
        }),
    );
    let secondStarted = false;
    const second = enqueueCanvasDraft('agent-a', async () => {
      secondStarted = true;
      return 'N1';
    });

    await Promise.resolve();
    expect(secondStarted).toBe(false);
    release('N0');
    await expect(first).resolves.toBe('N0');
    await expect(second).resolves.toBe('N1');
  });

  it('bumps the epoch only for the canvas that was written', () => {
    expect(canvasDraftEpoch('agent-a')).toBe(0);
    bumpCanvasDraftEpoch('agent-a');
    expect(canvasDraftEpoch('agent-a')).toBe(1);
    expect(canvasDraftEpoch('agent-b')).toBe(0);
  });
});
