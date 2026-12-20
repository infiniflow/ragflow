import { Operator } from '@/constants/agent';
import { isExaOperator } from './exa-tool-name';
import { isTinyFishOperator } from './tinyfish-tool-name';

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

// Imported DSLs may spell the Octen tool `octen` or `octen_search` (and the
// TinyFish tool `tinyfish` or `tinyfish_search`); map them to the operator so
// the editor opens the matching settings form.
export function toolFormComponentName(name: string | undefined) {
  if (isExaOperator(name)) {
    return Operator.ExaSearch;
  }
  if (isOctenOperator(name)) {
    return Operator.OctenSearch;
  }
  return isTinyFishOperator(name) ? Operator.TinyFishSearch : name;
}
