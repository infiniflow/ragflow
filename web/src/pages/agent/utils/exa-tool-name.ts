// The backend registers the Exa tool as `exa` with the canvas alias
// `exasearch`; the model-facing name is `exa_search`.
export function isExaOperator(value: unknown): boolean {
  return (
    typeof value === 'string' &&
    ['exa', 'exasearch'].includes(value.trim().replace(/_/g, '').toLowerCase())
  );
}
