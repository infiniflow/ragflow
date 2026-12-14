// The backend registers the TinyFish tool as `tinyfish` with the canvas alias
// `tinyfishsearch`; the model-facing name is `tinyfish_search`.
export function isTinyFishOperator(value: unknown): boolean {
  return (
    typeof value === 'string' &&
    ['tinyfish', 'tinyfishsearch'].includes(
      value.trim().replace(/_/g, '').toLowerCase(),
    )
  );
}
