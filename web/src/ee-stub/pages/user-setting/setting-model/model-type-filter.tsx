import type { IAvailableProvider } from '@/interfaces/database/llm';

export const MODEL_TYPE_ALL = 'all';

/**
 * Enterprise seam: open source does not show the model-type filter next to
 * "Available models".
 */
export function ModelTypeFilter({
  providers: _providers,
  value: _value,
  onChange: _onChange,
}: {
  providers: IAvailableProvider[];
  value: string;
  onChange: (value: string) => void;
}) {
  return null;
}
