import type { SecondarySidebarMenuItem } from '@/components/secondary-sidebar';

const NoExtraItems: SecondarySidebarMenuItem[] = [];

export function useFilesSidebarExtraItems(): SecondarySidebarMenuItem[] {
  return NoExtraItems;
}
