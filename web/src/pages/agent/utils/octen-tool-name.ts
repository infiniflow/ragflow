// The backend registers the Octen tool as `octen` with the canvas alias
// `octensearch`; the model-facing name is `octen_search`.
export function isOctenOperator(value: unknown): boolean {
  return (
    typeof value === 'string' &&
    ['octen', 'octensearch'].includes(
      value.trim().replace(/_/g, '').toLowerCase(),
    )
  );
}
