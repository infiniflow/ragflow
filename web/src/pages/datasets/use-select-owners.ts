import { FilterCollection } from '@/components/list-filter-bar/interface';
import { buildPermissionFilterCollection } from '@/ee/utils/permission-filter';
import { useGetDatasetFilter } from '@/hooks/use-knowledge-request';
import { useTranslation } from 'react-i18next';

export function useSelectOwners() {
  const { filter } = useGetDatasetFilter();
  const { t } = useTranslation();
  const permissionFilters = buildPermissionFilterCollection(filter, t);

  const filters: FilterCollection[] = [
    { field: 'owner', list: filter.owner, label: t('common.owner') },
    ...permissionFilters,
  ];

  return filters;
}
