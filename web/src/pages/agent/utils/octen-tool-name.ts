import { Operator } from '@/constants/agent';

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

// Imported DSLs may spell the Octen tool `octen` or `octen_search`; map them
// to the operator so the editor opens the Octen settings form.
export function toolFormComponentName(name: string | undefined) {
  return isOctenOperator(name) ? Operator.OctenSearch : name;
}
