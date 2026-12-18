// One chain per canvas so a background write cannot land after a newer draft
// or a version restore. The epoch lets a snapshot captured earlier skip itself
// once any write for that canvas has already committed.

const tails = new Map<string, Promise<unknown>>();
const epochs = new Map<string, number>();

export function canvasDraftEpoch(canvasId: string) {
  return epochs.get(canvasId) ?? 0;
}

export function bumpCanvasDraftEpoch(canvasId: string) {
  const next = canvasDraftEpoch(canvasId) + 1;
  epochs.set(canvasId, next);
  return next;
}

export function enqueueCanvasDraft<T>(
  canvasId: string,
  write: () => Promise<T>,
): Promise<T> {
  const previous = tails.get(canvasId) ?? Promise.resolve();
  const run = previous.then(write, write);
  tails.set(
    canvasId,
    run.then(
      () => undefined,
      () => undefined,
    ),
  );
  return run;
}

export function resetCanvasDraftQueueForTests() {
  tails.clear();
  epochs.clear();
}
