import { FilterCollection } from '@/components/list-filter-bar/interface';

export function buildPermissionFilterCollection(
  _filter: { permission?: Array<{ id: string; count: number }> },
  _t: (key: string) => string,
): FilterCollection[] {
  return [];
}
