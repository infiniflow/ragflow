import { BeginQueryType } from '../../constant';
import { BeginQuery } from '../../interface';

const EmptyValue = '—';

type UploadedFile = { name?: string };

function formatFileNames(value: unknown): string {
  const files = (Array.isArray(value) ? value : [value]) as UploadedFile[];
  return files
    .map((file) => file?.name)
    .filter((name): name is string => Boolean(name))
    .join(', ');
}

/** Renders a submitted Begin input as a one-line summary. */
export function formatBeginParameterValue(param: BeginQuery): string {
  const { type, value } = param;
  if (value === undefined || value === null || value === '') {
    return EmptyValue;
  }
  if (type === BeginQueryType.File) {
    return formatFileNames(value) || EmptyValue;
  }
  if (typeof value === 'object') {
    return JSON.stringify(value);
  }
  return String(value);
}
